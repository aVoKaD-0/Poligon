package platform

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/jackc/pgx/v5"
)

var readTools = []string{"list_clients", "get_client", "search_slots", "list_orders", "get_order"}

const planRecord = `SELECT jsonb_build_object('id',p.id,'revision',v.revision,'profile',jsonb_build_object('id',p.profile_id,'revision',p.profile_revision),'kind',p.kind,'state',CASE WHEN v.revision=p.revision THEN p.state ELSE 'stale' END,'content',v.content,'capabilities',p.capabilities,
	'approval',(SELECT jsonb_build_object('id',a.id,'agent_version_id',a.agent_version_id,'allowed_tools',a.allowed_tools,'approved_cost_minor',a.approved_cost_minor,'accepted_gaps',a.accepted_gaps,'approved_by',a.approved_by,'approved_at',a.approved_at) FROM plan_approvals a WHERE a.plan_id=p.id AND a.plan_revision=v.revision AND a.revoked_at IS NULL),
	'bindings',(SELECT jsonb_agg(jsonb_build_object('case_key',b.case_key,'scenario_version_id',b.scenario_version_id) ORDER BY b.case_key) FROM plan_bindings b WHERE b.plan_id=p.id AND b.plan_revision=v.revision))
	FROM plans p JOIN plan_revisions v ON v.plan_id=p.id`

func planView(v Object) Object {
	if v["approval"] == nil {
		delete(v, "approval")
	}
	bindings := objects(v["bindings"])
	delete(v, "bindings")
	if str(v, "state") == "published" {
		ids := []any{}
		for _, b := range bindings {
			ids = append(ids, b["scenario_version_id"])
		}
		v["case_bindings"], v["scenario_version_ids"] = bindings, ids
	}
	return v
}

func loadPlan(ctx context.Context, q Queryer, project, id string, revision int) (Object, error) {
	if !validID(id) {
		return nil, notFound()
	}
	v, e := record(ctx, q, planRecord+" WHERE p.project_id=$1 AND p.id=$2 AND v.revision=CASE WHEN $3=0 THEN p.revision ELSE $3 END", project, id, revision)
	if e != nil {
		return nil, e
	}
	return planView(v), nil
}

func (a *App) listPlans(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	items, e := records(r.Context(), a.DB.Pool, planRecord+" WHERE p.project_id=$1 AND v.revision=p.revision ORDER BY p.created_at DESC,p.id LIMIT 1000", r.PathValue("project_id"))
	for i := range items {
		items[i] = planView(items[i])
	}
	return Object{"items": items}, e
}

func (a *App) getPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	revision, e := queryRevision(r)
	if e != nil {
		return nil, e
	}
	v, e := loadPlan(r.Context(), a.DB.Pool, r.PathValue("project_id"), r.PathValue("id"), revision)
	if e == nil {
		writeCommand(w, &commandResult{200, v})
	}
	return nil, e
}

// planStructure rejects a plan that cannot be stored even as a draft.
func planStructure(plan, profile, capabilities Object, kind string) (string, string) {
	known := map[string]bool{}
	for _, requirement := range objects(profile["requirements"]) {
		known[str(requirement, "key")] = true
	}
	seen := map[string]bool{}
	for i, c := range objects(plan["cases"]) {
		at := fmt.Sprintf("/cases/%d", i)
		if key := str(c, "key"); seen[key] {
			return at + "/key", "Ключ случая повторяется"
		} else {
			seen[key] = true
		}
		for j, key := range stringsOf(c["requirements"]) {
			if !known[key] {
				return fmt.Sprintf("%s/requirements/%d", at, j), "Требование отсутствует в профиле"
			}
		}
		if extra := missing(stringsOf(c["tools"]), stringsOf(capabilities["tools"])); len(extra) > 0 {
			return at + "/tools", "Среда не поддерживает инструмент " + extra[0]
		}
		if kind == "probe" {
			if extra := missing(stringsOf(c["tools"]), readTools); len(extra) > 0 {
				return at + "/tools", "Проба разрешает только чтение, инструмент " + extra[0] + " запрещён"
			}
		}
	}
	return "", ""
}

