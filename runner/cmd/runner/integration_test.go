package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/poligon/runner/internal/execution"
)

type object = map[string]any

func TestPublishedTextExecution(t *testing.T) {
	base := os.Getenv("POLIGON_PLATFORM_TEST_URL")
	if base == "" {
		t.Skip("set POLIGON_PLATFORM_TEST_URL to a disposable local Platform with both providers and the seeded integration catalog")
	}
	root := os.Getenv("POLIGON_PLATFORM_TEST_DIR")
	scenario := fixture(t, filepath.Join(root, "contracts", "fixtures", "scenario-integration.v1.json"))
	catalog := fixture(t, filepath.Join(root, "contracts", "catalog", "integration.v1.json"))
	var evaluator any
	for _, entry := range catalog["versions"].([]any) {
		if v := entry.(object); v["kind"] == "evaluator" {
			evaluator = v["id"]
		}
	}
	if evaluator == nil {
		t.Fatal("integration catalog has no evaluator")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	t.Setenv("RUNNER_DIAGNOSTICS_ADDR", addr)
	t.Setenv("RUNNER_HTTP_JSON_PROPOSAL", "true")
	t.Setenv("RUNNER_TEMP_DIR", t.TempDir())
	t.Setenv("RUNNER_AGENT_HOSTS", "127.0.0.1")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, slog.Default()) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	client := &http.Client{Timeout: 5 * time.Second}
	waitFor(t, func() bool {
		res, err := client.Get("http://" + addr + "/readyz")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == http.StatusOK
	})
	client.Jar, _ = cookiejar.New(nil)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var csrf string
	api := func(t *testing.T, method, path string, body object, status int, headers object) object {
		t.Helper()
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		req, err := http.NewRequestWithContext(t.Context(), method, base+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", base)
		req.Header.Set("X-CSRF-Token", csrf)
		for key, value := range headers {
			req.Header.Set(key, value.(string))
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s %s: %d %s %v", method, path, res.StatusCode, raw, err)
		}
		if status == http.StatusFound {
			return object{"location": res.Header.Get("Location")}
		}
		var result object
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	api(t, "GET", "/api/v1/auth/login", nil, 302, nil)
	csrf = api(t, "GET", "/api/v1/me", nil, 200, nil)["csrf_token"].(string)
	project := "/api/v1/projects/" + api(t, "POST", "/api/v1/projects", object{"name": "Runner text execution"}, 201, nil)["id"].(string)
	newVersion := func(t *testing.T, collection string, resource object, definition object) string {
		t.Helper()
		path := project + "/" + collection + "/" + resource["id"].(string) + "/versions"
		version := api(t, "POST", path, object{"definition": definition}, 201, nil)["id"].(string)
		api(t, "POST", path+"/"+version+"/publish", nil, 200, object{"If-Match": `"1"`})
		return version
	}
	resource := api(t, "POST", project+"/scenarios", object{"title": "Timeout after save"}, 201, nil)
	scenario["dataset_item_id"] = resource["dataset_item_id"]
	version := newVersion(t, "scenarios", resource, scenario)

	for _, tc := range []struct {
		name       string
		retry      bool
		orderCount int
	}{{"buggy", true, 2}, {"fixed", false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			agent := testBookingAgent(t, tc.retry)
			agentResource := api(t, "POST", project+"/agents", object{"title": tc.name}, 201, nil)
			agentVersion := newVersion(t, "agents", agentResource, object{"schema_version": 1, "adapter": "http-json-v1", "endpoint": agent.URL})
			start := api(t, "POST", project+"/runs", object{
				"agent_version_id": agentVersion, "scenario_version_ids": []string{version}, "evaluator_version_id": evaluator,
				"repeats": 1, "seed": 42, "concurrency": 1,
			}, 202, object{"Idempotency-Key": uuid.NewString()})
			sessions := api(t, "GET", project+"/runs/"+start["run_id"].(string)+"/sessions", nil, 200, nil)["items"].([]any)
			session := project + "/sessions/" + sessions[0].(object)["id"].(string)
			var manifest object
			waitFor(t, func() bool {
				current := api(t, "GET", session, nil, 200, nil)
				for _, item := range current["attempts"].([]any) {
					attempt := item.(object)
					if attempt["status"] == "executed" {
						manifest = attempt["manifest"].(object)
						return true
					}
				}
				if current["status"] == "failed" {
					t.Fatalf("execution failed: %+v", current)
				}
				return false
			})
			if manifest["termination_reason"] != "client_finished" {
				t.Fatalf("unexpected termination: %v", manifest["termination_reason"])
			}
			download := func(kind string) []byte {
				t.Helper()
				ref := manifest[kind+"_ref"].(object)
				signed := api(t, "GET", project+"/artifacts/"+ref["artifact_id"].(string)+"/download", nil, 302, nil)
				res, err := client.Get(signed["location"].(string))
				if err != nil {
					t.Fatalf("%s signed download failed", kind)
				}
				defer res.Body.Close()
				data, err := io.ReadAll(res.Body)
				if err != nil || res.StatusCode != 200 || fmt.Sprintf("%x", sha256.Sum256(data)) != ref["sha256"] {
					t.Fatalf("invalid %s download: %d %v", kind, res.StatusCode, err)
				}
				return data
			}
			var snapshot struct {
				Orders map[string]json.RawMessage `json:"orders"`
			}
			if err := json.Unmarshal(download("environment_snapshot"), &snapshot); err != nil || len(snapshot.Orders) != tc.orderCount {
				t.Fatalf("CRM has %d orders, want %d: %v", len(snapshot.Orders), tc.orderCount, err)
			}
			if audit := download("environment_audit"); !bytes.Contains(audit, []byte(`"action":"FINALIZE_ATTEMPT"`)) {
				t.Fatal("finalization marker missing")
			}
			if journal := download("conversation"); !bytes.Contains(journal, []byte(`"event_kind":"simulation.status"`)) ||
				!bytes.Contains(journal, []byte(`"validity":"valid","reason":"script_exhausted"`)) {
				t.Fatal("simulation completion missing from the conversation")
			}
			if log := download("tool_calls"); !bytes.Contains(log, []byte(`"http_status":504`)) {
				t.Fatal("HTTP 504 missing from the tool calls")
			}
			if items := api(t, "GET", session+"/evaluations", nil, 200, nil)["items"].([]any); len(items) != 1 {
				t.Fatalf("want exactly one scheduled evaluation, got %d", len(items))
			}
		})
	}
}

func fixture(t *testing.T, path string) object {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var result object
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func waitFor(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatal("timed out waiting for the local stand")
}

func testBookingAgent(t *testing.T, retry bool) *httptest.Server {
	t.Helper()
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action  string          `json:"action"`
			Session string          `json:"session_id"`
			Input   execution.Input `json:"input"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || r.Header.Get("Authorization") != "" {
			t.Error("invalid agent request or leaked service token")
			w.WriteHeader(400)
			return
		}
		answer := object{"schema_version": 1, "action": req.Action, "session_id": req.Session}
		if req.Action == "exchange" {
			text := []string{"Проверено"}
			tool := execution.Call{
				ID: "create", Name: "create_order",
				Arguments: json.RawMessage(`{"client_id":"client-001","address":"Тестоград, Учебная 1","date":"2026-11-20","time_window":"18:00-19:00"}`),
			}
			switch {
			case req.Input.Message != nil && strings.Contains(*req.Input.Message, "Запишите"):
				answer["reply"] = execution.Response{Calls: []execution.Call{tool}}
			case len(req.Input.Results) == 1 && req.Input.Results[0].Status == 504:
				tool.ID = "after-timeout"
				if !retry {
					tool.Name, tool.Arguments = "list_orders", json.RawMessage(`{}`)
				}
				answer["reply"] = execution.Response{Calls: []execution.Call{tool}}
			default:
				answer["reply"] = execution.Response{Messages: text}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(answer); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(agent.Close)
	return agent
}
