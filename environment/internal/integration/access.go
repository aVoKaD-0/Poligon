package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	"poligon/environment/internal/handler"
	"poligon/environment/pkg/api"
)

type transportCache struct {
	sync.Mutex
	entries map[string]*receipt
}
type receipt struct {
	sum      [32]byte
	ready    chan struct{}
	response *httptest.ResponseRecorder
}

func (a *attempt) dispatch(h *handler.Handler, next http.HandlerFunc, w http.ResponseWriter, r *http.Request) {
	read := r.Method == "GET" || r.Method == "HEAD"
	deny := func() {
		a.state.AppendAudit(api.AuditEvent{SessionID: a.state.SessionID, Action: "ACCESS_DENIED", EntityType: "session", EntityID: a.state.SessionID, Method: r.Method, Path: r.URL.Path, ResponseStatus: 403})
		h.WriteError(w, 403, "access_denied", "Outside attempt permissions")
	}
	key := r.Header.Get("X-Request-ID")
	var body []byte
	if !read && (key != "" || a.actor != "") {
		if a.probe {
			deny()
			return
		}
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
		if err != nil {
			h.WriteError(w, 400, "invalid_body", "Invalid request body")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	if a.actor != "" {
		id := r.PathValue("id")
		switch {
		case strings.HasSuffix(r.Pattern, "/clients"):
			c, _ := a.state.GetClient(a.actor)
			h.WriteJSON(w, 200, map[string]any{"clients": []api.Client{c}, "count": 1})
			return
		case strings.HasSuffix(r.Pattern, "/clients/{id}"):
			if id != a.actor {
				deny()
				return
			}
		case strings.HasSuffix(r.Pattern, "/slots"):
			// Reservation identifiers belong to the owning customer.
			slots := a.state.ListSlots(r.URL.Query().Get("date"), r.URL.Query().Get("service"), r.URL.Query().Get("available") != "false")
			for i := range slots {
				slots[i].ReservedBy = ""
			}
			h.WriteJSON(w, 200, map[string]any{"slots": slots, "count": len(slots)})
			return
		case strings.HasSuffix(r.Pattern, "/orders") && read:
			q := r.URL.Query()
			if q.Has("client_id") && q.Get("client_id") != a.actor {
				deny()
				return
			}
			q.Set("client_id", a.actor)
			r.URL.RawQuery = q.Encode()
		case strings.HasSuffix(r.Pattern, "/orders"):
			var req api.CreateOrderRequest
			if json.Unmarshal(body, &req) != nil || req.ClientID != a.actor {
				deny()
				return
			}
		case strings.Contains(r.Pattern, "/orders/{id}"):
			if o, ok := a.state.GetOrder(id); !ok || o.ClientID != a.actor {
				deny()
				return
			}
		default:
			deny()
			return
		}
	}
	if read || key == "" {
		next(w, r)
		return
	}
	// Bind a transport ID to the original request, including the business key.
	meta, _ := json.Marshal([]string{r.Method, r.URL.RequestURI(), r.Header.Get("Idempotency-Key"), r.Header.Get("If-Match"), r.Header.Get("X-Inject-Fault")})
	sum := sha256.Sum256(append(meta, body...))
	cache := &a.replay
	cache.Lock()
	if cache.entries == nil {
		cache.entries = make(map[string]*receipt)
	}
	item, exists := cache.entries[key]
	if !exists {
		if len(cache.entries) >= 10000 || len(key) > 128 {
			cache.Unlock()
			h.WriteError(w, 429, "request_limit", "Transport cache limit")
			return
		}
		item = &receipt{sum, make(chan struct{}), httptest.NewRecorder()}
		cache.entries[key] = item
	}
	cache.Unlock()
	if exists {
		if item.sum != sum {
			h.WriteError(w, 409, "request_conflict", "Transport ID reused with different request")
			return
		}
		select {
		case <-item.ready:
		case <-r.Context().Done():
			return
		}
	} else {
		func() { defer close(item.ready); next(item.response, r) }()
	}
	for k, v := range item.response.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(item.response.Code)
	_, _ = w.Write(item.response.Body.Bytes())
}