// checkCases validates ready definitions against the registered catalog and plan limits.
// These problems do not block editing; they appear in the review.
func (a *App) checkCases(ctx context.Context, project string, plan, capabilities Object) ([]Object, error) {
	problems := []Object{}
	add := func(code, path, message string) {
		problems = append(problems, issue{code, path, message}.object())
	}
	environment, e := a.published(ctx, project, str(capabilities, "environment_version_id"), "environment")
	if e != nil {
		return nil, e
	}
	simulator, e := a.published(ctx, project, str(capabilities, "simulator_version_id"), "simulator")
	if e != nil {
		return nil, e
	}
	limits := sub(plan, "limits")
	ready := 0
	for i, c := range objects(plan["cases"]) {
		if str(c, "state") != "ready" {
			continue
		}
		ready++
		at := fmt.Sprintf("/cases/%d/definition", i)
		d := sub(c, "definition")
		before := len(problems)
		for _, kind := range []string{"environment", "simulator"} {
			if d[kind+"_version_id"] != capabilities[kind+"_version_id"] {
				add("CATALOG_MISMATCH", at+"/"+kind+"_version_id", "Версия отличается от каталога плана")
			}
		}
		for field, limit := range map[string]int{"max_client_turns": integer(limits, "max_turns", 0), "max_tool_calls": integer(limits, "max_calls", 0), "session_duration_ms": integer(limits, "deadline_seconds", 0) * 1000} {
			if integer(sub(d, "limits"), field, 0) > limit {
				add("LIMIT_EXCEEDED", at+"/limits/"+field, "Лимит случая больше лимита плана")
			}
		}
		for j, rule := range objects(d["fault_rules"]) {
			if !contains(stringsOf(capabilities["faults"]), str(rule, "fault_type")) {
				add("FAULT_UNSUPPORTED", fmt.Sprintf("%s/fault_rules/%d/fault_type", at, j), "Среда не поддерживает этот сбой")
			}
		}
		for j, rule := range objects(d["assertions"]) {
			if !contains(stringsOf(capabilities["rules"]), str(rule, "rule_id")) {
				add("RULE_UNSUPPORTED", fmt.Sprintf("%s/assertions/%d/rule_id", at, j), "Оценщик не поддерживает это правило")
			}
		}
		if len(problems) > before {
			continue
		}
		e := ValidateDefinition("scenario", d)
		if e == nil {
			if a.Validators == nil {
				return nil, fail(503, "DEPENDENCY_UNAVAILABLE", "Validators не настроены")
			}
			e = a.Validators.ValidateScenario(ctx, d, environment, simulator)
		}
		var api *APIError
		if errors.As(e, &api) && api.Status == 422 {
			details, _ := api.Details.(Object)
			if rows := objects(details["errors"]); len(rows) > 0 {
				for _, row := range rows {
					add(str(row, "code"), at+str(row, "path"), str(row, "message"))
				}
			} else {
				add("DEFINITION_INVALID", at+str(details, "path"), api.Message)
			}
		} else if e != nil {
			return nil, e
		}
	}
	if ready == 0 {
		add("NO_READY_CASES", "/cases", "Нужен хотя бы один готовый случай")
	}
	if len(problems) > 100 {
		problems = problems[:100]
	}
	return problems, nil
}

func (a *App) planCommand(w http.ResponseWriter, r *http.Request, role string) error {
	if e := a.authorize(r, role); e != nil {
		return e
	}
	return a.Config.Features.need(a.Config.Features.Planning, "ИИ-тестировщик")
}

// lockedPlan loads the latest revision and checks If-Match inside the transaction.
func lockedPlan(r *http.Request, tx pgx.Tx, roles ...string) (Object, error) {
	ctx, p := r.Context(), r.PathValue("project_id")
	if e := requireRole(ctx, tx, p, actor(ctx).ID, roles...); e != nil {
		return nil, e
	}
	v, e := loadPlan(ctx, tx, p, r.PathValue("id"), 0)
	if e != nil {
		return nil, e
	}
	return v, matchRevision(r, integer(v, "revision", 0))
}

