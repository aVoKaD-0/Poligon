package platform

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func buildSettings(brief Object) Object {
	return Object{"brief": ref(brief), "model": "model-1", "instruction": "Отвечай кратко", "allowed_tools": []any{"create_order"}, "knowledge_ids": []any{}, "confirm_actions": []any{"create_order"}, "examples": []any{}, "limits": budget()}
}

func TestConnectionCheckKeepsSecretOutOfStorage(t *testing.T) {
	f := newV2(t)
	secret := "agent-secret-value"
	credential := requireStatus(t, f.request("POST", f.base+"/credentials", Object{"label": "agent", "value": secret}, nil), 201)
	agent := requireStatus(t, f.request("POST", f.base+"/agents", Object{"title": "Secured"}, nil), 201)
	v := requireStatus(t, f.request("POST", f.base+"/agents/"+str(agent, "id")+"/versions", Object{"definition": Object{"schema_version": 1, "adapter": "http-json-v1", "endpoint": "http://localhost:9001", "credential_ref": credential["id"]}}, nil), 201)
	path := "/agents/" + str(agent, "id") + "/versions/" + str(v, "id")
	o := Object{"sandbox_confirmed": true}
	f.do(t, "POST", path+"/check", o, 0, 409)
	requireStatus(t, f.request("POST", f.base+path+"/publish", nil, map[string]string{"If-Match": `"1"`}), 200)
	f.member(t, "editor").do(t, "POST", path+"/check", o, 0, 403)
	f.do(t, "POST", path+"/check", Object{"sandbox_confirmed": false}, 0, 422)

	f.remote.reply = func(operation string, input Object, id string) (any, int, error) {
		if e := validateComponent("ConnectionInput", input); e != nil {
			t.Error(e)
		}
		return Object{"id": id, "state": "failed", "stage": "tls", "duration_ms": 12, "error": Object{"code": "TLS", "path": "/endpoint", "message": "Сертификат истёк"}}, 0, nil
	}
	check := f.do(t, "POST", path+"/check", o, 0, 202)
	f.work(t)
	check = f.do(t, "GET", "/connection-checks/"+str(check, "id"), nil, 0, 200)
	if str(check, "state") != "failed" || str(check, "stage") != "tls" || f.remote.secrets["Check"] != secret {
		t.Fatalf("check: %v", check)
	}
	for _, input := range f.remote.inputs {
		if strings.Contains(string(input), secret) {
			t.Fatal("secret in the call body")
		}
	}
	f.remote.reply = func(string, Object, string) (any, int, error) {
		return nil, 0, status.Error(codes.PermissionDenied, "")
	}
	check = f.do(t, "POST", path+"/check", o, 0, 202)
	f.work(t)
	if check = f.do(t, "GET", "/connection-checks/"+str(check, "id"), nil, 0, 200); str(sub(check, "error"), "code") != "DEPENDENCY_CONFIGURATION" {
		t.Fatalf("refused check: %v", check)
	}
}

// hostedAgent is the runtime of the agent team behind the client gateway.
func hostedAgent(t *testing.T, delivered *atomic.Int32) string {
	t.Helper()
	conversation, version := ID(), ID()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gateway-token" || (r.Method == "POST" && r.Header.Get("Idempotency-Key") == "") {
			w.WriteHeader(401)
			return
		}
		answer := Object{"conversation_id": conversation, "agent_version": version, "status": "active", "internal": "must not leak"}
		code := 200
		if r.URL.Path == "/v1/conversations" {
			code = 201
		}
		if strings.HasSuffix(r.URL.Path, "/messages") {
			delivered.Add(1)
			answer["message_id"], answer["text"] = ID(), "Готово"
			w.Header().Set(spentHeader, "7")
		}
		if strings.HasSuffix(r.URL.Path, "/close") {
			answer["status"] = "closed"
		}
		writeJSON(w, code, answer)
	}))
	t.Cleanup(server.Close)
	return strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
}

