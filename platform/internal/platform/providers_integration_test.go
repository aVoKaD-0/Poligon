package platform

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	pb "github.com/poligon/platform/gen/controlv1"
	envpb "github.com/poligon/platform/gen/environmentv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
)

func providerAddress(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Skip(name + " not set; requires published provider process")
	}
	return value
}
func integrationVersion(t *testing.T, kind string) Object {
	t.Helper()
	catalog, e := IntegrationCatalog()
	if e != nil {
		t.Fatal(e)
	}
	for _, raw := range catalog["versions"].([]any) {
		v := raw.(map[string]any)
		if str(v, "kind") == kind {
			return v
		}
	}
	t.Fatal("missing catalog kind", kind)
	return nil
}
func realProviderFixture(t *testing.T) (*fixture, *RemoteValidators) {
	t.Helper()
	envAddr, intelAddr := providerAddress(t, "TEST_ENVIRONMENT_GRPC_ADDR"), providerAddress(t, "TEST_INTELLIGENCE_GRPC_ADDR")
	token := providerAddress(t, "TEST_PLATFORM_SERVICE_TOKEN")
	a := &App{DB: integrationDB(t), Config: Config{Env: "local", Origin: "http://platform.test", MasterKey: make([]byte, 32), AllowedHosts: []string{"localhost"}, AllowPrivate: true, GlobalConcurrency: 50, GlobalEvaluations: 20}}
	if e := a.SeedCatalog(context.Background()); e != nil {
		t.Fatal(e)
	}
	f := &fixture{a: a, http: a.Handler()}
	if e := f.a.SeedIntegrationCatalog(context.Background()); e != nil {
		t.Fatal(e)
	}
	env, e := ValidatorConnection(f.a.Config, envAddr)
	if e != nil {
		t.Fatal(e)
	}
	intel, e := ValidatorConnection(f.a.Config, intelAddr)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { env.Close(); intel.Close() })
	v := &RemoteValidators{Environment: env, Intelligence: intel, Token: token, Catalog: f.a.DB.Pool}
	f.a.Validators = v
	// Use the real HTTP server from the first authenticated request; no fake validators.
	server := httptest.NewServer(f.http)
	t.Cleanup(server.Close)
	target, _ := url.Parse(server.URL)
	f.http = httputil.NewSingleHostReverseProxy(target)
	login := f.request("GET", "/api/v1/auth/login", nil, nil)
	if login.Code != 302 {
		t.Fatal(login.Body.String())
	}
	f.cookies = login.Result().Cookies()
	profile := requireStatus(t, f.request("GET", "/api/v1/me", nil, nil), 200)
	f.csrf = str(profile, "csrf_token")
	f.p = str(requireStatus(t, f.request("POST", "/api/v1/projects", Object{"name": "Published providers"}, nil), 201), "id")
	base := "/api/v1/projects/" + f.p + "/agents"
	agent := requireStatus(t, f.request("POST", base, Object{"title": "Registry harness"}, nil), 201)
	base += "/" + str(agent, "id") + "/versions"
	version := requireStatus(t, f.request("POST", base, Object{"definition": Object{"schema_version": 1, "adapter": "http-json-v1", "endpoint": "http://localhost:9001"}}, nil), 201)
	published := requireStatus(t, f.request("POST", base+"/"+str(version, "id")+"/publish", nil, map[string]string{"If-Match": `"1"`}), 200)
	f.agent = str(published, "id")
	return f, v
}
func providerScenario(t *testing.T) Object {
	t.Helper()
	b, e := os.ReadFile("../../contracts/fixtures/scenario-integration.v1.json")
	if e != nil {
		t.Fatal(e)
	}
	return obj(b)
}
func scenarioDraft(t *testing.T, f *fixture, definition Object) string {
	t.Helper()
	base := "/api/v1/projects/" + f.p
	resource := requireStatus(t, f.request("POST", base+"/scenarios", Object{"title": "Integration"}, nil), 201)
	definition["dataset_item_id"] = resource["dataset_item_id"]
	base += "/scenarios/" + str(resource, "id") + "/versions"
	version := requireStatus(t, f.request("POST", base, Object{"definition": definition}, nil), 201)
	return base + "/" + str(version, "id")
}
func publishProviderScenario(t *testing.T, f *fixture) string {
	t.Helper()
	path := scenarioDraft(t, f, providerScenario(t))
	v := requireStatus(t, f.request("POST", path+"/publish", nil, map[string]string{"If-Match": `"1"`}), 200)
	return str(v, "id")
}
func providerRun(t *testing.T, f *fixture, scenario string) Object {
	t.Helper()
	request := f.runRequest()
	request["scenario_version_ids"] = []any{scenario}
	request["evaluator_version_id"] = integrationVersion(t, "evaluator")["id"]
	return requireStatus(t, f.request("POST", "/api/v1/projects/"+f.p+"/runs", request, map[string]string{"Idempotency-Key": ID()}), 202)
}
func TestPublishedProviderValidatorsAndCatalog(t *testing.T) {
	f, v := realProviderFixture(t)
	t.Run("environment definition drift", func(t *testing.T) {
		wrong := obj(encode(integrationVersion(t, "environment")))
		sub(wrong, "definition")["capability_version"] = "different.v1"
		_, h, _ := canonical(wrong["definition"])
		wrong["definition_sha256"] = h
		assertAPIError(t, v.checkCapability(context.Background(), "environment", providerScenario(t), wrong), 503, "PROVIDER_VERSION_MISMATCH")
	})
	scenario := publishProviderScenario(t, f)
	run := providerRun(t, f, scenario)
	var count int
	if e := f.a.DB.Pool.QueryRow(context.Background(), "SELECT count(*) FROM sessions WHERE run_id=$1", run["run_id"]).Scan(&count); e != nil || count != 1 {
		t.Fatal("session assignment missing", e)
	}
	for _, tc := range []struct {
		name   string
		mutate func(Object)
	}{{"unknown template", func(d Object) { d["template_id"] = "unknown" }}, {"unknown template version", func(d Object) { d["template_version"] = "v999" }}, {"unsupported modality", func(d Object) { d["modality"] = "voice"; d["voice_actions"] = []any{} }}, {"old simulator definition", func(d Object) { d["simulator_version_id"] = "a0000000-0000-4000-8000-000000000002" }}, {"initial orders rejected", func(d Object) { sub(d, "initial_fixture")["orders"] = []any{} }}} {
		t.Run(tc.name, func(t *testing.T) {
			path := scenarioDraft(t, f, func() Object { d := providerScenario(t); tc.mutate(d); return d }())
			requireStatus(t, f.request("POST", path+"/publish", nil, map[string]string{"If-Match": `"1"`}), 422)
			after := requireStatus(t, f.request("GET", path, nil, nil), 200)
			if str(after, "status") != "draft" || str(after, "revision") != "1" {
				t.Fatal("validation failure changed draft")
			}
		})
	}
	bad := *v
	bad.Token = "not-a-provider-token"
	f.a.Validators = &bad
	path := scenarioDraft(t, f, providerScenario(t))
	result := requireStatus(t, f.request("POST", path+"/publish", nil, map[string]string{"If-Match": `"1"`}), 503)
	if str(sub(result, "error"), "code") != "DEPENDENCY_AUTH_FAILED" {
		t.Fatal("wrong authentication error mapping", result)
	}
	closed, e := ValidatorConnection(f.a.Config, "127.0.0.1:1")
	if e != nil {
		t.Fatal(e)
	}
	closed.Close()
	bad = *v
	bad.Intelligence = closed
	f.a.Validators = &bad
	path = scenarioDraft(t, f, providerScenario(t))
	requireStatus(t, f.request("POST", path+"/publish", nil, map[string]string{"If-Match": `"1"`}), 503)
	after := requireStatus(t, f.request("GET", path, nil, nil), 200)
	if str(after, "status") != "draft" {
		t.Fatal("unavailable provider published draft")
	}
	request := f.runRequest()
	request["scenario_version_ids"] = []any{scenario}
	request["evaluator_version_id"] = integrationVersion(t, "evaluator")["id"]
	requireStatus(t, f.request("POST", "/api/v1/projects/"+f.p+"/runs", request, map[string]string{"Idempotency-Key": ID()}), 503)
	if e = f.a.DB.Pool.QueryRow(context.Background(), "SELECT count(*) FROM runs").Scan(&count); e != nil || count != 1 {
		t.Fatal("failed validation created run or assignments", e)
	}
}
func realStore(t *testing.T) *ArtifactStore {
	t.Helper()
	cfg := Config{S3Endpoint: providerAddress(t, "TEST_S3_ENDPOINT"), S3PublicEndpoint: os.Getenv("TEST_S3_ENDPOINT"), S3AccessKey: providerAddress(t, "TEST_S3_ACCESS_KEY"), S3SecretKey: providerAddress(t, "TEST_S3_SECRET_KEY"), S3Bucket: "platform-stage3-" + ID()}
	s, e := NewArtifactStore(cfg)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if e = s.Client.MakeBucket(ctx, s.Bucket, minio.MakeBucketOptions{}); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		for o := range s.Client.ListObjects(ctx, s.Bucket, minio.ListObjectsOptions{Recursive: true}) {
			if o.Err == nil {
				_ = s.Client.RemoveObject(ctx, s.Bucket, o.Key, minio.RemoveObjectOptions{})
			}
		}
		_ = s.Client.RemoveBucket(ctx, s.Bucket)
	})
	return s
}
func sendArtifact(t *testing.T, ctx context.Context, client pb.ControlServiceClient, lease *pb.LeaseRequest, producer, kind, mime string, data []byte) *pb.ArtifactRef {
	t.Helper()
	request := &pb.ArtifactRequest{Context: lease.Context, WorkerId: lease.WorkerId, LeaseId: lease.LeaseId, EvaluationId: lease.EvaluationId, Producer: producer, Kind: kind, Mime: mime, SizeBytes: int64(len(data)), Sha256: hash(data)}
	grant, e := client.PrepareArtifactUpload(ctx, request)
	if e != nil {
		t.Fatal(e)
	}
	put, e := http.NewRequestWithContext(ctx, "PUT", grant.SignedUrl, bytes.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	for k, v := range grant.RequiredHeaders {
		put.Header.Set(k, v)
	}
	response, e := http.DefaultClient.Do(put)
	if e != nil {
		t.Fatal(e)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("signed PUT %d: %s", response.StatusCode, body)
	}
	request.UploadId, request.ObjectKey = grant.UploadId, grant.ObjectKey
	registered, e := client.RegisterArtifact(ctx, request)
	if e != nil {
		t.Fatal(e)
	}
	again, e := client.RegisterArtifact(ctx, request)
	if e != nil || registered.ArtifactRef.ArtifactId != again.ArtifactRef.ArtifactId {
		t.Fatal("registration replay changed ref", e)
	}
	return registered.ArtifactRef
}
func resolvedBytes(t *testing.T, ctx context.Context, client pb.ControlServiceClient, lease *pb.LeaseRequest, ref *pb.ArtifactRef) []byte {
	t.Helper()
	grant, e := client.ResolveArtifact(ctx, &pb.ArtifactRequest{Context: lease.Context, WorkerId: lease.WorkerId, LeaseId: lease.LeaseId, EvaluationId: lease.EvaluationId, ArtifactRef: ref})
	if e != nil {
		t.Fatal(e)
	}
	r, e := http.Get(grant.SignedUrl)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Body.Close()
	data, e := io.ReadAll(r.Body)
	if e != nil || r.StatusCode != 200 || int64(len(data)) != ref.SizeBytes || hash(data) != ref.Sha256 {
		t.Fatal("download context/bytes/checksum mismatch", e)
	}
	return data
}
func environmentHTTP(t *testing.T, path, method string, body Object, token string, scope *pb.ExecutionContext, crm string, want int) Object {
	t.Helper()
	base := providerAddress(t, "TEST_ENVIRONMENT_HTTP_ADDR")
	request, e := http.NewRequest(method, base+path, bytes.NewReader(encode(body)))
	if e != nil {
		t.Fatal(e)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	if crm != "" {
		request.Header.Set("X-Session-ID", crm)
		request.Header.Set("X-Execution-Context", string(encode(contextMap(scope))))
	}
	client := &http.Client{Timeout: 10 * time.Second}
	response, e := client.Do(request)
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	b, _ := io.ReadAll(response.Body)
	if response.StatusCode != want {
		t.Fatalf("Environment %s %s: %d wanted %d: %s", method, path, response.StatusCode, want, b)
	}
	return obj(b)
}

// This is a real provider/registry check. The harness acts as Runner and evaluator
// to exercise producer permissions; it does not execute a Runner or ML worker.
func TestPublishedEnvironmentFinalizationAndRegistry(t *testing.T) {
	f, _ := realProviderFixture(t)
	f.a.Store = realStore(t)
	run := providerRun(t, f, publishProviderScenario(t, f))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	f.a.Config.ServiceTokens = map[string]string{"runner": providerAddress(t, "TEST_RUNNER_SERVICE_TOKEN"), "environment": providerAddress(t, "TEST_ENVIRONMENT_SERVICE_TOKEN"), "intelligence": providerAddress(t, "TEST_INTELLIGENCE_SERVICE_TOKEN")}
	server, e := f.a.GRPCServer()
	if e != nil {
		t.Fatal(e)
	}
	listener, e := net.Listen("tcp", providerAddress(t, "TEST_PLATFORM_CONTROL_ADDR"))
	if e != nil {
		t.Fatal(e)
	}
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, e := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	control := pb.NewControlServiceClient(conn)
	var sid, dispatch string
	if e = f.a.DB.Pool.QueryRow(ctx, "SELECT s.id::text,a.dispatch_id::text FROM sessions s JOIN execution_attempts a ON a.session_id=s.id WHERE s.run_id=$1", run["run_id"]).Scan(&sid, &dispatch); e != nil {
		t.Fatal(e)
	}
	scope := &pb.ExecutionContext{ProjectId: f.p, RunId: str(run, "run_id"), SessionId: sid, AttemptNo: 1}
	lease := &pb.LeaseRequest{Context: scope, WorkerId: ID(), DispatchId: dispatch}
	runnerCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+f.a.Config.ServiceTokens["runner"])
	claimed, e := control.ClaimExecution(runnerCtx, lease)
	if e != nil || !claimed.Accepted {
		t.Fatal(claimed, e)
	}
	lease.LeaseId = claimed.LeaseId
	scenario := providerScenario(t)
	crm := "platform-stage3-" + ID()
	open := Object{"context": contextMap(scope), "session_id": crm, "clients": sub(scenario, "initial_fixture")["clients"], "slots": sub(scenario, "initial_fixture")["slots"], "fault_rules": scenario["fault_rules"]}
	runnerToken := providerAddress(t, "TEST_RUNNER_SERVICE_TOKEN")
	environmentHTTP(t, "/api/v1/attempts", "POST", open, runnerToken, nil, "", 201)
	environmentHTTP(t, "/api/v1/orders", "POST", Object{"client_id": "client-001", "address": "Тестоград, Учебная 1", "date": "2026-11-20", "time_window": "18:00-19:00"}, runnerToken, scope, crm, 504)
	replayed := environmentHTTP(t, "/api/v1/attempts", "POST", open, runnerToken, nil, "", 200)
	_ = replayed
	envConn, e := grpc.NewClient(providerAddress(t, "TEST_ENVIRONMENT_GRPC_ADDR"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if e != nil {
		t.Fatal(e)
	}
	defer envConn.Close()
	environment := envpb.NewEnvironmentServiceClient(envConn)
	finished, e := environment.FinalizeAttempt(runnerCtx, &envpb.FinalizeAttemptRequest{Context: scope, EnvironmentSessionId: crm})
	if e != nil || !finished.SnapshotFinalized || !finished.AuditComplete {
		t.Fatal(finished, e)
	}
	again, e := environment.FinalizeAttempt(runnerCtx, &envpb.FinalizeAttemptRequest{Context: scope, EnvironmentSessionId: crm})
	if e != nil || again.SnapshotRef.ArtifactId != finished.SnapshotRef.ArtifactId || again.AuditRef.ArtifactId != finished.AuditRef.ArtifactId {
		t.Fatal("finalization replay changed refs", e)
	}
	snapshot := resolvedBytes(t, runnerCtx, control, lease, finished.SnapshotRef)
	audit := resolvedBytes(t, runnerCtx, control, lease, finished.AuditRef)
	if finished.SnapshotRef.Mime != "application/json" || finished.AuditRef.Mime != "application/x-ndjson" || integer(obj(snapshot), "total_orders_count", 0) != 1 {
		t.Fatal("snapshot/audit contract mismatch")
	}
	lines := bytes.Split(bytes.TrimSpace(audit), []byte("\n"))
	marker := obj(lines[len(lines)-1])
	finalization := sub(marker, "after_state")
	if str(marker, "action") != "FINALIZE_ATTEMPT" || str(finalization, "snapshot_sha256") != hash(snapshot) || str(sub(finalization, "context"), "session_id") != sid {
		t.Fatal("untrusted or mismatched finalization marker")
	}
	manifest := contextMap(scope)
	manifest["schema_version"] = 1
	manifest["seed"] = 42
	manifest["versions"] = obj(claimed.RuntimePlanJson)["versions"]
	manifest["execution_status"] = "executed"
	manifest["termination_reason"] = "client_finished"
	manifest["environment_snapshot_ref"] = refObject(finished.SnapshotRef)
	manifest["environment_audit_ref"] = refObject(finished.AuditRef)
	manifest["audio_refs"] = []any{}
	manifest["usage"] = Object{"input_tokens": 0, "output_tokens": 0, "audio_ms": 0}
	manifest["timestamps"] = Object{"started_at": utc().Format(time.RFC3339Nano), "finished_at": utc().Format(time.RFC3339Nano)}
	for i, kind := range []string{"conversation", "tool_calls"} {
		record := contextMap(scope)
		record["schema_version"] = 1
		record["session_seq"] = i + 1
		record["producer_event_id"] = ID()
		record["event_kind"] = "simulation.status"
		record["payload"] = Object{"validity": "valid", "reason": "registry test harness"}
		manifest[kind+"_ref"] = refObject(sendArtifact(t, runnerCtx, control, lease, "runner", kind, "application/x-ndjson", append(encode(record), '\n')))
	}
	manifestRef := sendArtifact(t, runnerCtx, control, lease, "runner", "execution_manifest", "application/json", encode(manifest))
	event := Envelope{SchemaVersion: 1, MessageID: ID(), ProducerEventID: ID(), Type: "session.executed.v1", Producer: "runner", OccurredAt: utc(), ProjectID: f.p, RunID: scope.RunId, SessionID: sid, AttemptNo: 1, Payload: Object{"session_seq": 3, "manifest_ref": refObject(manifestRef), "manifest_sha256": manifestRef.Sha256}}
	if e = f.a.ApplyEvent(ctx, "poligon.evt.session.executed.v1", encode(event)); e != nil {
		t.Fatal(e)
	}
	var evaluation string
	if e = f.a.DB.Pool.QueryRow(ctx, "SELECT current_evaluation_id::text FROM sessions WHERE id=$1", sid).Scan(&evaluation); e != nil {
		t.Fatal(e)
	}
	intelCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+f.a.Config.ServiceTokens["intelligence"])
	evalLease := &pb.LeaseRequest{Context: scope, WorkerId: ID(), EvaluationId: evaluation}
	claimedEval, e := control.ClaimEvaluation(intelCtx, evalLease)
	if e != nil || !claimedEval.Accepted {
		t.Fatal(claimedEval, e)
	}
	evalLease.LeaseId = claimedEval.LeaseId
	diagnostic := sendArtifact(t, intelCtx, control, evalLease, "intelligence", "diagnostics", "application/json", []byte(`[]`))
	resolvedBytes(t, intelCtx, control, evalLease, diagnostic)
	assessment := contextMap(scope)
	assessment["schema_version"] = 1
	assessment["evaluation_id"] = evaluation
	assessment["evaluator_version_id"] = integrationVersion(t, "evaluator")["id"]
	assessment["manifest_sha256"] = manifestRef.Sha256
	assessment["verdict"] = "inconclusive"
	assessment["simulation_validity"] = "unknown"
	assessment["assertions"] = []any{}
	assessment["scores"] = []any{}
	assessment["completeness"] = Object{}
	assessment["usage"] = Object{"provider_cost_status": "unknown"}
	if e = validateArtifactSchema("assessment", assessment); e != nil {
		t.Fatal(e)
	}
	assessmentRef := sendArtifact(t, intelCtx, control, evalLease, "intelligence", "assessment", "application/json", encode(assessment))
	resolvedBytes(t, intelCtx, control, evalLease, assessmentRef)
	// Resolver rejects a changed ref, another evaluation and an unauthenticated caller.
	badRef := proto.Clone(assessmentRef).(*pb.ArtifactRef)
	badRef.Mime = "text/plain"
	for _, request := range []*pb.ArtifactRequest{
		{Context: scope, WorkerId: evalLease.WorkerId, LeaseId: evalLease.LeaseId, EvaluationId: evaluation, ArtifactRef: badRef},
		{Context: scope, WorkerId: evalLease.WorkerId, LeaseId: evalLease.LeaseId, EvaluationId: ID(), ArtifactRef: assessmentRef},
	} {
		if _, e = control.ResolveArtifact(intelCtx, request); e == nil {
			t.Fatal("resolver accepted mismatched MIME/evaluation")
		}
	}
	if _, e = control.ResolveArtifact(ctx, &pb.ArtifactRequest{Context: scope, WorkerId: evalLease.WorkerId, LeaseId: evalLease.LeaseId, EvaluationId: evaluation, ArtifactRef: assessmentRef}); e == nil {
		t.Fatal("anonymous artifact read accepted")
	}
	if len(claimedEval.RuntimeCredentials) != 0 || bytes.Contains(claimedEval.RuntimePlanJson, []byte(os.Getenv("TEST_S3_SECRET_KEY"))) {
		t.Fatal("storage credentials leaked to evaluator")
	}
	// Simulate corruption in storage using the harness' bucket-admin client. A valid
	// grant does not bypass the registry's independent streaming checksum check.
	damaged := &pb.ArtifactRequest{Context: scope, WorkerId: evalLease.WorkerId, LeaseId: evalLease.LeaseId, EvaluationId: evaluation, Producer: "intelligence", Kind: "diagnostics", Mime: "application/json", SizeBytes: 2, Sha256: hash([]byte(`{}`))}
	pending, e := control.PrepareArtifactUpload(intelCtx, damaged)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.a.Store.Client.PutObject(ctx, f.a.Store.Bucket, "uploads/"+pending.UploadId, strings.NewReader(`[]`), 2, minio.PutObjectOptions{ContentType: "application/json"}); e != nil {
		t.Fatal(e)
	}
	damaged.UploadId, damaged.ObjectKey = pending.UploadId, pending.ObjectKey
	if _, e = control.RegisterArtifact(intelCtx, damaged); e == nil {
		t.Fatal("corrupted bytes were registered")
	}
	var registered int
	if e = f.a.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM artifact_index WHERE upload_id=$1", pending.UploadId).Scan(&registered); e != nil || registered != 0 {
		t.Fatal("corrupt upload entered registry", e)
	}
	invalid := &pb.ArtifactRequest{Context: scope, WorkerId: evalLease.WorkerId, LeaseId: evalLease.LeaseId, EvaluationId: evaluation, Producer: "intelligence", Kind: "environment_snapshot", Mime: "application/json", Sha256: hash([]byte(`{}`)), SizeBytes: 2}
	if _, e = control.PrepareArtifactUpload(intelCtx, invalid); e == nil {
		t.Fatal("Intelligence wrote Environment kind")
	}
	wrong := proto.Clone(scope).(*pb.ExecutionContext)
	wrong.AttemptNo = 2
	if _, e = control.ResolveArtifact(intelCtx, &pb.ArtifactRequest{Context: wrong, WorkerId: evalLease.WorkerId, LeaseId: evalLease.LeaseId, EvaluationId: evaluation, ArtifactRef: assessmentRef}); e == nil {
		t.Fatal("cross-attempt resolver accepted")
	}
}
