package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/poligon/platform/contracts"
)

// Client API of a delivered agent (agent.delivery.v1.json). It runs on its own address,
// separately from the dashboard, and accepts only deployment keys.

const spentHeader = "X-Poligon-Spent-Minor"

var gatewayClient = &http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

var gatewaySchemas = func() map[string]string {
	b, e := contracts.Files.ReadFile("openapi/agent.delivery.v1.json")
	if e != nil {
		panic(e)
	}
	return map[string]string{"document": string(b)}
}()

type delivery struct{ id, key, endpoint string }

func (a *App) GatewayHandler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, Object{"status": "ok"}) })
	m.HandleFunc("GET /openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, gatewaySchemas["document"])
	})
	m.HandleFunc("POST /v1/conversations", a.wrap(a.gatewayOpen))
	m.HandleFunc("GET /v1/conversations/{id}", a.wrap(a.gatewayConversation))
	m.HandleFunc("POST /v1/conversations/{id}/messages", a.wrap(a.gatewaySend))
	m.HandleFunc("POST /v1/conversations/{id}/close", a.wrap(a.gatewayConversation))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := ID()
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		r = r.WithContext(context.WithValue(r.Context(), ctxKey("request_id"), id))
		defer func() {
			if recover() != nil {
				writeError(w, r, errors.New("panic"))
			}
		}()
		m.ServeHTTP(w, r)
	})
}

func (a *App) gatewayAccess(r *http.Request) (delivery, error) {
	var d delivery
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(secret, "plg_") {
		return d, fail(401, "UNAUTHENTICATED", "Требуется ключ клиента")
	}
	e := a.DB.Pool.QueryRow(r.Context(), "SELECT d.id::text,k.id::text,d.endpoint FROM deployment_keys k JOIN deployments d ON d.id=k.deployment_id WHERE k.key_hash=$1 AND k.revoked_at IS NULL AND d.state='active' AND d.hosting='cloud'", hash([]byte(secret))).Scan(&d.id, &d.key, &d.endpoint)
	if errors.Is(e, pgx.ErrNoRows) {
		return d, fail(401, "UNAUTHENTICATED", "Ключ недействителен или отозван")
	}
	return d, e
}

func (a *App) gatewayOpen(w http.ResponseWriter, r *http.Request) (any, error) {
	d, e := a.gatewayAccess(r)
	if e != nil {
		return nil, e
	}
	o, e := body(w, r)
	if e != nil {
		return nil, e
	}
	if e = requireFields(o, []string{"external_customer_id"}, "external_customer_id"); e != nil || str(o, "external_customer_id") == "" {
		return nil, invalidAt("/external_customer_id", "REQUIRED", "Требуется непустой external_customer_id")
	}
	answer, _, e := a.forward(r, d, "/v1/conversations", o)
	if e != nil {
		return nil, e
	}
	if _, e = a.DB.Pool.Exec(r.Context(), "INSERT INTO deployment_conversations(deployment_id,id) VALUES($1,$2) ON CONFLICT DO NOTHING", d.id, answer["conversation_id"]); e != nil {
		return nil, e
	}
	writeJSON(w, 201, answer)
	return nil, nil
}

// ownConversation hides conversations of other deployments.
func (a *App) ownConversation(r *http.Request) (delivery, string, error) {
	d, e := a.gatewayAccess(r)
	if e != nil {
		return d, "", e
	}
	id := r.PathValue("id")
	if !validID(id) {
		return d, "", notFound()
	}
	var ok bool
	e = a.DB.Pool.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM deployment_conversations WHERE deployment_id=$1 AND id=$2)", d.id, id).Scan(&ok)
	if e == nil && !ok {
		e = notFound()
	}
	return d, id, e
}

func (a *App) gatewayConversation(w http.ResponseWriter, r *http.Request) (any, error) {
	d, id, e := a.ownConversation(r)
	if e != nil {
		return nil, e
	}
	path := "/v1/conversations/" + id
	if r.Method == "POST" {
		if e = noBody(w, r); e != nil {
			return nil, e
		}
		path += "/close"
	}
	answer, _, e := a.forward(r, d, path, nil)
	return answer, e
}

func (a *App) gatewaySend(w http.ResponseWriter, r *http.Request) (any, error) {
	d, id, e := a.ownConversation(r)
	if e != nil {
		return nil, e
	}
	o, e := body(w, r)
	if e != nil {
		return nil, e
	}
	external, text := str(o, "external_message_id"), str(o, "text")
	if e = requireFields(o, []string{"external_message_id", "text"}, "external_message_id", "text"); e != nil {
		return nil, e
	}
	if external == "" || text == "" || len([]rune(text)) > 12000 {
		return nil, invalidAt("/text", "MESSAGE", "Нужны external_message_id и text длиной до 12000 символов")
	}
	if e = a.countMessage(r.Context(), d, id, external, hash([]byte(text))); e != nil {
		return nil, e
	}
	answer, spent, e := a.forward(r, d, "/v1/conversations/"+id+"/messages", o)
	if e != nil {
		return nil, e
	}
	_, e = a.DB.Pool.Exec(r.Context(), "UPDATE deployment_messages SET spent_minor=$4 WHERE deployment_id=$1 AND conversation_id=$2 AND external_message_id=$3", d.id, id, external, spent)
	return answer, e
}

