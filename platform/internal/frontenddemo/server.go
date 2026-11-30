// Package frontenddemo serves synthetic data for the published frontend client.
// It has no connection to Platform storage, credentials or execution services.
package frontenddemo

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Scenario struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Expected    string `json:"expected"`
}

type Catalog struct {
	Scenarios     []Scenario `json:"scenarios"`
	AgentVersions []string   `json:"agentVersions"`
}

type RunConfig struct {
	ScenarioID string `json:"scenarioId"`
	Agent      string `json:"agent"`
}

type Run struct {
	RunConfig
	ID           string `json:"id"`
	StartedAt    string `json:"startedAt"`
	ScenarioName string `json:"scenarioName"`
	Duration     *int   `json:"duration"`
	Status       string `json:"status"`
}

type Event struct {
	Time       string `json:"time"`
	Source     string `json:"source"`
	Message    string `json:"message"`
	Operation  string `json:"operation,omitempty"`
	Parameters string `json:"parameters,omitempty"`
	Warning    bool   `json:"warning,omitempty"`
}

type Report struct {
	Run      Run     `json:"run"`
	Expected string  `json:"expected"`
	Actual   *string `json:"actual"`
	Events   []Event `json:"events"`
}

type Config struct {
	AllowedOrigins []string
	FrontendDir    string
}

type record struct {
	id      string
	config  RunConfig
	started time.Time
}

type Server struct {
	mu      sync.Mutex
	runs    map[string]record
	catalog Catalog
	origins map[string]bool
	files   http.Handler
	now     func() time.Time
}

const maxRuns = 500

// New creates a public demonstration server with a shared in-memory history.
func New(cfg Config) (*Server, error) {
	s := &Server{runs: make(map[string]record), catalog: demoCatalog(), origins: make(map[string]bool), now: time.Now}
	for _, origin := range cfg.AllowedOrigins {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
			u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.Contains(u.Host, "*") {
			return nil, errors.New("DEMO_ALLOWED_ORIGINS must contain exact http(s) origins without paths or wildcards")
		}
		s.origins[origin] = true
	}
	if cfg.FrontendDir != "" {
		index, err := os.Stat(filepath.Join(cfg.FrontendDir, "index.html"))
		if err != nil || !index.Mode().IsRegular() {
			return nil, errors.New("FRONTEND_DIR must contain the built frontend index.html")
		}
		s.files = http.FileServer(http.Dir(cfg.FrontendDir))
	}
	for i, agent := range s.catalog.AgentVersions {
		id := []string{"demo-passed", "demo-defect", "demo-error"}[i]
		s.runs[id] = record{id: id, config: RunConfig{"timeout-after-save", agent}, started: s.now().UTC().Add(-time.Duration(3-i) * time.Hour)}
	}
	return s, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/catalog", func(w http.ResponseWriter, r *http.Request) { sendJSON(w, 200, s.catalog) })
	mux.HandleFunc("GET /api/runs", s.list)
	mux.HandleFunc("POST /api/runs", s.start)
	mux.HandleFunc("GET /api/runs/{id}", s.report)
	for _, path := range []string{"/livez", "/readyz"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			sendJSON(w, 200, map[string]string{"status": "ok", "mode": "demo"})
		})
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { sendError(w, 404, "NOT_FOUND", "API route not found") })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			sendError(w, 405, "METHOD_NOT_ALLOWED", "Method not allowed")
			return
		}
		if s.files != nil {
			s.files.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != "/" {
			sendError(w, 404, "NOT_FOUND", "Route not found")
			return
		}
		sendJSON(w, 200, map[string]string{"service": "Poligon frontend demo", "mode": "demo", "api": "/api", "notice": "Synthetic data; runs are not executed; history resets on restart"})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Poligon-Mode", "demo")
		w.Header().Set("X-Request-ID", rand.Text())
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Add("Vary", "Origin")
		if origin := r.Header.Get("Origin"); origin != "" {
			// Same-origin hosting also works behind a TLS-terminating proxy.
			u, err := url.Parse(origin)
			sameHost := err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host == r.Host && u.Path == "" && u.RawQuery == "" && u.Fragment == "" && u.User == nil
			if !s.origins[origin] && !sameHost {
				sendError(w, 403, "ORIGIN_NOT_ALLOWED", "Frontend origin is not allowed")
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Expose-Headers", "X-Poligon-Mode, X-Request-ID")
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	records := make([]record, 0, len(s.runs))
	for _, item := range s.runs {
		records = append(records, item)
	}
	s.mu.Unlock()
	sort.Slice(records, func(i, j int) bool {
		if records[i].started.Equal(records[j].started) {
			return records[i].id > records[j].id
		}
		return records[i].started.After(records[j].started)
	})
	runs := make([]Run, 0, len(records))
	now := s.now()
	for _, item := range records {
		runs = append(runs, s.view(item, now).Run)
	}
	sendJSON(w, 200, runs)
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		sendError(w, 415, "UNSUPPORTED_MEDIA_TYPE", "Use application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var config RunConfig
	if err := decoder.Decode(&config); err != nil {
		sendError(w, 400, "INVALID_JSON", "Expected an object with scenarioId and agent")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		sendError(w, 400, "INVALID_JSON", "Expected a single JSON object")
		return
	}
	if s.scenario(config.ScenarioID).ID == "" || !s.hasAgent(config.Agent) {
		sendError(w, 422, "INVALID_RUN_CONFIG", "Select scenarioId and agent from GET /api/catalog")
		return
	}
	s.mu.Lock()
	if len(s.runs) >= maxRuns {
		s.mu.Unlock()
		sendError(w, 429, "DEMO_LIMIT_REACHED", "Demo history is full; restart the demo server to reset it")
		return
	}
	id := "demo-" + rand.Text()
	s.runs[id] = record{id: id, config: config, started: s.now().UTC()}
	s.mu.Unlock()
	w.Header().Set("Location", "/api/runs/"+id)
	sendJSON(w, http.StatusAccepted, map[string]string{"id": id})
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	item, ok := s.runs[r.PathValue("id")]
	s.mu.Unlock()
	if !ok {
		sendError(w, 404, "RUN_NOT_FOUND", "Run not found")
		return
	}
	sendJSON(w, 200, s.view(item, s.now()))
}

func (s *Server) scenario(id string) Scenario {
	for _, scenario := range s.catalog.Scenarios {
		if scenario.ID == id {
			return scenario
		}
	}
	return Scenario{}
}

func (s *Server) hasAgent(agent string) bool {
	for _, version := range s.catalog.AgentVersions {
		if version == agent {
			return true
		}
	}
	return false
}

func sendJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func sendError(w http.ResponseWriter, status int, code, message string) {
	sendJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message, "request_id": w.Header().Get("X-Request-ID"), "details": map[string]any{}}})
}
