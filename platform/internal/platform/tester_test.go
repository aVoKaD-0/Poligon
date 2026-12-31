package platform

import (
	"context"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (f *v2Fixture) brief(t *testing.T) Object {
	t.Helper()
	content := example(t, "BriefInput")
	content["agent_version_id"] = f.agent
	v := f.do(t, "POST", "/briefs", content, 0, 201)
	return f.do(t, "POST", "/briefs/"+str(v, "id")+"/submit", nil, 1, 200)
}
func analysis(brief Object, external bool) Object {
	return Object{"brief": ref(brief), "limits": budget(), "allow_external_model": external}
}
func (f *v2Fixture) profile(t *testing.T) Object {
	t.Helper()
	job := f.job(t, f.do(t, "POST", "/tester/analyze", analysis(f.brief(t), false), 0, 202), "completed")
	return f.do(t, "GET", "/tester/profiles/"+str(sub(job, "output"), "id"), nil, 0, 200)
}
func planRequest(profile Object, kind string) Object {
	return Object{"profile": ref(profile), "kind": kind, "limits": budget(), "allow_external_model": false}
}
func (f *v2Fixture) plan(t *testing.T, profile Object, kind string) Object {
	t.Helper()
	job := f.job(t, f.do(t, "POST", "/tester/plans", planRequest(profile, kind), 0, 202), "completed")
	return f.do(t, "GET", "/tester/plans/"+str(sub(job, "output"), "id"), nil, 0, 200)
}
func (f *v2Fixture) validated(t *testing.T, plan Object) Object {
	t.Helper()
	path := "/tester/plans/" + str(plan, "id")
	job := f.job(t, f.do(t, "POST", path+"/validate", nil, integer(plan, "revision", 0), 202), "completed")
	review := f.do(t, "GET", "/tester/reviews/"+str(sub(job, "output"), "id"), nil, 0, 200)
	if str(sub(review, "plan"), "id") != str(plan, "id") || review["valid"] != true {
		t.Fatalf("review: %v", review)
	}
	return f.do(t, "GET", path, nil, 0, 200)
}
func (f *v2Fixture) consent() Object {
	return Object{"agent_version_id": f.agent, "allowed_tools": []any{"create_order", "list_orders"}, "approved_cost_minor": 10000, "accepted_gaps": []any{}, "sandbox_confirmed": true}
}
func (f *v2Fixture) published(t *testing.T) Object {
	t.Helper()
	v := f.validated(t, f.plan(t, f.profile(t), "test"))
	path := "/tester/plans/" + str(v, "id")
	f.do(t, "POST", path+"/approve", f.consent(), 1, 200)
	return f.do(t, "POST", path+"/publish", nil, 1, 200)
}
func (f *v2Fixture) execution(repeats int) Object {
	return Object{"agent_version_id": f.agent, "repeats": repeats, "seed": 7, "concurrency": 1}
}

func TestPlanFromBriefToExplanation(t *testing.T) {
	f := newV2(t)
	plan := f.published(t)
	if str(plan, "state") != "published" || len(objects(plan["case_bindings"])) != 1 {
		t.Fatalf("published plan: %v", plan)
	}
	path := "/tester/plans/" + str(plan, "id")
	scenario := str(objects(plan["case_bindings"])[0], "scenario_version_id")

	// The scenario of a plan cannot be started or changed around the consent.
	o := f.runRequest()
	o["scenario_version_ids"] = []any{scenario}
	w := f.request("POST", f.base+"/runs", o, map[string]string{"Idempotency-Key": ID()})
	if errorCode(requireStatus(t, w, 403)) != "PLAN_APPROVAL_REQUIRED" {
		t.Fatal(w.Body)
	}

	key := ID()
	started := f.send(t, "POST", path+"/runs", f.execution(2), 1, 202, key)
	if again := f.send(t, "POST", path+"/runs", f.execution(2), 1, 202, key); again["run_id"] != started["run_id"] {
		t.Fatal("repeated command created another run")
	}
	run := str(started, "run_id")
	var frozen []byte
	if e := f.a.DB.Pool.QueryRow(context.Background(), "SELECT a.plan FROM execution_attempts a JOIN sessions s ON s.id=a.session_id WHERE s.run_id=$1 LIMIT 1", run).Scan(&frozen); e != nil {
		t.Fatal(e)
	}
	policy := sub(obj(frozen), "tester_policy")
	if e := validateComponent("ExecutionPolicy", policy); e != nil {
		t.Fatal(e, policy)
	}
	// Estimate 100 per series, two repeats, two sessions, two attempts for each session.
	if str(policy, "approval_id") != str(sub(plan, "approval"), "id") || integer(policy, "cost_ceiling_minor", 0) != 50 {
		t.Fatalf("policy: %v", policy)
	}
	w = f.request("POST", f.base+"/runs/"+run+"/retry", Object{}, map[string]string{"Idempotency-Key": ID()})
	if w.Code < 400 {
		t.Fatal("ordinary retry bypassed the plan")
	}

	explain := Object{"run_id": run, "limits": budget(), "allow_external_model": false}
	if got := f.do(t, "POST", "/tester/explain", explain, 0, 422); got == nil {
		t.Fatal("explained an active run")
	}
	f.finishSession(t, run, "fail", Object{"cost_status": "reported", "reported_cost_minor": 30})
	f.finishSession(t, run, "pass", Object{"cost_status": "unknown"})
	if e := f.a.SettlePlanRuns(context.Background()); e != nil {
		t.Fatal(e)
	}
	var spent int64
	var uncertain bool
	if e := f.a.DB.Pool.QueryRow(context.Background(), "SELECT spent_minor,cost_uncertain FROM plan_runs WHERE run_id=$1", run).Scan(&spent, &uncertain); e != nil || spent != 80 || !uncertain {
		t.Fatalf("settlement: %d %v %v", spent, uncertain, e)
	}

	before := f.request("GET", f.base+"/runs/"+run+"/report", nil, nil).Body.String()
	job := f.job(t, f.do(t, "POST", "/tester/explain", explain, 0, 202), "completed")
	f.do(t, "GET", "/tester/summaries/"+str(sub(job, "output"), "id"), nil, 0, 200)
	if e := validateComponent("ExplainFindingsInput", obj(f.remote.inputs[str(job, "job_id")])); e != nil {
		t.Fatal(e)
	}
	if after := f.request("GET", f.base+"/runs/"+run+"/report", nil, nil).Body.String(); after != before {
		t.Fatal("explanation changed the primary report")
	}

	// A fork of an unchanged plan reuses the same scenario version, so runs are comparable.
	fork := f.do(t, "POST", path+"/fork", nil, 1, 201)
	fork = f.validated(t, fork)
	f.do(t, "POST", "/tester/plans/"+str(fork, "id")+"/approve", f.consent(), 1, 200)
	fork = f.do(t, "POST", "/tester/plans/"+str(fork, "id")+"/publish", nil, 1, 200)
	if str(objects(fork["case_bindings"])[0], "scenario_version_id") != scenario {
		t.Fatal("fork created a second scenario version")
	}
	next := f.execution(1)
	next["baseline_run_id"] = run
	f.do(t, "POST", "/tester/plans/"+str(fork, "id")+"/runs", next, 1, 202)
	for _, list := range []string{"/tester/jobs", "/tester/plans", "/tester/profiles", "/briefs"} {
		if len(objects(f.do(t, "GET", list, nil, 0, 200)["items"])) == 0 {
			t.Fatal("empty list", list)
		}
	}
}

func TestConsentRulesAndRaces(t *testing.T) {
	f := newV2(t)
	plan := f.validated(t, f.plan(t, f.profile(t), "test"))
	path := "/tester/plans/" + str(plan, "id")

	editor, viewer, stranger := f.member(t, "editor"), f.member(t, "viewer"), f.member(t, "")
	editor.do(t, "POST", path+"/approve", f.consent(), 1, 403)
	viewer.do(t, "POST", path+"/validate", nil, 1, 403)
	viewer.do(t, "GET", path, nil, 0, 200)
	stranger.do(t, "GET", path, nil, 0, 404)

	f.do(t, "POST", path+"/approve", f.consent(), 9, 412)
	o := f.consent()
	o["allowed_tools"] = []any{"list_orders"}
	f.do(t, "POST", path+"/approve", o, 1, 422)
	o["allowed_tools"] = []any{"create_order", "list_orders", "cancel_order"}
	f.do(t, "POST", path+"/approve", o, 1, 422)
	o = f.consent()
	o["sandbox_confirmed"] = false
	f.do(t, "POST", path+"/approve", o, 1, 422)

	codes, group := make([]int, 6), sync.WaitGroup{}
	for i := range codes {
		group.Go(func() {
			codes[i] = f.request("POST", f.base+path+"/approve", f.consent(), map[string]string{"Idempotency-Key": ID(), "If-Match": `"1"`}).Code
		})
	}
	group.Wait()
	granted := 0
	for _, code := range codes {
		if code == 200 {
			granted++
		} else if code != 409 {
			t.Fatal(codes)
		}
	}
	if granted != 1 {
		t.Fatal("several consents", codes)
	}

	// Editing withdraws the consent.
	content := sub(f.do(t, "GET", path, nil, 0, 200), "content")
	edited := f.do(t, "PATCH", path, content, 1, 200)
	if str(edited, "state") != "draft" || integer(edited, "revision", 0) != 2 || edited["approval"] != nil {
		t.Fatalf("edited: %v", edited)
	}
	f.do(t, "POST", path+"/publish", nil, 2, 409)
	objects(content["cases"])[0]["requirements"] = []any{"UNKNOWN"}
	f.do(t, "PATCH", path, content, 2, 422)
	if old := f.do(t, "GET", path+"?revision=1", nil, 0, 200); str(old, "state") != "stale" {
		t.Fatal("old revision", old["state"])
	}
}

func TestCriticalGapAndProfileUpdate(t *testing.T) {
	f := newV2(t)
	normal := f.remote.reply
	f.remote.reply = func(operation string, input Object, id string) (any, int, error) {
		o, spent, e := normal(operation, input, id)
		if operation == "GeneratePlan" {
			plan := o.(Object)
			second := obj(encode(objects(plan["cases"])[0]))
			second["key"], second["state"] = "CASE-2", "blocked"
			delete(second, "definition")
			second["reason"] = "Нет инструмента"
			plan["cases"] = []any{objects(plan["cases"])[0], second}
		}
		return o, spent, e
	}
	profile := f.profile(t)
	job := f.job(t, f.do(t, "POST", "/tester/plans", planRequest(profile, "test"), 0, 202), "completed")
	plan := f.do(t, "GET", "/tester/plans/"+str(sub(job, "output"), "id"), nil, 0, 200)
	plan = f.validated(t, plan)
	path := "/tester/plans/" + str(plan, "id")
	if errorCode(f.do(t, "POST", path+"/approve", f.consent(), 1, 409)) != "CRITICAL_GAP" {
		t.Fatal("critical gap accepted")
	}

	refine := Object{"profile": ref(profile), "answers": []any{}, "probe_run_ids": []any{}, "limits": budget(), "allow_external_model": false}
	first := f.do(t, "POST", "/tester/refine", refine, 0, 202)
	second := f.do(t, "POST", "/tester/refine", refine, 0, 202)
	f.job(t, first, "completed")
	f.job(t, second, "superseded")
	if v := f.do(t, "GET", path, nil, 0, 200); str(v, "state") != "stale" {
		t.Fatal("plan of an old profile is", v["state"])
	}
	f.do(t, "POST", path+"/validate", nil, 1, 409)
	f.do(t, "POST", "/tester/plans", planRequest(profile, "test"), 0, 409)
}

func TestTaskRepeatsLateResultAndCancellation(t *testing.T) {
	f := newV2(t)
	normal := f.remote.reply
	brief := f.brief(t)

	// A lost answer is repeated with the same ID and bytes.
	failures := 0
	f.remote.reply = func(operation string, input Object, id string) (any, int, error) {
		if failures++; failures <= 2 {
			return nil, 0, status.Error(codes.Unavailable, "lost")
		}
		return normal(operation, input, id)
	}
	key := ID()
	started := f.send(t, "POST", "/tester/analyze", analysis(brief, false), 0, 202, key)
	if again := f.send(t, "POST", "/tester/analyze", analysis(brief, false), 0, 202, key); again["job_id"] != started["job_id"] {
		t.Fatal("two jobs for one command")
	}
	other := analysis(brief, false)
	sub(other, "limits")["max_turns"] = 5
	f.send(t, "POST", "/tester/analyze", other, 0, 409, key)
	for range 3 {
		f.work(t)
		f.exec(t, "UPDATE tasks SET lease_expiry=now()-interval '1 second' WHERE state='running'")
	}
	f.job(t, started, "completed")
	if f.remote.calls["AnalyzeBrief"] != 3 {
		t.Fatal("calls", f.remote.calls)
	}

	// Cancellation wins over a late answer; only its cost is recorded.
	var cancelled Object
	f.remote.reply = func(operation string, input Object, id string) (any, int, error) {
		cancelled = f.do(t, "POST", "/tester/jobs/"+id+"/cancel", nil, 0, 202)
		return normal(operation, input, id)
	}
	started = f.do(t, "POST", "/tester/analyze", analysis(brief, false), 0, 202)
	late := f.job(t, started, "cancelled")
	if str(cancelled, "state") != "cancelled" || late["output"] != nil || integer(late, "spent_minor", 0) != 100 {
		t.Fatalf("late result: %v", late)
	}
	if e := f.a.CancelRemoteTasks(context.Background()); e != nil || len(f.remote.cancelled) != 1 {
		t.Fatal("provider was not told about cancellation", e)
	}

	// A malformed answer, an exceeded budget and a refusal end the job without a result.
	for want, reply := range map[string]func(string, Object, string) (any, int, error){
		"INVALID_PROVIDER_RESPONSE": func(string, Object, string) (any, int, error) { return Object{"surprise": 1}, 5, nil },
		"BUDGET_EXCEEDED":           func(o string, i Object, id string) (any, int, error) { v, _, e := normal(o, i, id); return v, 10001, e },
		"VALIDATION_ERROR":          func(string, Object, string) (any, int, error) { return nil, 0, status.Error(codes.InvalidArgument, "") },
		"DEPENDENCY_CONFIGURATION":  func(string, Object, string) (any, int, error) { return nil, 0, status.Error(codes.Unauthenticated, "") },
	} {
		f.remote.reply = reply
		v := f.job(t, f.do(t, "POST", "/tester/analyze", analysis(brief, false), 0, 202), "failed")
		if str(sub(v, "error"), "code") != want {
			t.Fatalf("%s: %v", want, v)
		}
	}
	if len(objects(f.do(t, "GET", "/tester/profiles", nil, 0, 200)["items"])) != 1 {
		t.Fatal("a failed job created a profile")
	}
}

func TestExternalModelBudgetAndSwitches(t *testing.T) {
	f := newV2(t)
	brief := f.brief(t)
	if errorCode(f.do(t, "POST", "/tester/analyze", analysis(brief, true), 0, 403)) != "EXTERNAL_MODEL_NOT_ALLOWED" {
		t.Fatal("external model without consent")
	}
	content := example(t, "BriefInput")
	content["agent_version_id"], content["external_model_consent"] = f.agent, true
	f.member(t, "editor").do(t, "POST", "/briefs", content, 0, 403)
	allowed := f.do(t, "POST", "/briefs", content, 0, 201)
	allowed = f.do(t, "POST", "/briefs/"+str(allowed, "id")+"/submit", nil, 1, 200)
	f.do(t, "POST", "/tester/analyze", analysis(allowed, true), 0, 403)
	if e := f.a.SetExternalModel(context.Background(), f.p, "on"); e != nil {
		t.Fatal(e)
	}
	started := f.do(t, "POST", "/tester/analyze", analysis(allowed, true), 0, 202)
	if e := f.a.SetExternalModel(context.Background(), f.p, "off"); e != nil {
		t.Fatal(e)
	}
	f.job(t, started, "failed")
	if f.remote.calls["AnalyzeBrief"] != 0 {
		t.Fatal("data was sent after the permission was withdrawn")
	}
	fork := f.do(t, "POST", "/briefs/"+str(allowed, "id")+"/fork", nil, 1, 201)
	if sub(fork, "content")["external_model_consent"] != nil {
		t.Fatal("fork inherited the consent")
	}

	if e := f.a.SetTesterBudget(context.Background(), f.p, 15000); e != nil {
		t.Fatal(e)
	}
	f.do(t, "POST", "/tester/analyze", analysis(brief, false), 0, 202)
	if errorCode(f.do(t, "POST", "/tester/analyze", analysis(brief, false), 0, 429)) != "BUDGET_EXCEEDED" {
		t.Fatal("budget")
	}
	f.work(t)
	f.do(t, "POST", "/tester/analyze", analysis(brief, false), 0, 202) // the finished job released its reservation
}

func TestDisabledTesterKeepsOrdinaryRuns(t *testing.T) {
	f := newV2(t)
	brief := f.brief(t)
	f.a.Remote.Tester = nil
	f.do(t, "POST", "/tester/analyze", analysis(brief, false), 0, 503)
	f.a.Config.Features = Features{}
	if errorCode(f.do(t, "POST", "/tester/analyze", analysis(brief, false), 0, 503)) != "FEATURE_DISABLED" {
		t.Fatal("feature switch")
	}
	f.start(t)
	f.do(t, "GET", "/briefs/"+str(brief, "id"), nil, 0, 200)
}

func TestPublicationResumesWithSameResources(t *testing.T) {
	f := newV2(t)
	plan := f.validated(t, f.plan(t, f.profile(t), "test"))
	path := "/tester/plans/" + str(plan, "id")
	f.do(t, "POST", path+"/approve", f.consent(), 1, 200)
	key, valid := ID(), f.a.Validators
	broken := valid.(catalogValidators)
	broken.err = fail(503, "DEPENDENCY_UNAVAILABLE", "down")
	f.a.Validators = broken
	f.send(t, "POST", path+"/publish", nil, 1, 503, key)
	count := func() (n int) {
		_ = f.a.DB.Pool.QueryRow(context.Background(), "SELECT count(*) FROM resources WHERE kind='scenario' AND project_id=$1", f.p).Scan(&n)
		return
	}
	before := count()
	if v := f.do(t, "GET", path, nil, 0, 200); str(v, "state") != "approved" || v["case_bindings"] != nil {
		t.Fatalf("partial publication is visible: %v", v)
	}
	changed := valid.(catalogValidators)
	changed.tools = []any{"create_order", "list_orders", "get_order"}
	f.a.Validators = changed
	if errorCode(f.send(t, "POST", path+"/publish", nil, 1, 409, key)) != "PLAN_STALE" {
		t.Fatal("changed catalog accepted")
	}
	f.a.Validators = valid
	first := f.send(t, "POST", path+"/publish", nil, 1, 200, key)
	second := f.do(t, "POST", path+"/publish", nil, 1, 200)
	if count() != before || str(objects(first["case_bindings"])[0], "scenario_version_id") != str(objects(second["case_bindings"])[0], "scenario_version_id") {
		t.Fatal("publication created extra resources")
	}
	var d []byte
	var dataset string
	if e := f.a.DB.Pool.QueryRow(context.Background(), "SELECT v.definition,r.dataset_item_id::text FROM versions v JOIN resources r ON r.id=v.parent_id WHERE v.id=$1", objects(first["case_bindings"])[0]["scenario_version_id"]).Scan(&d, &dataset); e != nil || str(obj(d), "dataset_item_id") != dataset {
		t.Fatal("dataset item", e)
	}

	// Parallel series cannot spend one consent twice.
	f.exec(t, "UPDATE plan_approvals SET approved_cost_minor=150 WHERE plan_id=$1", str(plan, "id"))
	results, group := make([]*httptest.ResponseRecorder, 4), sync.WaitGroup{}
	for i := range results {
		group.Go(func() {
			results[i] = f.request("POST", f.base+path+"/runs", f.execution(1), map[string]string{"Idempotency-Key": ID(), "If-Match": strconv.Quote("1")})
		})
	}
	group.Wait()
	accepted := 0
	for _, w := range results {
		if w.Code == 202 {
			accepted++
		} else if w.Code != 429 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if accepted != 1 {
		t.Fatal("parallel runs", accepted)
	}
}

func TestProbesReadOnlyAndObservations(t *testing.T) {
	f := newV2(t)
	profile := f.profile(t)
	v := f.job(t, f.do(t, "POST", "/tester/plans", planRequest(profile, "probe"), 0, 202), "failed")
	if str(sub(v, "error"), "code") != "INVALID_PROVIDER_RESPONSE" {
		t.Fatalf("probe with a writing tool: %v", v)
	}
	normal := f.remote.reply
	f.remote.reply = func(operation string, input Object, id string) (any, int, error) {
		o, spent, e := normal(operation, input, id)
		if operation == "ProposeProbes" {
			objects(o.(Object)["cases"])[0]["tools"] = []any{"list_orders"}
		}
		return o, spent, e
	}
	plan := f.validated(t, f.plan(t, profile, "probe"))
	path := "/tester/plans/" + str(plan, "id")
	o := f.consent()
	f.do(t, "POST", path+"/approve", o, 1, 422)
	o["allowed_tools"] = []any{"list_orders"}
	f.do(t, "POST", path+"/approve", o, 1, 200)
	f.do(t, "POST", path+"/publish", nil, 1, 200)
	run := str(f.do(t, "POST", path+"/runs", f.execution(1), 1, 202), "run_id")
	f.finishSession(t, run, "pass", Object{})
	job := f.do(t, "POST", "/tester/refine", Object{"profile": ref(profile), "answers": []any{}, "probe_run_ids": []any{run}, "limits": budget(), "allow_external_model": false}, 0, 202)
	f.job(t, job, "completed")
	seen := objects(obj(f.remote.inputs[str(job, "job_id")])["observations"])
	if len(seen) != 1 || str(seen[0], "run_id") != run || len(stringsOf(seen[0]["artifact_ids"])) == 0 {
		t.Fatalf("observations: %v", seen)
	}
}