func planState(v Object, allowed ...string) error {
	state := str(v, "state")
	if contains(allowed, state) {
		return nil
	}
	if state == "stale" {
		return fail(409, "PLAN_STALE", "Основа плана изменилась. Создайте копию или новый план")
	}
	return &APIError{409, "PLAN_STATE", "Действие недоступно в текущем состоянии плана", Object{"state": state, "allowed": allowed}}
}

func (a *App) editPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.planCommand(w, r, "editor"); e != nil {
		return nil, e
	}
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	return a.command(w, r, o, 200, func(tx pgx.Tx) (Object, error) {
		ctx, p := r.Context(), r.PathValue("project_id")
		v, e := lockedPlan(r, tx, "owner", "editor")
		if e != nil {
			return nil, e
		}
		if e = planState(v, "draft", "validated", "approved"); e != nil {
			return nil, e
		}
		ref := sub(v, "profile")
		profile, e := loadProfile(ctx, tx, p, str(ref, "id"), integer(ref, "revision", 0))
		if e != nil {
			return nil, e
		}
		if path, message := planStructure(o, sub(profile, "content"), sub(v, "capabilities"), str(v, "kind")); message != "" {
			return nil, invalidAt(path, "PLAN_STRUCTURE", message)
		}
		id, next := str(v, "id"), integer(v, "revision", 0)+1
		if _, e = tx.Exec(ctx, "INSERT INTO plan_revisions(plan_id,revision,content,author) VALUES($1,$2,$3,$4)", id, next, encode(o), actor(ctx).ID); e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "UPDATE plan_approvals SET revoked_at=now() WHERE plan_id=$1 AND revoked_at IS NULL", id); e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "UPDATE plans SET revision=$2,state='draft' WHERE id=$1", id, next); e != nil {
			return nil, e
		}
		if e = audit(ctx, tx, p, actor(ctx).ID, "plan.updated", id); e != nil {
			return nil, e
		}
		return loadPlan(ctx, tx, p, id, 0)
	})
}

func (a *App) validatePlan(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.authorize(r, "editor"); e != nil {
		return nil, e
	}
	if e := a.testerReady(); e != nil {
		return nil, e
	}
	if e := noBody(w, r); e != nil {
		return nil, e
	}
	// Validation is deterministic: no budget and no external model.
	return a.startTester(w, r, Object{}, "ValidatePlan", func(ctx context.Context, tx pgx.Tx, p string) (taskSpec, error) {
		v, e := lockedPlan(r, tx, "owner", "editor")
		if e != nil {
			return taskSpec{}, e
		}
		if e = planState(v, "draft", "validated"); e != nil {
			return taskSpec{}, e
		}
		ref := sub(v, "profile")
		profile, e := loadProfile(ctx, tx, p, str(ref, "id"), integer(ref, "revision", 0))
		if e != nil {
			return taskSpec{}, e
		}
		return taskSpec{input: Object{"profile": profile["content"], "plan": v["content"], "capabilities": v["capabilities"]}, target: str(v, "id"), targetRevision: integer(v, "revision", 0)}, nil
	})
}

