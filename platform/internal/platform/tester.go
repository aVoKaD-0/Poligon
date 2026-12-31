package platform

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

type CapabilitySource interface {
	Capabilities(ctx context.Context, project, environmentID string) (Object, error)
}

func (a *App) capabilities(ctx context.Context, project string) (Object, error) {
	source, ok := a.Validators.(CapabilitySource)
	if !ok {
		return nil, fail(503, "DEPENDENCY_UNAVAILABLE", "Каталог Environment и Intelligence не подключён")
	}
	environment := a.Config.TesterEnvironmentID
	if environment == "" {
		environment = Environment22ID
	}
	v, e := source.Capabilities(ctx, project, environment)
	if e != nil {
		return nil, e
	}
	return v, validateComponent("CapabilitySet", v)
}

func (a *App) testerReady() error {
	if e := a.Config.Features.need(a.Config.Features.Planning, "ИИ-тестировщик"); e != nil {
		return e
	}
	if a.Remote == nil || a.Remote.Tester == nil {
		return fail(503, "DEPENDENCY_UNAVAILABLE", "Анализ временно недоступен. Введённые данные сохранены, повторите позже")
	}
	return nil
}

// externalModelBlocks lists the missing conditions for sending data to an external model.
func externalModelBlocks(ctx context.Context, q Queryer, project, brief string, revision int) ([]string, error) {
	var allowed, consent bool
	e := q.QueryRow(ctx, `SELECT p.external_model_allowed,EXISTS(SELECT 1 FROM briefs b JOIN brief_revisions v ON v.brief_id=b.id JOIN project_members m ON m.project_id=b.project_id AND m.user_id=v.consent_by AND m.role='owner'
		WHERE b.project_id=p.id AND b.id=$2 AND v.revision=$3) FROM projects p WHERE p.id=$1`, project, brief, revision).Scan(&allowed, &consent)
	out := []string{}
	if !allowed {
		out = append(out, "project_permission")
	}
	if !consent {
		out = append(out, "owner_consent")
	}
	return out, e
}

// startTester stores the job before answering 202. prepare builds the exact input inside
// the transaction, from the revisions that were just checked.
func (a *App) startTester(w http.ResponseWriter, r *http.Request, o Object, operation string, prepare func(context.Context, pgx.Tx, string) (taskSpec, error)) (any, error) {
	return a.command(w, r, o, 202, func(tx pgx.Tx) (Object, error) {
		ctx, p := r.Context(), r.PathValue("project_id")
		if e := requireRole(ctx, tx, p, actor(ctx).ID, "owner", "editor"); e != nil {
			return nil, e
		}
		s, e := prepare(ctx, tx, p)
		if e != nil {
			return nil, e
		}
		s.project, s.service, s.operation, s.limits = p, "tester", operation, sub(o, "limits")
		s.deadlineSeconds = integer(s.limits, "deadline_seconds", 120)
		if s.external, _ = o["allow_external_model"].(bool); s.external {
			blocks, e := externalModelBlocks(ctx, tx, p, str(s.context, "brief_id"), integer(s.context, "brief_revision", 0))
			if e != nil {
				return nil, e
			}
			if len(blocks) > 0 {
				return nil, &APIError{403, "EXTERNAL_MODEL_NOT_ALLOWED", "Для внешней модели нужны согласие владельца на эту редакцию описания и разрешение проекта", Object{"path": "/allow_external_model", "missing": blocks}}
			}
		}
		if e = validateComponent(operation+"Input", s.input); e != nil {
			return nil, e
		}
		id, e := a.enqueueTask(ctx, tx, s)
		return Object{"job_id": id}, e
	})
}

// testerCommand performs the common checks and returns the request body.
func (a *App) testerCommand(w http.ResponseWriter, r *http.Request) (Object, bool, error) {
	if e := a.authorize(r, "editor"); e != nil {
		return nil, false, e
	}
	if e := a.testerReady(); e != nil {
		return nil, false, e
	}
	o, e := input(w, r)
	if e != nil {
		return nil, false, e
	}
	done, e := a.replayed(w, r, o)
	return o, done, e
}

func revisionRef(o Object, key string) (string, int) {
	ref := sub(o, key)
	return str(ref, "id"), integer(ref, "revision", 0)
}

