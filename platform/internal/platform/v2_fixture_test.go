package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/poligon/platform/contracts"
	deliverypb "github.com/poligon/platform/gen/deliveryv2"
	testerpb "github.com/poligon/platform/gen/testerv2"
	"google.golang.org/grpc"
)

const evaluatorID = "a0000000-0000-4000-8000-000000000003"

// catalogValidators is a catalog that accepts every scenario and offers all capabilities.
type catalogValidators struct {
	fakeValidators
	tools []any
}

func (c catalogValidators) Capabilities(context.Context, string, string) (Object, error) {
	return Object{"environment_version_id": "a0000000-0000-4000-8000-000000000001", "simulator_version_id": "a0000000-0000-4000-8000-000000000002", "evaluator_version_id": evaluatorID,
		"tools": c.tools, "faults": []any{"timeout_after_save"}, "rules": []any{"booking.count.v1"}, "initial_orders": true, "evidence": []any{"environment_snapshot", "environment_audit"}}, nil
}

// fakeRemote plays TesterService, ConnectionService and DeliveryService. Its answers come
// from reply, so every test decides what the provider does.
type fakeRemote struct {
	mu        sync.Mutex
	calls     map[string]int
	inputs    map[string][]byte
	cancelled []string
	secrets   map[string]string
	reply     func(operation string, input Object, id string) (any, int, error)
}

func (f *fakeRemote) record(operation, id string, input []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[operation]++
	f.inputs[id] = input
}

func (f *fakeRemote) tester(operation string, in *testerpb.Task) (*testerpb.Result, error) {
	f.record(operation, in.Key.JobId, in.InputJson)
	o, spent, e := f.reply(operation, obj(in.InputJson), in.Key.JobId)
	if e != nil {
		return nil, e
	}
	b := encode(o)
	return &testerpb.Result{Key: in.Key, InputSha256: in.InputSha256, OutputJson: b, OutputSha256: hash(b), SpentMinor: uint64(spent)}, nil
}
func (f *fakeRemote) AnalyzeBrief(_ context.Context, in *testerpb.Task, _ ...grpc.CallOption) (*testerpb.Result, error) {
	return f.tester("AnalyzeBrief", in)
}
func (f *fakeRemote) ProposeProbes(_ context.Context, in *testerpb.Task, _ ...grpc.CallOption) (*testerpb.Result, error) {
	return f.tester("ProposeProbes", in)
}
func (f *fakeRemote) RefineProfile(_ context.Context, in *testerpb.Task, _ ...grpc.CallOption) (*testerpb.Result, error) {
	return f.tester("RefineProfile", in)
}
func (f *fakeRemote) GeneratePlan(_ context.Context, in *testerpb.Task, _ ...grpc.CallOption) (*testerpb.Result, error) {
	return f.tester("GeneratePlan", in)
}
func (f *fakeRemote) ValidatePlan(_ context.Context, in *testerpb.Task, _ ...grpc.CallOption) (*testerpb.Result, error) {
	return f.tester("ValidatePlan", in)
}
func (f *fakeRemote) ExplainFindings(_ context.Context, in *testerpb.Task, _ ...grpc.CallOption) (*testerpb.Result, error) {
	return f.tester("ExplainFindings", in)
}
func (f *fakeRemote) Cancel(_ context.Context, in *testerpb.JobKey, _ ...grpc.CallOption) (*testerpb.Cancellation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = append(f.cancelled, in.JobId)
	return &testerpb.Cancellation{Key: in, Accepted: true}, nil
}
func (f *fakeRemote) delivery(operation string, in *deliverypb.Call) (*deliverypb.Reply, error) {
	f.record(operation, in.OperationId, in.InputJson)
	f.mu.Lock()
	f.secrets[operation] = string(in.EphemeralCredential)
	f.mu.Unlock()
	o, _, e := f.reply(operation, obj(in.InputJson), in.ObjectId)
	if e != nil {
		return nil, e
	}
	b := encode(o)
	return &deliverypb.Reply{ProjectId: in.ProjectId, OperationId: in.OperationId, ObjectId: in.ObjectId, OutputJson: b, OutputSha256: hash(b)}, nil
}
func (f *fakeRemote) Check(_ context.Context, in *deliverypb.Call, _ ...grpc.CallOption) (*deliverypb.Reply, error) {
	return f.delivery("Check", in)
}
func (f *fakeRemote) Build(_ context.Context, in *deliverypb.Call, _ ...grpc.CallOption) (*deliverypb.Reply, error) {
	return f.delivery("Build", in)
}
func (f *fakeRemote) Provision(_ context.Context, in *deliverypb.Call, _ ...grpc.CallOption) (*deliverypb.Reply, error) {
	return f.delivery("Provision", in)
}
func (f *fakeRemote) Revoke(_ context.Context, in *deliverypb.Call, _ ...grpc.CallOption) (*deliverypb.Reply, error) {
	return f.delivery("Revoke", in)
}