// reviewResult combines the provider's review with catalog checks of Platform. The RPC
// input has no plan ID, so the stored reference always comes from the job.
func (a *App) reviewResult(ctx context.Context, t task, o Object) (taskApply, *issue, error) {
	plan, e := loadPlan(ctx, a.DB.Pool, t.project, t.target, t.targetRevision)
	if e != nil {
		return nil, nil, e
	}
	content := sub(plan, "content")
	own, e := a.checkCases(ctx, t.project, content, sub(plan, "capabilities"))
	if e != nil {
		var api *APIError
		if errors.As(e, &api) {
			return nil, &issue{api.Code, "/capabilities", "Каталог среды или симулятора недоступен. Повторите проверку"}, nil
		}
		return nil, nil, e
	}
	states := map[string]string{}
	for _, c := range objects(content["cases"]) {
		states[str(c, "key")] = str(c, "state")
	}
	for i, key := range stringsOf(o["ready"]) {
		if states[key] != "ready" {
			return nil, &issue{"INVALID_PROVIDER_RESPONSE", fmt.Sprintf("/ready/%d", i), "Проверка отметила готовым неизвестный или неготовый случай"}, nil
		}
	}
	issues, _ := o["issues"].([]any)
	for _, problem := range own {
		if len(issues) < 100 {
			issues = append(issues, problem)
		}
	}
	valid, _ := o["valid"].(bool)
	valid = valid && len(own) == 0 && len(stringsOf(o["ready"])) > 0
	o["issues"], o["valid"], o["plan"] = issues, valid, Object{"id": t.target, "revision": t.targetRevision}
	return func(ctx context.Context, tx pgx.Tx) (string, int, error) {
		id := ID()
		if _, e := tx.Exec(ctx, "INSERT INTO plan_reviews(id,project_id,plan_id,plan_revision,task_id,content) VALUES($1,$2,$3,$4,$5,$6)", id, t.project, t.target, t.targetRevision, t.id, encode(o)); e != nil {
			return "", 0, e
		}
		_, e := tx.Exec(ctx, "UPDATE plans SET state=CASE WHEN $2 THEN 'validated' ELSE 'draft' END WHERE id=$1 AND state IN('draft','validated')", t.target, valid)
		return id, 1, e
	}, nil, nil
}

func (a *App) getReview(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.projectContent(r, "plan_reviews")
}
func (a *App) getSummary(w http.ResponseWriter, r *http.Request) (any, error) {
	return a.projectContent(r, "result_summaries")
}
func (a *App) projectContent(r *http.Request, table string) (any, error) {
	if e := a.authorize(r, ""); e != nil {
		return nil, e
	}
	id, e := pk(r, "id")
	if e != nil {
		return nil, e
	}
	return record(r.Context(), a.DB.Pool, "SELECT content FROM "+table+" WHERE project_id=$1 AND id=$2", r.PathValue("project_id"), id)
}

func readyCases(content Object) []Object {
	out := []Object{}
	for _, c := range objects(content["cases"]) {
		if str(c, "state") == "ready" {
			out = append(out, c)
		}
	}
	return out
}