func gatewayCall(h http.Handler, method, path, key string, o Object) *httptest.ResponseRecorder {
	var body io.Reader
	if o != nil {
		body = bytes.NewReader(encode(o))
	}
	r := httptest.NewRequest(method, "http://agents.test"+path, body)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Idempotency-Key", ID())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestBuildOrderDeploymentAndClientKey(t *testing.T) {
	f := newV2(t)
	ctx := context.Background()
	f.a.Config.GatewayToken, f.a.Config.GatewayURL = "gateway-token", "https://agents.example.test"
	var delivered atomic.Int32
	endpoint, build := hostedAgent(t, &delivered), strings.Repeat("ab", 32)
	normal := f.remote.reply
	f.remote.reply = func(operation string, input Object, id string) (any, int, error) {
		switch operation {
		case "Build":
			return Object{"build_sha256": build, "endpoint": endpoint, "adapter": "http-json-v1"}, 0, nil
		case "Provision":
			return Object{"build_sha256": build, "endpoint": endpoint}, 0, nil
		}
		return normal(operation, input, id)
	}

	brief := f.brief(t)
	settings := buildSettings(brief)
	settings["knowledge_ids"] = []any{ID()}
	f.do(t, "POST", "/agent-builds", settings, 0, 422)
	settings["knowledge_ids"] = []any{}
	started := f.do(t, "POST", "/agent-builds", settings, 0, 202)
	f.work(t)
	ready := f.do(t, "GET", "/agent-builds/"+str(started, "id"), nil, 0, 200)
	if str(ready, "state") != "ready" {
		t.Fatalf("build: %v", ready)
	}
	run := func(agent, verdict string) string {
		o := f.runRequest()
		o["agent_version_id"] = agent
		id := str(requireStatus(t, f.request("POST", f.base+"/runs", o, map[string]string{"Idempotency-Key": ID()}), 202), "run_id")
		f.finishSession(t, id, verdict, Object{})
		return id
	}
	passed, failed, foreign := run(str(ready, "agent_version_id"), "pass"), run(str(ready, "agent_version_id"), "fail"), run(f.agent, "pass")

	operator := f.member(t, "")
	offer := Object{"brief": ref(brief), "build_id": ready["id"], "amount_minor": 500000, "currency": "RUB", "hosting": "cloud", "terms": "Договор 1", "run_ids": []any{passed}, "monthly_limit": 2}
	operator.do(t, "POST", "/orders", offer, 0, 404)
	f.do(t, "POST", "/orders", offer, 0, 403)
	if e := f.a.AssignOperator(ctx, "grant", f.userID(t), f.p); e == nil {
		t.Fatal("a member became the operator of the same project")
	}
	if e := f.a.AssignOperator(ctx, "grant", operator.userID(t), f.p); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{failed, foreign, ID()} {
		offer["run_ids"] = []any{bad}
		operator.do(t, "POST", "/orders", offer, 0, 422)
	}
	offer["run_ids"] = []any{passed}
	order := operator.do(t, "POST", "/orders", offer, 0, 201)
	path := "/orders/" + str(order, "id")
	operator.do(t, "GET", "/tester/plans", nil, 0, 404)

	accept := Object{"build_id": ready["id"], "run_ids": []any{passed}}
	operator.do(t, "POST", path+"/accept", accept, 1, 404)
	f.do(t, "POST", path+"/payment", Object{"status": "paid", "receipt_ref": "R-1"}, 1, 403)
	f.do(t, "POST", path+"/accept", Object{"build_id": ID(), "run_ids": []any{passed}}, 1, 422)
	f.do(t, "POST", path+"/accept", accept, 1, 200)
	f.do(t, "POST", "/deployments", Object{"order_id": order["id"]}, 0, 409)
	f.do(t, "POST", path+"/changes", Object{"reason": "Позже"}, 2, 409)
	operator.do(t, "POST", path+"/payment", Object{"status": "paid", "receipt_ref": "R-1"}, 1, 412)
	operator.do(t, "POST", path+"/payment", Object{"status": "paid", "receipt_ref": "R-1"}, 2, 200)

	deployment := f.do(t, "POST", "/deployments", Object{"order_id": order["id"]}, 0, 202)
	f.do(t, "POST", "/deployments", Object{"order_id": order["id"]}, 0, 409)
	deploymentPath := "/deployments/" + str(deployment, "id")
	f.do(t, "POST", deploymentPath+"/rotate-key", nil, 0, 403)
	f.work(t)
	deployment = f.do(t, "GET", deploymentPath, nil, 0, 200)
	if str(deployment, "state") != "active" || str(deployment, "endpoint") != f.a.Config.GatewayURL {
		t.Fatalf("deployment: %v", deployment)
	}

	f.exec(t, "UPDATE users SET totp_enabled_at=now(),totp_secret='x' WHERE id=$1", f.userID(t))
	if errorCode(f.do(t, "POST", deploymentPath+"/rotate-key", nil, 0, 403)) != "REAUTH_REQUIRED" {
		t.Fatal("stale factor accepted")
	}
	f.exec(t, "UPDATE web_sessions SET factor_verified_at=now()")
	old := str(f.do(t, "POST", deploymentPath+"/rotate-key", nil, 0, 201), "secret")
	key := str(f.do(t, "POST", deploymentPath+"/rotate-key", nil, 0, 201), "secret")
	var leaked int
	if e := f.a.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM deployment_keys WHERE key_hash LIKE '%'||$1||'%'", key).Scan(&leaked); e != nil || leaked != 0 {
		t.Fatal("key stored in clear text", e)
	}

	h := f.a.GatewayHandler()
	customer := Object{"external_customer_id": "c-1"}
	requireStatus(t, gatewayCall(h, "POST", "/v1/conversations", old, customer), 401)
	opened := requireStatus(t, gatewayCall(h, "POST", "/v1/conversations", key, customer), 201)
	if opened["internal"] != nil {
		t.Fatal("provider fields leaked to the client")
	}
	conversation := "/v1/conversations/" + str(opened, "conversation_id")
	requireStatus(t, gatewayCall(h, "GET", "/v1/conversations/"+ID(), key, nil), 404)
	requireStatus(t, gatewayCall(h, "GET", conversation, key, nil), 200)
	message := func(id, text string) *httptest.ResponseRecorder {
		return gatewayCall(h, "POST", conversation+"/messages", key, Object{"external_message_id": id, "text": text})
	}
	requireStatus(t, message("m-1", "Здравствуйте"), 200)
	requireStatus(t, message("m-1", "Здравствуйте"), 200)
	requireStatus(t, message("m-1", "Другой текст"), 409)
	var group sync.WaitGroup
	var accepted, limited atomic.Int32
	for i := range 5 {
		group.Go(func() {
			switch message("p-"+string(rune('a'+i)), "Текст").Code {
			case 200:
				accepted.Add(1)
			case 429:
				limited.Add(1)
			}
		})
	}
	group.Wait()
	if accepted.Load() != 1 || limited.Load() != 4 || delivered.Load() != 3 {
		t.Fatal("quota", accepted.Load(), limited.Load(), delivered.Load())
	}
	usage := f.do(t, "GET", "/usage", nil, 0, 200)
	if integer(usage, "messages", 0) != 2 || integer(usage, "spent_minor", 0) != 14 || integer(usage, "limit", 0) != 2 {
		t.Fatalf("usage: %v", usage)
	}
	requireStatus(t, gatewayCall(h, "POST", conversation+"/close", key, nil), 200)

	// A refund closes the order and the client access at once; the provider is told until it confirms.
	operator.do(t, "POST", path+"/payment", Object{"status": "refunded", "receipt_ref": "R-2"}, 3, 200)
	requireStatus(t, message("m-1", "Здравствуйте"), 401)
	if v := f.do(t, "GET", path, nil, 0, 200); str(v, "acceptance") != "terminated" {
		t.Fatalf("order: %v", v)
	}
	confirm := f.remote.reply
	f.remote.reply = func(string, Object, string) (any, int, error) { return nil, 0, status.Error(codes.Unimplemented, "") }
	f.work(t)
	f.remote.reply = confirm
	f.exec(t, "UPDATE tasks SET next_at=now() WHERE operation='Revoke'")
	f.work(t)
	var state string
	if e := f.a.DB.Pool.QueryRow(ctx, "SELECT state FROM tasks WHERE operation='Revoke'").Scan(&state); e != nil || state != "completed" || f.remote.calls["Revoke"] != 2 {
		t.Fatal("revocation", state, f.remote.calls, e)
	}
	f.do(t, "POST", deploymentPath+"/revoke", nil, 0, 200)
	f.do(t, "GET", "/orders", nil, 0, 200)
	f.do(t, "GET", "/deployments", nil, 0, 200)

	// Requested changes keep the order readable for both sides.
	order = operator.do(t, "POST", "/orders", offer, 0, 201)
	changed := f.do(t, "POST", "/orders/"+str(order, "id")+"/changes", Object{"reason": "Изменить условия"}, 1, 200)
	if str(changed, "acceptance") != "changes_requested" {
		t.Fatalf("changes: %v", changed)
	}
	operator.do(t, "GET", "/orders/"+str(order, "id"), nil, 0, 200)
}