func (a *App) analyze(w http.ResponseWriter, r *http.Request) (any, error) {
	o, done, e := a.testerCommand(w, r)
	if done || e != nil {
		return nil, e
	}
	capabilities, e := a.capabilities(r.Context(), r.PathValue("project_id"))
	if e != nil {
		return nil, e
	}
	return a.startTester(w, r, o, "AnalyzeBrief", func(ctx context.Context, tx pgx.Tx, p string) (taskSpec, error) {
		id, revision := revisionRef(o, "brief")
		brief, e := loadBrief(ctx, tx, p, id, revision)
		if e != nil {
			return taskSpec{}, e
		}
		if str(brief, "state") != "submitted" {
			return taskSpec{}, fail(409, "BRIEF_NOT_SUBMITTED", "Сначала отправьте описание")
		}
		return taskSpec{input: Object{"brief": brief, "capabilities": capabilities}, context: Object{"brief_id": id, "brief_revision": revision, "capabilities": capabilities}, target: id, targetRevision: revision}, nil
	})
}

func loadProfile(ctx context.Context, q Queryer, project, id string, revision int) (Object, error) {
	if !validID(id) {
		return nil, notFound()
	}
	return record(ctx, q, profileRecord+" WHERE p.project_id=$1 AND p.id=$2 AND v.revision=CASE WHEN $3=0 THEN p.revision ELSE $3 END", project, id, revision)
}

const profileRecord = "SELECT jsonb_build_object('id',p.id,'revision',v.revision,'brief',jsonb_build_object('id',p.brief_id,'revision',p.brief_revision),'content',v.content) FROM profiles p JOIN profile_revisions v ON v.profile_id=p.id"

// currentProfile rejects work on an outdated profile revision.
func currentProfile(ctx context.Context, tx pgx.Tx, project string, o Object) (Object, Object, error) {
	id, revision := revisionRef(o, "profile")
	head, e := loadProfile(ctx, tx, project, id, 0)
	if e != nil {
		return nil, nil, e
	}
	if integer(head, "revision", 0) != revision {
		return nil, nil, &APIError{409, "PLAN_STALE", "Профиль обновился. Загрузите актуальную редакцию", Object{"revision": head["revision"]}}
	}
	brief := sub(head, "brief")
	return head, Object{"brief_id": brief["id"], "brief_revision": brief["revision"]}, nil
}

func (a *App) refine(w http.ResponseWriter, r *http.Request) (any, error) {
	o, done, e := a.testerCommand(w, r)
	if done || e != nil {
		return nil, e
	}
	return a.startTester(w, r, o, "RefineProfile", func(ctx context.Context, tx pgx.Tx, p string) (taskSpec, error) {
		profile, context, e := currentProfile(ctx, tx, p, o)
		if e != nil {
			return taskSpec{}, e
		}
		observations, e := probeObservations(ctx, tx, p, str(profile, "id"), stringsOf(o["probe_run_ids"]))
		if e != nil {
			return taskSpec{}, e
		}
		return taskSpec{input: Object{"profile": profile["content"], "answers": o["answers"], "observations": observations}, context: context, target: str(profile, "id"), targetRevision: integer(profile, "revision", 0)}, nil
	})
}

func (a *App) createPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	o, done, e := a.testerCommand(w, r)
	if done || e != nil {
		return nil, e
	}
	operation, kind := "GeneratePlan", str(o, "kind")
	if kind == "probe" {
		operation = "ProposeProbes"
		if e = a.Config.Features.need(a.Config.Features.Probes, "ознакомительные пробы"); e != nil {
			return nil, e
		}
	}
	capabilities, e := a.capabilities(r.Context(), r.PathValue("project_id"))
	if e != nil {
		return nil, e
	}
	return a.startTester(w, r, o, operation, func(ctx context.Context, tx pgx.Tx, p string) (taskSpec, error) {
		profile, context, e := currentProfile(ctx, tx, p, o)
		if e != nil {
			return taskSpec{}, e
		}
		context["kind"], context["capabilities"], context["limits"] = kind, capabilities, o["limits"]
		return taskSpec{input: Object{"profile": profile["content"], "capabilities": capabilities, "limits": o["limits"]}, context: context, target: str(profile, "id"), targetRevision: integer(profile, "revision", 0)}, nil
	})
}