func (a *App) approvePlan(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.planCommand(w, r, "owner"); e != nil {
		return nil, e
	}
	o, e := input(w, r)
	if e != nil {
		return nil, e
	}
	return a.command(w, r, o, 200, func(tx pgx.Tx) (Object, error) {
		ctx, p := r.Context(), r.PathValue("project_id")
		v, e := lockedPlan(r, tx, "owner")
		if e != nil {
			return nil, e
		}
		if e = planState(v, "validated"); e != nil {
			return nil, e
		}
		id, revision, content := str(v, "id"), integer(v, "revision", 0), sub(v, "content")
		agent, e := record(ctx, tx, "SELECT to_jsonb(v) FROM versions v WHERE v.project_id=$1 AND v.id=$2 AND v.kind='agent' AND v.status='published'", p, str(o, "agent_version_id"))
		if e != nil {
			return nil, invalidAt("/agent_version_id", "UNKNOWN_AGENT", "Нужна опубликованная версия агента этого проекта")
		}
		if str(sub(agent, "definition"), "adapter") != "http-json-v1" {
			return nil, invalidAt("/agent_version_id", "AGENT_ADAPTER", "План поддерживает только текстового агента http-json-v1")
		}
		allowed := stringsOf(o["allowed_tools"])
		available := stringsOf(sub(v, "capabilities")["tools"])
		if str(v, "kind") == "probe" {
			available = readTools
		}
		if extra := missing(allowed, available); len(extra) > 0 {
			return nil, invalidAt("/allowed_tools", "TOOL_NOT_ALLOWED", "Инструмент недоступен для этого плана: "+extra[0])
		}
		for _, c := range readyCases(content) {
			if need := missing(stringsOf(c["tools"]), allowed); len(need) > 0 {
				return nil, &APIError{422, "VALIDATION_ERROR", "Для готового случая не разрешён нужный инструмент", Object{"path": "/allowed_tools", "code": "TOOL_REQUIRED", "case_key": c["key"], "tools": need}}
			}
		}
		review, e := record(ctx, tx, "SELECT content FROM plan_reviews WHERE plan_id=$1 AND plan_revision=$2 ORDER BY created_at DESC LIMIT 1", id, revision)
		if e != nil {
			return nil, e
		}
		if e = checkGaps(content, review, stringsOf(o["accepted_gaps"])); e != nil {
			return nil, e
		}
		_, contentSHA, _ := canonical(content)
		_, capabilitySHA, _ := canonical(v["capabilities"])
		approval := ID()
		if _, e = tx.Exec(ctx, `INSERT INTO plan_approvals(id,plan_id,plan_revision,content_sha256,capabilities_sha256,agent_version_id,agent_sha256,allowed_tools,approved_cost_minor,accepted_gaps,approved_by)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, approval, id, revision, contentSHA, capabilitySHA, agent["id"], agent["definition_sha256"], encode(o["allowed_tools"]), stringNumber(o["approved_cost_minor"]), encode(o["accepted_gaps"]), actor(ctx).ID); e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "UPDATE plans SET state='approved' WHERE id=$1", id); e != nil {
			return nil, e
		}
		if e = audit(ctx, tx, p, actor(ctx).ID, "plan.approved", approval); e != nil {
			return nil, e
		}
		return loadPlan(ctx, tx, p, id, 0)
	})
}

// checkGaps blocks approval on a critical gap. Every other gap must be listed explicitly.
func checkGaps(content, review Object, accepted []string) error {
	gaps := append(stringsOf(content["uncovered"]), stringsOf(review["uncovered"])...)
	critical := []string{}
	ready := stringsOf(review["ready"])
	for _, c := range objects(content["cases"]) {
		key := str(c, "key")
		if str(c, "state") == "ready" && contains(ready, key) {
			continue
		}
		if str(c, "priority") == "critical" {
			critical = append(critical, key)
		} else {
			gaps = append(gaps, key)
		}
	}
	if len(critical) > 0 {
		return &APIError{409, "CRITICAL_GAP", "Критический случай не готов, согласование невозможно", Object{"path": "/cases", "case_keys": critical}}
	}
	if open := missing(gaps, accepted); len(open) > 0 {
		return &APIError{422, "VALIDATION_ERROR", "Перечислите пропуски, которые вы принимаете", Object{"path": "/accepted_gaps", "code": "GAPS_NOT_ACCEPTED", "gaps": open}}
	}
	return nil
}

func (a *App) forkPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.planCommand(w, r, "editor"); e != nil {
		return nil, e
	}
	if e := noBody(w, r); e != nil {
		return nil, e
	}
	return a.command(w, r, Object{}, 201, func(tx pgx.Tx) (Object, error) {
		ctx, p, id := r.Context(), r.PathValue("project_id"), ID()
		v, e := lockedPlan(r, tx, "owner", "editor")
		if e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "INSERT INTO plans(id,project_id,kind,profile_id,profile_revision,capabilities,forked_from) SELECT $1,project_id,kind,profile_id,profile_revision,capabilities,id FROM plans WHERE id=$2", id, v["id"]); e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, "INSERT INTO plan_revisions(plan_id,revision,content,author) VALUES($1,1,$2,$3)", id, encode(v["content"]), actor(ctx).ID); e != nil {
			return nil, e
		}
		if e = audit(ctx, tx, p, actor(ctx).ID, "plan.forked", id); e != nil {
			return nil, e
		}
		return loadPlan(ctx, tx, p, id, 0)
	})
}

// activeApproval confirms that nothing the owner agreed to has changed.
func activeApproval(ctx context.Context, q Queryer, v Object) (Object, error) {
	approval, e := record(ctx, q, "SELECT to_jsonb(a)||jsonb_build_object('current_agent_sha256',g.definition_sha256) FROM plan_approvals a JOIN versions g ON g.id=a.agent_version_id WHERE a.plan_id=$1 AND a.plan_revision=$2 AND a.revoked_at IS NULL", v["id"], integer(v, "revision", 0))
	if e != nil {
		return nil, fail(409, "APPROVAL_REQUIRED", "Нет действующего согласия владельца на эту редакцию плана")
	}
	_, contentSHA, _ := canonical(v["content"])
	_, capabilitySHA, _ := canonical(v["capabilities"])
	if contentSHA != str(approval, "content_sha256") || capabilitySHA != str(approval, "capabilities_sha256") || str(approval, "agent_sha256") != str(approval, "current_agent_sha256") {
		return nil, fail(409, "PLAN_STALE", "Согласованные данные изменились, нужно новое согласие")
	}
	return approval, nil
}

// publishPlan allocates resources first and publishes each case after both validators
// accept it with its real dataset item. Progress is stored case by case, so a repeated
// call continues an interrupted publication with the same resources.
func (a *App) publishPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	if e := a.planCommand(w, r, "owner"); e != nil {
		return nil, e
	}
	if e := noBody(w, r); e != nil {
		return nil, e
	}
	if done, e := a.replayed(w, r, Object{}); done || e != nil {
		return nil, e
	}
	ctx, p := r.Context(), r.PathValue("project_id")
	var plan Object
	e := a.DB.Tx(ctx, func(tx pgx.Tx) error {
		var e error
		if plan, e = lockedPlan(r, tx, "owner"); e != nil {
			return e
		}
		if e = planState(plan, "approved", "published"); e != nil || str(plan, "state") == "published" {
			return e
		}
		if _, e = activeApproval(ctx, tx, plan); e != nil {
			return e
		}
		return allocateCases(ctx, tx, p, plan)
	})
	if e != nil {
		return nil, e
	}
	id, revision := str(plan, "id"), integer(plan, "revision", 0)
	if str(plan, "state") != "published" {
		fresh, e := a.capabilities(ctx, p)
		if e != nil {
			return nil, e
		}
		_, now, _ := canonical(fresh)
		_, agreed, _ := canonical(plan["capabilities"])
		if now != agreed {
			return nil, fail(409, "PLAN_STALE", "Каталог среды или оценщика изменился после согласования")
		}
		if e = a.publishCases(ctx, p, plan); e != nil {
			return nil, e
		}
	}
	return a.command(w, r, Object{}, 200, func(tx pgx.Tx) (Object, error) {
		v, e := lockedPlan(r, tx, "owner")
		if e != nil {
			return nil, e
		}
		if e = planState(v, "approved", "published"); e != nil {
			return nil, e
		}
		if str(v, "state") == "approved" {
			if _, e = activeApproval(ctx, tx, v); e != nil {
				return nil, e
			}
			var open, bound int
			if e = tx.QueryRow(ctx, "SELECT count(*) FILTER(WHERE scenario_version_id IS NULL),count(*) FROM plan_bindings WHERE plan_id=$1 AND plan_revision=$2", id, revision).Scan(&open, &bound); e != nil {
				return nil, e
			}
			if open > 0 || bound != len(readyCases(sub(v, "content"))) {
				return nil, fail(409, "PUBLICATION_INCOMPLETE", "Публикация не завершена. Повторите команду")
			}
			if _, e = tx.Exec(ctx, "UPDATE plans SET state='published' WHERE id=$1", id); e != nil {
				return nil, e
			}
			if e = audit(ctx, tx, p, actor(ctx).ID, "plan.published", id); e != nil {
				return nil, e
			}
		}
		return loadPlan(ctx, tx, p, id, 0)
	})
}

func caseSource(c Object) string { _, h, _ := canonical(c["definition"]); return h }

func allocateCases(ctx context.Context, tx pgx.Tx, project string, plan Object) error {
	id, revision := str(plan, "id"), integer(plan, "revision", 0)
	for _, c := range readyCases(sub(plan, "content")) {
		key, source := str(c, "key"), caseSource(c)
		var exists bool
		if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM plan_bindings WHERE plan_id=$1 AND plan_revision=$2 AND case_key=$3)", id, revision, key).Scan(&exists); e != nil {
			return e
		}
		if exists {
			continue
		}
		// An unchanged case keeps the scenario version of the plan it was forked from, which
		// makes the two runs comparable.
		tag, e := tx.Exec(ctx, `INSERT INTO plan_bindings(plan_id,plan_revision,case_key,resource_id,dataset_item_id,source_sha256,scenario_version_id,reused)
			SELECT $1,$2,$3,b.resource_id,b.dataset_item_id,b.source_sha256,b.scenario_version_id,true FROM plans p JOIN plans s ON s.id=p.forked_from AND s.state='published'
			JOIN plan_bindings b ON b.plan_id=s.id AND b.plan_revision=s.revision AND b.case_key=$3 AND b.source_sha256=$4 WHERE p.id=$1 AND b.scenario_version_id IS NOT NULL`, id, revision, key, source)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 1 {
			continue
		}
		resource, dataset := ID(), ID()
		name := []rune(key + ": " + str(c, "goal"))
		if len(name) > 200 {
			name = name[:200]
		}
		if _, e = tx.Exec(ctx, "INSERT INTO resources(id,project_id,kind,title,dataset_item_id) VALUES($1,$2,'scenario',$3,$4)", resource, project, string(name), dataset); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "INSERT INTO plan_bindings(plan_id,plan_revision,case_key,resource_id,dataset_item_id,source_sha256) VALUES($1,$2,$3,$4,$5,$6)", id, revision, key, resource, dataset, source); e != nil {
			return e
		}
	}
	return nil
}

// rebind replaces the template dataset item everywhere in a definition.
func rebind(v any, from, to string) any {
	switch x := v.(type) {
	case string:
		if x == from {
			return to
		}
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = rebind(x[i], from, to)
		}
		return out
	case map[string]any:
		out := Object{}
		for k := range x {
			out[k] = rebind(x[k], from, to)
		}
		return out
	}
	return v
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func (a *App) publishCases(ctx context.Context, project string, plan Object) error {
	id, revision := str(plan, "id"), integer(plan, "revision", 0)
	capabilities := sub(plan, "capabilities")
	environment, e := a.published(ctx, project, str(capabilities, "environment_version_id"), "environment")
	if e != nil {
		return e
	}
	simulator, e := a.published(ctx, project, str(capabilities, "simulator_version_id"), "simulator")
	if e != nil {
		return e
	}
	for _, c := range readyCases(sub(plan, "content")) {
		var resource, dataset string
		var bound *string
		if e = a.DB.Pool.QueryRow(ctx, "SELECT resource_id::text,dataset_item_id::text,scenario_version_id::text FROM plan_bindings WHERE plan_id=$1 AND plan_revision=$2 AND case_key=$3", id, revision, str(c, "key")).Scan(&resource, &dataset, &bound); e != nil {
			return e
		}
		if bound != nil {
			continue
		}
		template := sub(c, "definition")
		from := str(template, "dataset_item_id")
		if !uuidText.MatchString(from) {
			return invalidAt("/dataset_item_id", "DATASET_ITEM", "Некорректный шаблонный dataset_item_id")
		}
		d := rebind(template, from, dataset).(map[string]any)
		if e = ValidateDefinition("scenario", d); e != nil {
			return e
		}
		if e = a.Validators.ValidateScenario(ctx, d, environment, simulator); e != nil {
			return e
		}
		_, h, e := canonical(d)
		if e != nil {
			return e
		}
		e = a.DB.Tx(ctx, func(tx pgx.Tx) error {
			version := ID()
			tag, e := tx.Exec(ctx, "UPDATE plan_bindings SET scenario_version_id=NULL WHERE plan_id=$1 AND plan_revision=$2 AND case_key=$3 AND scenario_version_id IS NULL", id, revision, str(c, "key"))
			if e != nil || tag.RowsAffected() == 0 {
				return e // a parallel call has already published this case
			}
			if _, e = tx.Exec(ctx, "INSERT INTO versions(id,project_id,parent_id,kind,version_number,status,definition,definition_sha256,published_at) VALUES($1,$2,$3,'scenario',1,'published',$4,$5,now())", version, project, resource, encode(d), h); e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, "UPDATE plan_bindings SET scenario_version_id=$4 WHERE plan_id=$1 AND plan_revision=$2 AND case_key=$3", id, revision, str(c, "key"), version); e != nil {
				return e
			}
			return audit(ctx, tx, project, actor(ctx).ID, "version.published", version)
		})
		if e != nil {
			return e
		}
	}
	return nil
}
