package platform

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// refuseManaged keeps ordinary /runs and /retry from bypassing the owner's consent.
func refuseManaged(ctx context.Context, q Queryer, versions []string) error {
	var managed bool
	if e := q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM plan_bindings WHERE scenario_version_id=ANY($1::uuid[]))", versions).Scan(&managed); e != nil {
		return e
	}
	if managed {
		return fail(403, "PLAN_APPROVAL_REQUIRED", "Сценарий требует согласия владельца. Запустите его через план проверки")
	}
	return nil
}

func (a *App) runPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.planCommand(w, r, "editor"); e != nil {
		return nil, e
	}
	if e := a.Config.Features.need(a.Config.Features.PlanRuns, "запуск планов"); e != nil {
		return nil, e
	}
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	if done, e := a.replayed(w, r, o); done || e != nil {
		return nil, e
	}
	ctx, p := r.Context(), r.PathValue("project_id")
	plan, e := loadPlan(ctx, a.DB.Pool, p, r.PathValue("id"), 0)
	if e != nil {
		return nil, e
	}
	if e = matchRevision(r, integer(plan, "revision", 0)); e != nil {
		return nil, e
	}
	if e = planState(plan, "published"); e != nil {
		return nil, e
	}
	if str(plan, "kind") == "probe" {
		if e = a.Config.Features.need(a.Config.Features.Probes, "ознакомительные пробы"); e != nil {
			return nil, e
		}
	}
	approval, e := activeApproval(ctx, a.DB.Pool, plan)
	if e != nil {
		return nil, e
	}
	if str(o, "agent_version_id") != str(approval, "agent_version_id") {
		return nil, &APIError{409, "APPROVAL_REQUIRED", "Согласие выдано на другую версию агента. Создайте копию плана и согласуйте её", Object{"path": "/agent_version_id"}}
	}
	content := sub(plan, "content")
	cases := readyCases(content)
	limits := sub(content, "limits")
	sessions := len(cases) * integer(o, "repeats", 1)
	if limit := min(200, integer(limits, "max_sessions", 0)); sessions > limit {
		return nil, invalidAt("/repeats", "SESSION_LIMIT", fmt.Sprintf("Получается %d сессий, план разрешает %d", sessions, limit))
	}
	if baseline := str(o, "baseline_run_id"); baseline != "" {
		v, e := getRun(ctx, a.DB.Pool, p, baseline)
		if e != nil {
			return nil, invalidAt("/baseline_run_id", "UNKNOWN_RUN", "Базовый запуск не найден")
		}
		if !terminal(str(v, "status")) {
			return nil, invalidAt("/baseline_run_id", "RUN_ACTIVE", "Базовый запуск ещё не завершён")
		}
	}
	tools := map[string][]string{}
	for _, c := range cases {
		tools[str(c, "key")] = stringsOf(c["tools"])
	}
	versions, allowed := []any{}, [][]string{}
	granted := stringsOf(approval["allowed_tools"])
	for _, b := range objects(plan["case_bindings"]) {
		versions = append(versions, b["scenario_version_id"])
		both := []string{}
		for _, tool := range tools[str(b, "case_key")] {
			if contains(granted, tool) {
				both = append(both, tool)
			}
		}
		allowed = append(allowed, both)
	}
	request := Object{"agent_version_id": o["agent_version_id"], "scenario_version_ids": versions, "evaluator_version_id": sub(plan, "capabilities")["evaluator_version_id"], "repeats": o["repeats"], "seed": o["seed"], "concurrency": o["concurrency"]}
	templates, e := a.buildPlans(ctx, p, request)
	if e != nil {
		return nil, e
	}
	return a.command(w, r, o, 202, func(tx pgx.Tx) (Object, error) {
		current, e := lockedPlan(r, tx, "owner", "editor")
		if e != nil {
			return nil, e
		}
		if e = planState(current, "published"); e != nil {
			return nil, e
		}
		live, e := activeApproval(ctx, tx, current)
		if e != nil {
			return nil, e
		}
		if str(live, "id") != str(approval, "id") {
			return nil, fail(409, "APPROVAL_REQUIRED", "Согласие изменилось. Обновите план")
		}
		share, reserve, e := reserveRun(ctx, tx, live, content, sessions, integer(o, "repeats", 1))
		if e != nil {
			return nil, e
		}
		// Platform allows two attempts per session, so each attempt gets half of the share.
		policy := Object{"plan_id": current["id"], "revision": current["revision"], "approval_id": live["id"], "purpose": current["kind"], "deadline": utc().Add(24*time.Hour + time.Duration(integer(limits, "deadline_seconds", 0))*time.Second).Format(time.RFC3339), "cost_ceiling_minor": share / 2}
		for i := range templates {
			own := obj(encode(policy))
			own["allowed_tools"] = allowed[i]
			if e = validateComponent("ExecutionPolicy", own); e != nil {
				return nil, e
			}
			templates[i]["tester_policy"] = own
		}
		ticket, e := a.createRun(ctx, tx, r, request, templates)
		if e != nil {
			return nil, e
		}
		var baseline any
		if id := str(o, "baseline_run_id"); id != "" {
			baseline = id
		}
		if _, e = tx.Exec(ctx, "INSERT INTO plan_runs(run_id,plan_id,plan_revision,approval_id,baseline_run_id,session_share_minor,reserved_minor) VALUES($1,$2,$3,$4,$5,$6,$7)", ticket["run_id"], current["id"], integer(current, "revision", 0), live["id"], baseline, share, reserve); e != nil {
			return nil, e
		}
		return Object{"run_id": ticket["run_id"], "plan": Object{"id": current["id"], "revision": current["revision"]}}, nil
	})
}