// countMessage charges a unique message once, before the provider sees it. A repeated
// message is free, and the row lock keeps parallel requests within the monthly limit.
func (a *App) countMessage(ctx context.Context, d delivery, conversation, external, sha string) error {
	return a.DB.Tx(ctx, func(tx pgx.Tx) error {
		var limit, used int64
		var state string
		if e := tx.QueryRow(ctx, "SELECT monthly_limit,state FROM deployments WHERE id=$1 FOR UPDATE", d.id).Scan(&limit, &state); e != nil {
			return e
		}
		if state != "active" {
			return fail(401, "UNAUTHENTICATED", "Размещение отозвано")
		}
		var stored string
		e := tx.QueryRow(ctx, "SELECT body_sha256 FROM deployment_messages WHERE deployment_id=$1 AND conversation_id=$2 AND external_message_id=$3", d.id, conversation, external).Scan(&stored)
		if e == nil {
			if stored != sha {
				return fail(409, "IDEMPOTENCY_CONFLICT", "external_message_id уже использован с другим текстом")
			}
			return nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if e = tx.QueryRow(ctx, "SELECT count(*) FROM deployment_messages WHERE deployment_id=$1 AND created_at>=date_trunc('month',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'", d.id).Scan(&used); e != nil {
			return e
		}
		if used >= limit {
			return fail(429, "QUOTA_EXCEEDED", "Месячный лимит сообщений исчерпан")
		}
		_, e = tx.Exec(ctx, "INSERT INTO deployment_messages(deployment_id,conversation_id,external_message_id,body_sha256,key_id) VALUES($1,$2,$3,$4,$5)", d.id, conversation, external, sha, d.key)
		return e
	})
}

// forward calls the hosted agent. The client key is never passed on; the provider gets
// the service token instead.
func (a *App) forward(r *http.Request, d delivery, path string, o Object) (Object, int64, error) {
	unavailable := fail(503, "DEPENDENCY_UNAVAILABLE", "Агент временно недоступен. Повторите запрос с тем же ключом")
	if e := a.Config.ValidateEndpoint(r.Context(), d.endpoint); e != nil {
		return nil, 0, unavailable
	}
	var payload io.Reader
	if o != nil {
		payload = bytes.NewReader(encode(o))
	}
	req, e := http.NewRequestWithContext(r.Context(), r.Method, strings.TrimRight(d.endpoint, "/")+path, payload)
	if e != nil {
		return nil, 0, e
	}
	if r.Method == "POST" {
		key, e := idempotencyKey(r)
		if e != nil {
			return nil, 0, e
		}
		req.Header.Set("Idempotency-Key", key)
	}
	if o != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+a.Config.GatewayToken)
	req.Header.Set("X-Poligon-Deployment-ID", d.id)
	resp, e := gatewayClient.Do(req)
	if e != nil {
		return nil, 0, unavailable
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if e != nil || len(b) > 1<<20 {
		return nil, 0, unavailable
	}
	switch resp.StatusCode {
	case 200, 201:
	case 400, 404, 409, 410, 422, 429:
		return nil, 0, fail(resp.StatusCode, map[int]string{400: "INVALID_REQUEST", 404: "NOT_FOUND", 409: "CONFLICT", 410: "CONVERSATION_CLOSED", 422: "VALIDATION_ERROR", 429: "RATE_LIMITED"}[resp.StatusCode], "Агент отклонил запрос")
	default:
		return nil, 0, unavailable
	}
	answer := obj(b)
	if !json.Valid(b) || !validID(str(answer, "conversation_id")) || !validID(str(answer, "agent_version")) || !contains([]string{"active", "handoff", "closed"}, str(answer, "status")) || (r.PathValue("id") != "" && str(answer, "conversation_id") != r.PathValue("id")) {
		return nil, 0, unavailable
	}
	if strings.HasSuffix(path, "/messages") && (str(answer, "text") == "" || !validID(str(answer, "message_id"))) {
		return nil, 0, unavailable
	}
	clean := Object{}
	for _, field := range []string{"conversation_id", "agent_version", "status", "message_id", "text", "handoff_id"} {
		if v, ok := answer[field]; ok {
			clean[field] = v
		}
	}
	spent, e := strconv.ParseInt(resp.Header.Get(spentHeader), 10, 64)
	if e != nil || spent < 0 {
		spent = 0
	}
	return clean, spent, nil
}