func example(t *testing.T, name string) Object {
	t.Helper()
	b, e := os.ReadFile("../../contracts/fixtures/v22/" + name + ".json")
	if e != nil {
		t.Fatal(e)
	}
	return obj(b)
}

// v2Fixture enables every 2.2 function on top of the ordinary fixture.
type v2Fixture struct {
	*fixture
	remote *fakeRemote
	base   string
}

func newV2(t *testing.T) *v2Fixture {
	t.Helper()
	f := newFixture(t)
	remote := &fakeRemote{calls: map[string]int{}, inputs: map[string][]byte{}, secrets: map[string]string{}}
	remote.reply = func(operation string, input Object, id string) (any, int, error) {
		switch operation {
		case "GeneratePlan", "ProposeProbes":
			return samplePlan(t, input), 100, nil
		case "ValidatePlan":
			ready := []any{}
			for _, c := range readyCases(sub(input, "plan")) {
				ready = append(ready, c["key"])
			}
			return Object{"plan": Object{"id": ID(), "revision": 1}, "valid": true, "ready": ready, "uncovered": []any{}, "issues": []any{}}, 0, nil
		case "Revoke":
			return Object{"ok": true}, 0, nil
		}
		return example(t, operation+"Output"), 100, nil
	}
	f.a.Config.Features = Features{true, true, true, true, true}
	f.a.Config.TesterMonthlyBudgetMinor = 100000
	f.a.Config.TesterEnvironmentID = "a0000000-0000-4000-8000-000000000001"
	f.a.Validators = catalogValidators{tools: []any{"create_order", "list_orders"}}
	f.a.Remote = &RemoteServices{Tester: remote, Connection: remote, Delivery: remote}
	f.a.Store = fakeS3(t)
	return &v2Fixture{f, remote, "/api/v1/projects/" + f.p}
}

// samplePlan adapts the contract example to the catalog of the test.
func samplePlan(t *testing.T, input Object) Object {
	plan := example(t, "GeneratePlanOutput")
	limits := sub(input, "limits")
	plan["limits"] = limits
	for _, c := range objects(plan["cases"]) {
		d := sub(c, "definition")
		d["environment_version_id"], d["simulator_version_id"] = "a0000000-0000-4000-8000-000000000001", "a0000000-0000-4000-8000-000000000002"
	}
	return plan
}

var operations = func() []struct {
	method, path string
	match        *regexp.Regexp
} {
	b, _ := contracts.Files.ReadFile("openapi/platform.v2.json")
	var out []struct {
		method, path string
		match        *regexp.Regexp
	}
	for path, item := range sub(obj(b), "paths") {
		for method := range item.(map[string]any) {
			out = append(out, struct {
				method, path string
				match        *regexp.Regexp
			}{strings.ToUpper(method), path, regexp.MustCompile("^" + regexp.MustCompile(`\\\{[a-z_]+\\\}`).ReplaceAllString(regexp.QuoteMeta(path), "[^/]+") + "$")})
		}
	}
	return out
}()

var coveredOperations sync.Map