// reserveRun holds the possible cost of a series under one approval. The amount returns
// after the run ends and its real cost is known.
func reserveRun(ctx context.Context, tx pgx.Tx, approval, content Object, sessions, repeats int) (int64, int64, error) {
	approved := int64(integer(approval, "approved_cost_minor", 0))
	reserve := min(approved, int64(integer(sub(content, "limits"), "max_cost_minor", 0)))
	if estimate, ok := content["estimate_minor"]; ok && estimate != nil {
		reserve = min(reserve, int64(integer(content, "estimate_minor", 0))*int64(repeats))
	}
	var used int64
	if e := tx.QueryRow(ctx, "SELECT coalesce(sum(coalesce(spent_minor,reserved_minor)),0)::bigint FROM plan_runs WHERE approval_id=$1", str(approval, "id")).Scan(&used); e != nil {
		return 0, 0, e
	}
	if used+reserve > approved {
		return 0, 0, &APIError{429, "BUDGET_EXCEEDED", "Согласованный лимит расходов исчерпан или занят другим запуском", Object{"available_minor": max(approved-used, 0), "requested_minor": reserve}}
	}
	return reserve / int64(sessions), reserve, nil
}

// SettlePlanRuns replaces reservations of finished runs with real costs. An attempt that
// never started is free; an attempt without a complete cost report keeps its full ceiling.
func (a *App) SettlePlanRuns(ctx context.Context) error {
	rows, e := records(ctx, a.DB.Pool, "SELECT jsonb_build_object('run_id',l.run_id,'share',l.session_share_minor) FROM plan_runs l JOIN runs r ON r.id=l.run_id WHERE l.settled_at IS NULL AND r.status IN('completed','failed','cancelled') LIMIT 50")
	if e != nil {
		return e
	}
	for _, row := range rows {
		attempts, e := records(ctx, a.DB.Pool, "SELECT jsonb_build_object('started',t.worker_id IS NOT NULL,'usage',t.manifest->'usage') FROM execution_attempts t JOIN sessions s ON s.id=t.session_id WHERE s.run_id=$1", row["run_id"])
		if e != nil {
			return e
		}
		spent, uncertain := 0, false
		for _, attempt := range attempts {
			if started, _ := attempt["started"].(bool); !started {
				continue
			}
			usage := sub(attempt, "usage")
			if str(usage, "cost_status") == "reported" {
				spent += max(integer(usage, "reported_cost_minor", 0), 0)
				continue
			}
			uncertain = true
			spent += integer(row, "share", 0) / 2
		}
		if _, e = a.DB.Pool.Exec(ctx, "UPDATE plan_runs SET spent_minor=$2,cost_uncertain=$3,settled_at=now() WHERE run_id=$1 AND settled_at IS NULL", row["run_id"], spent, uncertain); e != nil {
			return e
		}
	}
	return nil
}