func (a *App) listProfiles(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	items, e := records(r.Context(), a.DB.Pool, profileRecord+" WHERE p.project_id=$1 AND v.revision=p.revision ORDER BY p.created_at DESC,p.id LIMIT 1000", r.PathValue("project_id"))
	return Object{"items": items}, e
}

func (a *App) getProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	revision, e := queryRevision(r)
	if e != nil {
		return nil, e
	}
	v, e := loadProfile(r.Context(), a.DB.Pool, r.PathValue("project_id"), r.PathValue("id"), revision)
	if e == nil {
		writeCommand(w, &commandResult{200, v})
	}
	return nil, e
}

const taskRecord = `SELECT jsonb_strip_nulls(jsonb_build_object('job_id',t.id,'operation',t.operation,'state',t.state,'input_hash',t.input_sha256,'error',t.error,'spent_minor',t.spent_minor,'target_id',t.target_id,'target_revision',t.target_revision,
	'output',CASE WHEN t.output_id IS NOT NULL THEN jsonb_build_object('id',t.output_id,'revision',t.output_revision) END)) FROM tasks t WHERE t.service='tester' AND t.project_id=$1`

func (a *App) listJobs(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	items, e := records(r.Context(), a.DB.Pool, taskRecord+" ORDER BY t.created_at DESC,t.id LIMIT 1000", r.PathValue("project_id"))
	return Object{"items": items}, e
}

func getJob(ctx context.Context, q Queryer, project, id string) (Object, error) {
	if !validID(id) {
		return nil, notFound()
	}
	return record(ctx, q, taskRecord+" AND t.id=$2", project, id)
}

func (a *App) getTesterJob(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	return getJob(r.Context(), a.DB.Pool, r.PathValue("project_id"), r.PathValue("job_id"))
}

// cancelJob is safe to repeat. A finished job is returned unchanged.
func (a *App) cancelJob(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "editor"); e != nil {
		return nil, e
	}
	if e := noBody(w, r); e != nil {
		return nil, e
	}
	return a.command(w, r, Object{}, 202, func(tx pgx.Tx) (Object, error) {
		ctx, p, id := r.Context(), r.PathValue("project_id"), r.PathValue("job_id")
		if _, e := getJob(ctx, tx, p, id); e != nil {
			return nil, e
		}
		tag, e := tx.Exec(ctx, `UPDATE tasks SET state='cancelled',cancel_pending=(state='running' AND sent_at IS NOT NULL),cost_uncertain=(sent_at IS NOT NULL AND max_cost_minor>0),lease_expiry=NULL,finished_at=now()
			WHERE id=$1 AND state IN('queued','running')`, id)
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() > 0 {
			if e = audit(ctx, tx, p, actor(ctx).ID, "task.cancelled", id); e != nil {
				return nil, e
			}
		}
		return getJob(ctx, tx, p, id)
	})
}

// targetCurrent tells whether the source revision of a job is still the latest one.
func targetCurrent(ctx context.Context, q Queryer, t task) (bool, error) {
	var sql string
	switch t.operation {
	case "RefineProfile", "ProposeProbes", "GeneratePlan":
		sql = "SELECT EXISTS(SELECT 1 FROM profiles WHERE id=$1 AND revision=$2)"
	case "ValidatePlan":
		sql = "SELECT EXISTS(SELECT 1 FROM plans WHERE id=$1 AND revision=$2 AND state<>'stale')"
	default:
		return true, nil // submitted briefs and finished runs do not change
	}
	var ok bool
	e := q.QueryRow(ctx, sql, t.target, t.targetRevision).Scan(&ok)
	return ok, e
}

type taskApply func(context.Context, pgx.Tx) (string, int, error)

