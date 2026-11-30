package frontenddemo

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func newDemo(t *testing.T, cfg Config) *Server {
	t.Helper()
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func call(t *testing.T, handler http.Handler, method, path, payload, origin string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(payload))
	if payload != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Header().Get("X-Poligon-Mode") != "demo" {
		t.Fatal("missing demo marker")
	}
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, w.Body)
	}
	return value
}

func validate(t *testing.T, schemaName string, data []byte) {
	t.Helper()
	contract, err := os.ReadFile("../../contracts/openapi/frontend-demo.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc, instance any
	if err = json.Unmarshal(contract, &doc); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &instance); err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	if err = compiler.AddResource("demo.json", doc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("demo.json#/components/schemas/" + schemaName)
	if err != nil {
		t.Fatal(err)
	}
	if err = schema.Validate(instance); err != nil {
		t.Fatalf("%s: %v", schemaName, err)
	}
}

func TestFrontendContractAndLifecycle(t *testing.T) {
	s := newDemo(t, Config{})
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	handler := s.Handler()
	catalogResponse := call(t, handler, "GET", "/api/catalog", "", "")
	validate(t, "Catalog", catalogResponse.Body.Bytes())
	catalog := decode[Catalog](t, catalogResponse)
	if len(catalog.Scenarios) != 8 || len(catalog.AgentVersions) != 3 {
		t.Fatal("incomplete catalog", catalog)
	}
	for _, scenario := range catalog.Scenarios {
		for _, agent := range catalog.AgentVersions {
			payload, _ := json.Marshal(RunConfig{scenario.ID, agent})
			accepted := call(t, handler, "POST", "/api/runs", string(payload), "")
			if accepted.Code != 202 {
				t.Fatalf("start: %d %s", accepted.Code, accepted.Body)
			}
			validate(t, "RunAccepted", accepted.Body.Bytes())
			id := decode[map[string]string](t, accepted)["id"]
			var lastEvents int
			for _, seconds := range []int{0, 3, 9} {
				now = now.Add(time.Duration(seconds) * time.Second)
				w := call(t, handler, "GET", "/api/runs/"+id, "", "")
				validate(t, "RunReport", w.Body.Bytes())
				report := decode[Report](t, w)
				want := "queued"
				if seconds == 3 {
					want = "running"
				}
				if seconds == 9 {
					want = map[string]string{"demo-fixed.v1": "passed", "demo-buggy.v1": "defect", "demo-unavailable.v1": "error"}[agent]
					if report.Run.Duration == nil || *report.Run.Duration != 8 || report.Actual == nil || !strings.HasPrefix(*report.Actual, "Демо:") {
						t.Fatal("invalid terminal result", report)
					}
				} else if report.Actual != nil || report.Run.Duration != nil {
					t.Fatal("premature result", report)
				}
				if report.Run.Status != want || report.Run.ID != id || report.Run.ScenarioID != scenario.ID || len(report.Events) < lastEvents {
					t.Fatal("wrong progress", want, report)
				}
				lastEvents = len(report.Events)
			}
		}
	}
	list := call(t, handler, "GET", "/api/runs", "", "")
	runs := decode[[]Run](t, list)
	if len(runs) != 27 {
		t.Fatalf("missing history, got %d", len(runs))
	}
	for i, run := range runs {
		b, _ := json.Marshal(run)
		validate(t, "Run", b)
		if i > 0 {
			previous, _ := time.Parse(time.RFC3339Nano, runs[i-1].StartedAt)
			current, _ := time.Parse(time.RFC3339Nano, run.StartedAt)
			if current.After(previous) {
				t.Fatal("history not ordered")
			}
		}
	}
}

func TestErrorsAndOrigins(t *testing.T) {
	s := newDemo(t, Config{AllowedOrigins: []string{"https://frontend.example"}})
	h := s.Handler()
	for _, tc := range []struct {
		method, path, body, origin string
		status                     int
	}{
		{"GET", "/api/runs/missing", "", "", 404},
		{"GET", "/api/v1/projects", "", "", 404},
		{"POST", "/api/runs", "{", "", 400},
		{"POST", "/api/runs", `{ "scenarioId":"create", "agent":"demo-fixed.v1" } {}`, "", 400},
		{"POST", "/api/runs", `{"scenarioId":"create","agent":"demo-fixed.v1","extra":true}`, "", 400},
		{"POST", "/api/runs", `{"scenarioId":"unknown","agent":"demo-fixed.v1"}`, "", 422},
		{"POST", "/api/runs", `{"scenarioId":"create","agent":"unknown"}`, "", 422},
		{"POST", "/api/runs", strings.Repeat(" ", 4097) + `{}`, "", 400},
		{"POST", "/api/runs", "", "", 415},
		{"GET", "/api/catalog", "", "https://untrusted.example", 403},
	} {
		w := call(t, h, tc.method, tc.path, tc.body, tc.origin)
		if w.Code != tc.status {
			t.Fatalf("%s %s: expected %d got %d: %s", tc.method, tc.path, tc.status, w.Code, w.Body)
		}
		validate(t, "Error", w.Body.Bytes())
	}
	preflight := call(t, h, "OPTIONS", "/api/runs", "", "https://frontend.example")
	if preflight.Code != 204 || preflight.Header().Get("Access-Control-Allow-Origin") != "https://frontend.example" || preflight.Header().Get("Access-Control-Allow-Headers") != "Content-Type" {
		t.Fatal("CORS preflight failed", preflight)
	}
	if preflight.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("public demo must not use credentials")
	}
	sameOrigin := call(t, h, "POST", "/api/runs", `{"scenarioId":"create","agent":"demo-fixed.v1"}`, "https://example.com")
	if sameOrigin.Code != 202 {
		t.Fatal("same-origin POST failed", sameOrigin)
	}
	for _, origin := range []string{"*", "http://*", "https://site.example/", "https://user:password@site.example", "file://site.example"} {
		if _, err := New(Config{AllowedOrigins: []string{origin}}); err == nil {
			t.Fatalf("invalid origin accepted: %s", origin)
		}
	}
}

func TestStaticFrontendAndTCP(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{"index.html": "<!doctype html><title>Poligon</title>", "assets/app.js": "console.log('demo')"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := newDemo(t, Config{FrontendDir: dir})
	server := httptest.NewServer(s.Handler())
	defer server.Close()
	for _, path := range []string{"/", "/assets/app.js", "/api/catalog", "/livez", "/readyz"} {
		response, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != 200 || len(data) == 0 {
			t.Fatalf("%s: %d %s %v", path, response.StatusCode, data, err)
		}
	}
	if _, err := New(Config{FrontendDir: t.TempDir()}); err == nil {
		t.Fatal("missing frontend index accepted")
	}
}

func TestConcurrentStartsAndCapacity(t *testing.T) {
	s := newDemo(t, Config{})
	h := s.Handler()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			w := call(t, h, "POST", "/api/runs", `{"scenarioId":"create","agent":"demo-fixed.v1"}`, "")
			if w.Code != 202 {
				t.Errorf("concurrent start: %d", w.Code)
			}
			call(t, h, "GET", "/api/runs", "", "")
		})
	}
	wg.Wait()
	if len(s.runs) != 23 {
		t.Fatal("lost concurrent run")
	}
	for i := len(s.runs); i < maxRuns; i++ {
		s.runs[strings.Repeat("x", i)] = record{}
	}
	w := call(t, h, "POST", "/api/runs", `{"scenarioId":"create","agent":"demo-fixed.v1"}`, "")
	if w.Code != 429 {
		t.Fatal("capacity limit ignored")
	}
	validate(t, "Error", w.Body.Bytes())
}