// explain sends only registered assessments and evidence. The primary report stays as is.
func (a *App) explain(w http.ResponseWriter, r *http.Request) (any, error) {
	o, done, e := a.testerCommand(w, r)
	if done || e != nil {
		return nil, e
	}
	return a.startTester(w, r, o, "ExplainFindings", func(ctx context.Context, tx pgx.Tx, p string) (taskSpec, error) {
		run := str(o, "run_id")
		link, current, e := measuredCases(ctx, tx, p, run, "/run_id")
		if e != nil {
			return taskSpec{}, e
		}
		if len(current) == 0 {
			return taskSpec{}, fail(409, "NO_RESULTS", "В запуске нет завершённых сессий с оценкой")
		}
		baseline := []Object{}
		if id := str(o, "baseline_run_id"); id != "" {
			if _, baseline, e = measuredCases(ctx, tx, p, id, "/baseline_run_id"); e != nil {
				return taskSpec{}, e
			}
		}
		context := Object{"brief_id": link["brief_id"], "brief_revision": link["brief_revision"], "baseline_run_id": o["baseline_run_id"]}
		return taskSpec{input: Object{"plan": link["content"], "current": current, "baseline": baseline}, context: context, target: run}, nil
	})
}

func measuredCases(ctx context.Context, q Queryer, project, run, path string) (Object, []Object, error) {
	link, e := record(ctx, q, `SELECT jsonb_build_object('status',r.status,'content',v.content,'brief_id',f.brief_id,'brief_revision',f.brief_revision) FROM runs r JOIN plan_runs l ON l.run_id=r.id JOIN plans p ON p.id=l.plan_id
		JOIN plan_revisions v ON v.plan_id=l.plan_id AND v.revision=l.plan_revision JOIN profiles f ON f.id=p.profile_id WHERE r.project_id=$1 AND r.id=$2`, project, run)
	if e != nil {
		return nil, nil, invalidAt(path, "PLAN_RUN_REQUIRED", "Нужен запуск этого проекта, созданный из плана")
	}
	if !terminal(str(link, "status")) {
		return nil, nil, invalidAt(path, "RUN_ACTIVE", "Запуск ещё не завершён")
	}
	rows, e := records(ctx, q, `SELECT jsonb_build_object('case_key',b.case_key,'session_id',s.id,'assessment',j.assessment,'evidence',coalesce((SELECT jsonb_agg(jsonb_build_object('artifact_id',x.id,'sha256',x.sha256,'size_bytes',x.size_bytes::text,'mime',x.mime,'kind',x.kind) ORDER BY x.kind,x.id)
		FROM artifact_index x WHERE x.session_id=s.id AND x.attempt_no=s.current_attempt_no AND NOT x.delete_pending),'[]'))
		FROM sessions s JOIN plan_runs l ON l.run_id=s.run_id JOIN plan_bindings b ON b.plan_id=l.plan_id AND b.plan_revision=l.plan_revision AND b.scenario_version_id=s.scenario_version_id
		JOIN evaluation_jobs j ON j.id=s.primary_evaluation_id WHERE s.run_id=$1 AND s.status='completed' ORDER BY b.case_key,s.repetition_index`, run)
	return link, rows, e
}

// summaryResult rejects findings that refer to unknown cases or foreign evidence.
func (a *App) summaryResult(ctx context.Context, t task, o Object) (taskApply, *issue, error) {
	keys := map[string]bool{}
	for _, c := range objects(sub(obj(t.input), "plan")["cases"]) {
		keys[str(c, "key")] = true
	}
	known := map[string]string{}
	for _, field := range []string{"current", "baseline"} {
		for _, c := range objects(obj(t.input)[field]) {
			for _, ref := range objects(c["evidence"]) {
				known[str(ref, "artifact_id")] = str(ref, "sha256")
			}
		}
	}
	for i, finding := range objects(o["findings"]) {
		if !keys[str(finding, "case_key")] {
			return nil, &issue{"INVALID_PROVIDER_RESPONSE", fmt.Sprintf("/findings/%d/case_key", i), "Вывод ссылается на неизвестный случай"}, nil
		}
		for j, ref := range objects(finding["evidence"]) {
			if sha, ok := known[str(ref, "artifact_id")]; !ok || sha != str(ref, "sha256") {
				return nil, &issue{"INVALID_PROVIDER_RESPONSE", fmt.Sprintf("/findings/%d/evidence/%d", i, j), "Вывод ссылается на материал вне переданных результатов"}, nil
			}
		}
	}
	var baseline any
	if id := str(t.context, "baseline_run_id"); id != "" {
		baseline = id
	}
	return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
		id := ID()
		_, e := tx.Exec(ctx, "INSERT INTO result_summaries(id,project_id,run_id,baseline_run_id,task_id,content) VALUES($1,$2,$3,$4,$5,$6)", id, t.project, t.target, baseline, t.id, encode(o))
		return id, 1, e
	}, nil, nil
}