// taskResult validates an answer outside the transaction and returns the change to apply.
func (a *App) taskResult(ctx context.Context, t task, output []byte) (taskApply, *issue, error) {
	o, problem := decodeOutput(output)
	if problem != nil {
		return nil, problem, nil
	}
	if t.service != "tester" {
		return a.deliveryResult(ctx, t, o)
	}
	if problem, e := checkOutput(t.operation+"Output", o); problem != nil || e != nil {
		return nil, problem, e
	}
	switch t.operation {
	case "AnalyzeBrief":
		if problem := checkProfile(o); problem != nil {
			return nil, problem, nil
		}
		return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
			id := ID()
			if _, e := tx.Exec(ctx, "INSERT INTO profiles(id,project_id,brief_id,brief_revision) VALUES($1,$2,$3,$4)", id, t.project, t.target, t.targetRevision); e != nil {
				return "", 0, e
			}
			return id, 1, addProfileRevision(ctx, tx, t, id, 1, o)
		}, nil, nil
	case "RefineProfile":
		if problem := checkProfile(o); problem != nil {
			return nil, problem, nil
		}
		return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
			next := t.targetRevision + 1
			if _, e := tx.Exec(ctx, "UPDATE profiles SET revision=$2 WHERE id=$1", t.target, next); e != nil {
				return "", 0, e
			}
			if e := addProfileRevision(ctx, tx, t, t.target, next, o); e != nil {
				return "", 0, e
			}
			return t.target, next, stalePlans(ctx, tx, t.target)
		}, nil, nil
	case "ProposeProbes", "GeneratePlan":
		profile, e := loadProfile(ctx, a.DB.Pool, t.project, t.target, t.targetRevision)
		if e != nil {
			return nil, nil, e
		}
		capabilities := sub(t.context, "capabilities")
		if path, message := planStructure(o, sub(profile, "content"), capabilities, str(t.context, "kind")); message != "" {
			return nil, &issue{"INVALID_PROVIDER_RESPONSE", path, message}, nil
		}
		if path := limitsExceeded(sub(o, "limits"), sub(t.context, "limits")); path != "" {
			return nil, &issue{"INVALID_PROVIDER_RESPONSE", "/limits/" + path, "План превышает запрошенные лимиты"}, nil
		}
		return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
			id := ID()
			if _, e := tx.Exec(ctx, "INSERT INTO plans(id,project_id,kind,profile_id,profile_revision,capabilities) VALUES($1,$2,$3,$4,$5,$6)", id, t.project, str(t.context, "kind"), t.target, t.targetRevision, encode(capabilities)); e != nil {
				return "", 0, e
			}
			_, e := tx.Exec(ctx, "INSERT INTO plan_revisions(plan_id,revision,content,author) VALUES($1,1,$2,$3)", id, encode(o), t.actor)
			return id, 1, e
		}, nil, nil
	case "ValidatePlan":
		return a.reviewResult(ctx, t, o)
	case "ExplainFindings":
		return a.summaryResult(ctx, t, o)
	}
	return nil, nil, errors.New("unknown tester operation")
}

func addProfileRevision(ctx context.Context, tx pgx.Tx, t task, id string, revision int, content Object) error {
	_, e := tx.Exec(ctx, "INSERT INTO profile_revisions(profile_id,revision,content,task_id,author) VALUES($1,$2,$3,$4,$5)", id, revision, encode(content), t.id, t.actor)
	return e
}

func checkProfile(o Object) *issue {
	seen := map[string]bool{}
	for i, requirement := range objects(o["requirements"]) {
		if key := str(requirement, "key"); seen[key] {
			return &issue{"INVALID_PROVIDER_RESPONSE", fmt.Sprintf("/requirements/%d/key", i), "Ключ требования повторяется"}
		} else {
			seen[key] = true
		}
	}
	return nil
}

// stalePlans marks plans of an updated profile. Plans that already ran keep their state,
// because their results stay valid for the recorded revision.
func stalePlans(ctx context.Context, tx pgx.Tx, profile string) error {
	if _, e := tx.Exec(ctx, "UPDATE plan_approvals SET revoked_at=now() WHERE revoked_at IS NULL AND plan_id IN(SELECT id FROM plans p WHERE p.profile_id=$1 AND NOT EXISTS(SELECT 1 FROM plan_runs r WHERE r.plan_id=p.id))", profile); e != nil {
		return e
	}
	_, e := tx.Exec(ctx, "UPDATE plans p SET state='stale' WHERE p.profile_id=$1 AND p.state<>'stale' AND NOT EXISTS(SELECT 1 FROM plan_runs r WHERE r.plan_id=p.id)", profile)
	return e
}

