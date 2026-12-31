package platform

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const messagePurpose = "poligon.message.v1"

func (a *App) invite(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "owner"); e != nil {
		return nil, e
	}
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	if done, e := a.replayed(w, r, o); done || e != nil {
		return nil, e
	}
	email, e := accountEmail(str(o, "email"))
	if e != nil {
		return nil, e
	}
	if !a.mailConfigured() {
		return nil, fail(503, "EMAIL_UNAVAILABLE", "Отправка почты не настроена")
	}
	ctx, p := r.Context(), r.PathValue("project_id")
	return a.command(w, r, o, 201, func(tx pgx.Tx) (Object, error) {
		if role, e := memberRole(ctx, tx, p, actor(ctx).ID); e != nil || role != "owner" {
			return nil, roleError(e)
		}
		var recent int
		if e := tx.QueryRow(ctx, "SELECT count(*) FROM project_invitations WHERE project_id=$1 AND created_at>now()-interval '1 hour'", p).Scan(&recent); e != nil {
			return nil, e
		}
		if recent >= 30 {
			return nil, fail(429, "RATE_LIMITED", "Не больше 30 приглашений в час")
		}
		var name string
		if e := tx.QueryRow(ctx, "SELECT name FROM projects WHERE id=$1", p).Scan(&name); e != nil {
			return nil, e
		}
		if _, e := tx.Exec(ctx, "UPDATE project_invitations SET revoked_at=now() WHERE project_id=$1 AND email=$2 AND accepted_at IS NULL AND revoked_at IS NULL", p, email); e != nil {
			return nil, e
		}
		id, secret, expires := ID(), token(), utc().Add(7*24*time.Hour)
		if _, e := tx.Exec(ctx, "INSERT INTO project_invitations(id,project_id,email,role,token_hash,invited_by,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7)", id, p, email, str(o, "role"), hash([]byte(secret)), actor(ctx).ID, expires); e != nil {
			return nil, e
		}
		// The token sits in the URL fragment, so it does not reach server access logs.
		text := "Вас пригласили в проект «" + name + "» на платформе Полигон.\r\n\r\nОткройте ссылку и войдите с этой почтой: " + a.Config.Origin + "/invitations/accept#token=" + secret + "\r\n\r\nСсылка действует 7 дней."
		if e := a.queueMessage(ctx, tx, "invitation", email, "Poligon project invitation", text, expires); e != nil {
			return nil, e
		}
		return Object{"id": id, "expires_at": expires}, audit(ctx, tx, p, actor(ctx).ID, "invitation.created", id)
	})
}

func (a *App) acceptInvitation(w http.ResponseWriter, r *http.Request) (any, error) {
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	ctx := r.Context()
	digest := hash([]byte(str(o, "token")))
	return a.command(w, r, Object{"token_sha256": digest}, 200, func(tx pgx.Tx) (Object, error) {
		user := actor(ctx).ID
		var id, p, email, role string
		e := tx.QueryRow(ctx, `SELECT i.id::text,i.project_id::text,i.email,CASE WHEN m.user_id IS NULL THEN i.role ELSE '' END FROM project_invitations i
			LEFT JOIN project_members m ON m.project_id=i.project_id AND m.user_id=$2
			WHERE i.token_hash=$1 AND i.expires_at>now() AND i.revoked_at IS NULL AND i.accepted_at IS NULL FOR UPDATE OF i`, digest, user).Scan(&id, &p, &email, &role)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil, fail(422, "INVALID_INVITATION", "Приглашение недействительно, использовано или истекло")
		}
		if e != nil {
			return nil, e
		}
		if a.Config.AuthMode == "password" {
			var own *string
			if e = tx.QueryRow(ctx, "SELECT email FROM users WHERE id=$1", user).Scan(&own); e != nil {
				return nil, e
			}
			if own == nil || *own != email {
				return nil, fail(403, "INVITATION_EMAIL_MISMATCH", "Войдите в аккаунт с почтой, на которую пришло приглашение")
			}
		}
		if role != "" {
			if _, e = tx.Exec(ctx, "INSERT INTO project_members(project_id,user_id,role) VALUES($1,$2,$3)", p, user, role); e != nil {
				return nil, e
			}
		}
		if _, e = tx.Exec(ctx, "UPDATE project_invitations SET accepted_by=$2,accepted_at=now() WHERE id=$1", id, user); e != nil {
			return nil, e
		}
		return Object{"project_id": p}, audit(ctx, tx, p, user, "invitation.accepted", id)
	})
}

func (a *App) queueMessage(ctx context.Context, tx pgx.Tx, purpose, to, subject, text string, expires time.Time) error {
	recipient, e := seal(a.Config.MasterKey, messagePurpose, to)
	if e != nil {
		return e
	}
	body, e := seal(a.Config.MasterKey, messagePurpose, text)
	if e != nil {
		return e
	}
	_, e = tx.Exec(ctx, "INSERT INTO account_messages(id,purpose,subject,recipient,body,expires_at) VALUES($1,$2,$3,$4,$5,$6)", ID(), purpose, subject, recipient, body, expires)
	return e
}

// DeliverMessages sends one queued letter. The claim moves next_at forward first, so two
// replicas do not send the same letter and a crash leads to a later retry.
func (a *App) DeliverMessages(ctx context.Context) (bool, error) {
	if !a.mailConfigured() {
		return false, nil
	}
	var id, subject string
	var recipient, body []byte
	var attempts int
	e := a.DB.Pool.QueryRow(ctx, `UPDATE account_messages SET attempts=attempts+1,next_at=now()+least(attempts+1,8)*interval '1 minute' WHERE id=(
		SELECT id FROM account_messages WHERE state='queued' AND next_at<=now() ORDER BY next_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id::text,subject,recipient,body,CASE WHEN expires_at<=now() THEN 99 ELSE attempts END`).Scan(&id, &subject, &recipient, &body, &attempts)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	state := "failed"
	if attempts < 99 {
		to, e := unseal(a.Config.MasterKey, messagePurpose, recipient)
		if e != nil {
			return false, e
		}
		text, e := unseal(a.Config.MasterKey, messagePurpose, body)
		if e != nil {
			return false, e
		}
		if a.sendAccountEmail != nil {
			e = a.sendAccountEmail(ctx, to, subject, text)
		} else {
			e = a.Config.accountSMTP.send(ctx, to, subject, text)
		}
		if e == nil {
			state = "sent"
		} else if attempts < 6 {
			slog.Warn("message delivery delayed", "message_id", id, "attempt", attempts)
			return true, nil
		}
	}
	if state == "failed" {
		slog.Error("message delivery failed", "message_id", id)
	}
	_, e = a.DB.Pool.Exec(ctx, "UPDATE account_messages SET state=$2,body=NULL WHERE id=$1", id, state)
	return true, e
}
