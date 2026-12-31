package platform

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Features gates the 2.2 functions independently. Everything new is off by default,
// so an upgrade does not change the behaviour of an existing installation.
type Features struct{ Accounts, Planning, Probes, PlanRuns, Commerce bool }

func (f Features) need(enabled bool, name string) error {
	if enabled {
		return nil
	}
	return fail(503, "FEATURE_DISABLED", "Функция временно выключена: "+name)
}

// input reads a command body and checks it against the operation's schema. Commands
// without a body accept an empty one.
func input(w http.ResponseWriter, r *http.Request) (Object, error) {
	route := r.Pattern
	if _, path, ok := strings.Cut(route, " "); ok {
		route = path
	}
	if r.ContentLength == 0 {
		return nil, fail(400, "INVALID_JSON", "Требуется тело запроса")
	}
	o, e := body(w, r)
	if e != nil {
		return nil, e
	}
	return o, validateContract(requestPointer(r.Method, route), o)
}

func noBody(w http.ResponseWriter, r *http.Request) error {
	if r.ContentLength == 0 {
		return nil
	}
	o, e := body(w, r)
	if e != nil {
		return e
	}
	if len(o) != 0 {
		return invalidAt("/", "UNEXPECTED_BODY", "Команда не принимает тело")
	}
	return nil
}

// Result of an idempotent command. Secrets and one-time codes must never be put here.
type commandResult struct {
	status int
	body   Object
}

func idempotencyKey(r *http.Request) (string, error) {
	key := strings.ToLower(r.Header.Get("Idempotency-Key"))
	if !validID(key) {
		return "", invalidAt("/Idempotency-Key", "IDEMPOTENCY_KEY", "Требуется Idempotency-Key в формате UUID")
	}
	return key, nil
}

func storedCommand(ctx context.Context, q Queryer, r *http.Request, key, sha string) (*commandResult, error) {
	var method, path, stored string
	var response []byte
	result := &commandResult{}
	e := q.QueryRow(ctx, "SELECT method,path,body_sha256,status,response FROM api_idempotency WHERE actor=$1 AND key=$2 AND expires_at>now()", actor(ctx).ID, key).Scan(&method, &path, &stored, &result.status, &response)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	if method != r.Method || path != r.URL.Path || stored != sha {
		return nil, fail(409, "IDEMPOTENCY_CONFLICT", "Idempotency-Key уже использован для другого запроса")
	}
	result.body = obj(response)
	return result, nil
}

// replayed returns the saved answer of a repeated command before any slow checks run.
func (a *App) replayed(w http.ResponseWriter, r *http.Request, o Object) (bool, error) {
	key, e := idempotencyKey(r)
	if e != nil {
		return false, e
	}
	_, sha, e := canonical(o)
	if e != nil {
		return false, e
	}
	saved, e := storedCommand(r.Context(), a.DB.Pool, r, key, sha)
	if saved == nil || e != nil {
		return false, e
	}
	writeCommand(w, saved)
	return true, nil
}

func writeCommand(w http.ResponseWriter, result *commandResult) {
	if n := integer(result.body, "revision", 0); n > 0 {
		w.Header().Set("ETag", fmt.Sprintf(`"%d"`, n))
	}
	writeJSON(w, result.status, result.body)
}

// command runs a state transition once per Idempotency-Key. The answer is stored in the
// same transaction as the change, so a lost response can be fetched by repeating it.
func (a *App) command(w http.ResponseWriter, r *http.Request, o Object, status int, fn func(pgx.Tx) (Object, error)) (any, error) {
	key, e := idempotencyKey(r)
	if e != nil {
		return nil, e
	}
	_, sha, e := canonical(o)
	if e != nil {
		return nil, e
	}
	ctx := r.Context()
	var result *commandResult
	e = a.DB.Tx(ctx, func(tx pgx.Tx) error {
		if result, e = storedCommand(ctx, tx, r, key, sha); result != nil || e != nil {
			return e
		}
		value, e := fn(tx)
		if e != nil {
			return e
		}
		result = &commandResult{status, value}
		_, e = tx.Exec(ctx, `INSERT INTO api_idempotency(actor,key,method,path,body_sha256,status,response,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,now()+interval '24 hours')
			ON CONFLICT(actor,key) DO UPDATE SET method=excluded.method,path=excluded.path,body_sha256=excluded.body_sha256,status=excluded.status,response=excluded.response,expires_at=excluded.expires_at`,
			actor(ctx).ID, key, r.Method, r.URL.Path, sha, status, encode(value))
		return e
	})
	if e != nil {
		return nil, e
	}
	writeCommand(w, result)
	return nil, nil
}

func matchRevision(r *http.Request, revision int) error {
	if r.Header.Get("If-Match") != fmt.Sprintf(`"%d"`, revision) {
		return &APIError{412, "REVISION_MISMATCH", "Загрузите актуальную редакцию и повторите", Object{"revision": revision}}
	}
	return nil
}

func queryRevision(r *http.Request) (int, error) {
	raw := r.URL.Query().Get("revision")
	if raw == "" {
		return 0, nil
	}
	var n int
	if _, e := fmt.Sscanf(raw, "%d", &n); e != nil || n < 1 || fmt.Sprint(n) != raw {
		return 0, invalidAt("/revision", "REVISION", "revision должен быть положительным целым числом")
	}
	return n, nil
}

// records reads JSON rows without the v1 conversion of revision to a string.
func records(ctx context.Context, q Queryer, sql string, args ...any) ([]Object, error) {
	rows, e := q.Query(ctx, sql, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Object{}
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		out = append(out, obj(b))
	}
	return out, rows.Err()
}

func record(ctx context.Context, q Queryer, sql string, args ...any) (Object, error) {
	rows, e := records(ctx, q, sql, args...)
	if e != nil {
		return nil, e
	}
	if len(rows) == 0 {
		return nil, notFound()
	}
	return rows[0], nil
}

// memberRole re-reads the role inside a transaction or a background task.
func memberRole(ctx context.Context, q Queryer, project, user string) (string, error) {
	var role string
	e := q.QueryRow(ctx, "SELECT role FROM project_members WHERE project_id=$1 AND user_id=$2", project, user).Scan(&role)
	if errors.Is(e, pgx.ErrNoRows) {
		return "", nil
	}
	return role, e
}

func auditAccount(ctx context.Context, tx pgx.Tx, user, action string) error {
	_, e := tx.Exec(ctx, "INSERT INTO audit_log(id,actor,action,resource_id) VALUES($1,$2,$3,$4)", ID(), user, action, user)
	return e
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func missing(want, have []string) []string {
	out := []string{}
	for _, item := range want {
		if !contains(have, item) {
			out = append(out, item)
		}
	}
	return out
}

func objects(v any) []Object {
	if rows, ok := v.([]Object); ok {
		return rows
	}
	rows, _ := v.([]any)
	out := make([]Object, 0, len(rows))
	for _, raw := range rows {
		o, _ := raw.(map[string]any)
		out = append(out, o)
	}
	return out
}

func roleError(e error) error {
	if e != nil {
		return e
	}
	return fail(403, "FORBIDDEN", "Недостаточная роль")
}

// requireRole repeats the access check inside the transaction that changes data.
func requireRole(ctx context.Context, q Queryer, project, user string, roles ...string) error {
	role, e := memberRole(ctx, q, project, user)
	if e != nil {
		return e
	}
	if role == "" {
		return notFound()
	}
	if !contains(roles, role) {
		return roleError(nil)
	}
	return nil
}
