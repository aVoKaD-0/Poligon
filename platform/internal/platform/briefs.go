package platform

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
)

const briefRecord = "SELECT jsonb_build_object('id',b.id,'revision',v.revision,'state',v.state,'content',v.content) FROM briefs b JOIN brief_revisions v ON v.brief_id=b.id"

func loadBrief(ctx context.Context, q Queryer, project, id string, revision int) (Object, error) {
	if !validID(id) {
		return nil, notFound()
	}
	return record(ctx, q, briefRecord+" WHERE b.project_id=$1 AND b.id=$2 AND v.revision=CASE WHEN $3=0 THEN b.revision ELSE $3 END", project, id, revision)
}

// briefInput checks what the JSON Schema cannot: links to the project and the consent that
// only an owner may give.
func (a *App) briefInput(w http.ResponseWriter, r *http.Request) (Object, error) {
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	ctx, p := r.Context(), r.PathValue("project_id")
	if id := str(o, "agent_version_id"); id != "" {
		var ok bool
		if e = a.DB.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM versions WHERE project_id=$1 AND id=$2 AND kind='agent')", p, id).Scan(&ok); e != nil {
			return nil, e
		}
		if !ok {
			return nil, invalidAt("/agent_version_id", "UNKNOWN_AGENT", "Версия агента не найдена в проекте")
		}
	}
	if consent, _ := o["external_model_consent"].(bool); consent {
		role, e := memberRole(ctx, a.DB.Pool, p, actor(ctx).ID)
		if e != nil {
			return nil, e
		}
		if role != "owner" {
			return nil, &APIError{403, "EXTERNAL_CONSENT_OWNER_ONLY", "Согласие на внешнюю модель даёт только владелец проекта", Object{"path": "/external_model_consent"}}
		}
	}
	return o, nil
}

func addBriefRevision(ctx context.Context, tx pgx.Tx, id string, revision int, content Object) (Object, error) {
	consent, _ := content["external_model_consent"].(bool)
	_, e := tx.Exec(ctx, "INSERT INTO brief_revisions(brief_id,revision,state,content,author,consent_by,consent_at) VALUES($1,$2,'draft',$3,$4,CASE WHEN $5 THEN $4::uuid END,CASE WHEN $5 THEN now() END)", id, revision, encode(content), actor(ctx).ID, consent)
	return Object{"id": id, "revision": revision, "state": "draft", "content": content}, e
}

func (a *App) listBriefs(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	items, e := records(r.Context(), a.DB.Pool, briefRecord+" WHERE b.project_id=$1 AND v.revision=b.revision ORDER BY b.created_at DESC,b.id LIMIT 1000", r.PathValue("project_id"))
	return Object{"items": items}, e
}

func (a *App) createBrief(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "editor"); e != nil {
		return nil, e
	}
	o, e := a.briefInput(w, r)
	if e != nil {
		return nil, e
	}
	return a.command(w, r, o, 201, func(tx pgx.Tx) (Object, error) {
		ctx, p, id := r.Context(), r.PathValue("project_id"), ID()
		if e := requireRole(ctx, tx, p, actor(ctx).ID, "owner", "editor"); e != nil {
			return nil, e
		}
		if _, e := tx.Exec(ctx, "INSERT INTO briefs(id,project_id,created_by) VALUES($1,$2,$3)", id, p, actor(ctx).ID); e != nil {
			return nil, e
		}
		v, e := addBriefRevision(ctx, tx, id, 1, o)
		if e != nil {
			return nil, e
		}
		return v, audit(ctx, tx, p, actor(ctx).ID, "brief.created", id)
	})
}

func (a *App) getBrief(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	revision, e := queryRevision(r)
	if e != nil {
		return nil, e
	}
	v, e := loadBrief(r.Context(), a.DB.Pool, r.PathValue("project_id"), r.PathValue("brief_id"), revision)
	if e == nil {
		writeCommand(w, &commandResult{200, v})
	}
	return nil, e
}

func (a *App) replaceBrief(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "editor"); e != nil {
		return nil, e
	}
	o, e := a.briefInput(w, r)
	if e != nil {
		return nil, e
	}
	return a.command(w, r, o, 200, func(tx pgx.Tx) (Object, error) {
		ctx, p, id := r.Context(), r.PathValue("project_id"), r.PathValue("brief_id")
		v, e := loadBrief(ctx, tx, p, id, 0)
		if e != nil {
			return nil, e
		}
		if e = matchRevision(r, integer(v, "revision", 0)); e != nil {
			return nil, e
		}
		if str(v, "state") != "draft" {
			return nil, fail(409, "BRIEF_SUBMITTED", "Отправленное описание неизменяемо. Создайте копию")
		}
		next := integer(v, "revision", 0) + 1
		if v, e = addBriefRevision(ctx, tx, id, next, o); e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "UPDATE briefs SET revision=$2 WHERE id=$1", id, next); e != nil {
			return nil, e
		}
		return v, audit(ctx, tx, p, actor(ctx).ID, "brief.updated", id)
	})
}

func (a *App) submitBrief(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.briefCommand(w, r, 200, func(ctx context.Context, tx pgx.Tx, p string, v Object) (Object, error) {
		if str(v, "state") != "draft" {
			return nil, fail(409, "BRIEF_SUBMITTED", "Описание уже отправлено")
		}
		if _, e := tx.Exec(ctx, "UPDATE brief_revisions SET state='submitted',submitted_at=now() WHERE brief_id=$1 AND revision=$2", str(v, "id"), integer(v, "revision", 0)); e != nil {
			return nil, e
		}
		v["state"] = "submitted"
		return v, audit(ctx, tx, p, actor(ctx).ID, "brief.submitted", str(v, "id"))
	})
}

// A fork is a new brief. Consent to an external model is tied to one revision, so the
// owner has to give it again.
func (a *App) forkBrief(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.briefCommand(w, r, 201, func(ctx context.Context, tx pgx.Tx, p string, v Object) (Object, error) {
		content, id := sub(v, "content"), ID()
		delete(content, "external_model_consent")
		if _, e := tx.Exec(ctx, "INSERT INTO briefs(id,project_id,created_by,forked_from) VALUES($1,$2,$3,$4)", id, p, actor(ctx).ID, str(v, "id")); e != nil {
			return nil, e
		}
		fork, e := addBriefRevision(ctx, tx, id, 1, content)
		if e != nil {
			return nil, e
		}
		return fork, audit(ctx, tx, p, actor(ctx).ID, "brief.forked", id)
	})
}

func (a *App) briefCommand(w http.ResponseWriter, r *http.Request, status int, fn func(context.Context, pgx.Tx, string, Object) (Object, error)) (any, error) {
	if e := a.authorize(r, "editor"); e != nil {
		return nil, e
	}
	if e := noBody(w, r); e != nil {
		return nil, e
	}
	return a.command(w, r, Object{}, status, func(tx pgx.Tx) (Object, error) {
		ctx, p := r.Context(), r.PathValue("project_id")
		if e := requireRole(ctx, tx, p, actor(ctx).ID, "owner", "editor"); e != nil {
			return nil, e
		}
		v, e := loadBrief(ctx, tx, p, r.PathValue("brief_id"), 0)
		if e != nil {
			return nil, e
		}
		if e = matchRevision(r, integer(v, "revision", 0)); e != nil {
			return nil, e
		}
		return fn(ctx, tx, p, v)
	})
}