// checkResponse validates an answer against the 2.2 contract, errors included.
func checkResponse(t *testing.T, method, path string, w *httptest.ResponseRecorder) {
	t.Helper()
	path, _, _ = strings.Cut(path, "?")
	var value any
	if json.Unmarshal(w.Body.Bytes(), &value) != nil {
		t.Fatalf("%s %s: not JSON: %s", method, path, w.Body)
	}
	if w.Code >= 400 {
		if e := validateComponent("ApiFailure", value); e != nil {
			t.Fatalf("%s %s: error answer: %v %s", method, path, e.(*APIError).Details, w.Body)
		}
		return
	}
	best := ""
	for _, op := range operations {
		if op.method == method && op.match.MatchString(path) && (best == "" || strings.Count(op.path, "{") < strings.Count(best, "{")) {
			best = op.path
		}
	}
	if best == "" {
		t.Fatalf("%s %s is not in the contract", method, path)
	}
	pointer := strings.Replace(requestPointer(method, best), "/requestBody/content", "/responses/"+strconv.Itoa(w.Code)+"/content", 1)
	if e := validateContract(pointer, value); e != nil {
		t.Fatalf("%s %s: %v %s", method, best, e, w.Body)
	}
	coveredOperations.Store(method+" "+best, true)
}

// do sends a command with a fresh Idempotency-Key. match > 0 adds If-Match.
func (f *v2Fixture) do(t *testing.T, method, path string, o any, match, want int) Object {
	t.Helper()
	return f.send(t, method, path, o, match, want, ID())
}
func (f *v2Fixture) send(t *testing.T, method, path string, o any, match, want int, key string) Object {
	t.Helper()
	if strings.HasPrefix(path, "/tester") || !strings.HasPrefix(path, "/api") {
		path = f.base + path
	}
	headers := map[string]string{}
	if method != "GET" {
		headers["Idempotency-Key"] = key
	}
	if match > 0 {
		headers["If-Match"] = strconv.Quote(strconv.Itoa(match))
	}
	w := f.request(method, path, o, headers)
	if w.Code != want {
		t.Fatalf("%s %s: HTTP %d, want %d: %s", method, path, w.Code, want, w.Body)
	}
	checkResponse(t, method, path, w)
	return obj(w.Body.Bytes())
}
func errorCode(o Object) string { return str(sub(o, "error"), "code") }

// work runs stored tasks until the queue is empty.
func (f *v2Fixture) work(t *testing.T) {
	t.Helper()
	for {
		busy, e := f.a.RunTask(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		if !busy {
			return
		}
	}
}
func (f *v2Fixture) job(t *testing.T, started Object, want string) Object {
	t.Helper()
	f.work(t)
	v := f.do(t, "GET", "/tester/jobs/"+str(started, "job_id"), nil, 0, 200)
	if str(v, "state") != want {
		t.Fatalf("job state %v, want %s: %v", v["state"], want, v)
	}
	return v
}

// member signs in another user with the given role in the project ("" for a stranger).
func (f *v2Fixture) member(t *testing.T, role string) *v2Fixture {
	t.Helper()
	ctx, id, session, csrf := context.Background(), ID(), token(), token()
	for _, step := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO users(id,issuer,subject,name) VALUES($1,'local',$2,'User')", []any{id, id}},
		{"INSERT INTO web_sessions(token_hash,user_id,csrf_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')", []any{hash([]byte(session)), id, hash([]byte(csrf))}},
	} {
		if _, e := f.a.DB.Pool.Exec(ctx, step.sql, step.args...); e != nil {
			t.Fatal(e)
		}
	}
	if role != "" {
		if _, e := f.a.DB.Pool.Exec(ctx, "INSERT INTO project_members(project_id,user_id,role) VALUES($1,$2,$3)", f.p, id, role); e != nil {
			t.Fatal(e)
		}
	}
	other := *f.fixture
	other.csrf = csrf
	other.cookies = []*http.Cookie{{Name: "poligon_session", Value: session}, {Name: "poligon_csrf", Value: csrf}}
	return &v2Fixture{&other, f.remote, f.base}
}
func (f *v2Fixture) userID(t *testing.T) string {
	return str(f.do(t, "GET", "/api/v1/me", nil, 0, 200), "id")
}

func ref(o Object) Object { return Object{"id": o["id"], "revision": o["revision"]} }

func budget() Object {
	return Object{"currency": "RUB", "max_cost_minor": 10000, "max_turns": 4, "max_calls": 20, "max_sessions": 3, "deadline_seconds": 60}
}

func (f *v2Fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, e := f.a.DB.Pool.Exec(context.Background(), sql, args...); e != nil {
		t.Fatal(e)
	}
}