func limitsExceeded(got, allowed Object) string {
	for _, field := range []string{"max_cost_minor", "max_turns", "max_calls", "max_sessions", "deadline_seconds"} {
		if integer(got, field, 0) > integer(allowed, field, 0) {
			return field
		}
	}
	return ""
}

// probeObservations turns finished probe sessions into facts. Only registered evidence of
// the same project and profile is used; the agent's own claims are marked as statements.
func probeObservations(ctx context.Context, q Queryer, project, profile string, runs []string) ([]Object, error) {
	out := []Object{}
	for i, run := range runs {
		var status string
		e := q.QueryRow(ctx, "SELECT r.status FROM runs r JOIN plan_runs l ON l.run_id=r.id JOIN plans p ON p.id=l.plan_id WHERE r.id=$1 AND r.project_id=$2 AND p.kind='probe' AND p.profile_id=$3", run, project, profile).Scan(&status)
		path := fmt.Sprintf("/probe_run_ids/%d", i)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil, invalidAt(path, "UNKNOWN_PROBE", "Проба не найдена или относится к другому профилю")
		}
		if e != nil {
			return nil, e
		}
		if !terminal(status) {
			return nil, invalidAt(path, "PROBE_ACTIVE", "Проба ещё выполняется")
		}
		rows, e := records(ctx, q, `SELECT jsonb_build_object('case_key',b.case_key,'session_id',s.id,'verdict',s.verdict,'validity',j.assessment->'simulation_validity',
			'artifacts',coalesce((SELECT jsonb_agg(jsonb_build_object('id',x.id,'kind',x.kind) ORDER BY x.kind) FROM artifact_index x WHERE x.session_id=s.id AND x.attempt_no=s.current_attempt_no AND NOT x.delete_pending AND x.kind IN('conversation','tool_calls','environment_snapshot','environment_audit')),'[]'),
			'requests',coalesce((SELECT jsonb_agg(v.payload->'payload' ORDER BY v.session_seq) FROM progress_events v WHERE v.session_id=s.id AND v.attempt_no=s.current_attempt_no AND v.payload->>'event_kind'='tool.request'),'[]'),
			'results',coalesce((SELECT jsonb_agg(v.payload->'payload'->'result' ORDER BY v.session_seq) FROM progress_events v WHERE v.session_id=s.id AND v.attempt_no=s.current_attempt_no AND v.payload->>'event_kind'='tool.result'),'[]'))
			FROM sessions s JOIN plan_runs l ON l.run_id=s.run_id JOIN plan_bindings b ON b.plan_id=l.plan_id AND b.plan_revision=l.plan_revision AND b.scenario_version_id=s.scenario_version_id
			JOIN evaluation_jobs j ON j.id=s.primary_evaluation_id WHERE s.run_id=$1 AND s.status='completed' ORDER BY b.case_key,s.repetition_index`, run)
		if e != nil {
			return nil, e
		}
		for _, row := range rows {
			names := map[string]string{}
			for _, request := range objects(row["requests"]) {
				names[str(request, "id")] = str(request, "name")
			}
			calls := []string{}
			proof := "statement"
			for _, result := range objects(row["results"]) {
				code := integer(result, "http_status", 0)
				calls = append(calls, fmt.Sprintf("%s: HTTP %d", names[str(result, "id")], code))
				if code >= 200 && code < 300 {
					proof = "tool"
				}
			}
			ids := []any{}
			for _, artifact := range objects(row["artifacts"]) {
				ids = append(ids, artifact["id"])
			}
			text := "Вызовов инструментов не было"
			if len(calls) > 0 {
				text = "Вызовы инструментов: " + strings.Join(calls, "; ")
			}
			text += ". Оценка: " + fmt.Sprint(row["verdict"]) + ", корректность симуляции: " + fmt.Sprint(row["validity"])
			out = append(out, Object{"case_key": row["case_key"], "run_id": run, "session_id": row["session_id"], "observation": text, "proof": proof, "artifact_ids": ids})
		}
	}
	if len(out) > 100 {
		return nil, invalidAt("/probe_run_ids", "TOO_MANY", "Не больше 100 наблюдений за один запрос")
	}
	return out, nil
}
