package platform

import (
	"context"
	"net/http"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

type sessionInfo struct {
	device string
	factor bool
}

// deviceName keeps a short printable description; the full User-Agent is not stored.
func deviceName(r *http.Request) string {
	agent := r.UserAgent()
	pick := func(names ...string) string {
		for _, name := range names {
			token, label, ok := strings.Cut(name, "=")
			if !ok {
				label = token
			}
			if strings.Contains(agent, token) {
				return label
			}
		}
		return ""
	}
	browser := pick("YaBrowser=Яндекс Браузер", "Edg=Edge", "OPR=Opera", "Firefox", "Chrome", "Safari")
	system := pick("iPhone", "iPad", "Android", "Windows", "Mac OS X=macOS", "Linux")
	name := strings.TrimSpace(strings.Join([]string{browser, system}, " "))
	if name == "" {
		name = strings.Map(func(c rune) rune {
			if unicode.IsControl(c) {
				return -1
			}
			return c
		}, strings.ToValidUTF8(agent, ""))
		if runes := []rune(strings.TrimSpace(name)); len(runes) > 60 {
			name = string(runes[:60])
		}
	}
	if strings.TrimSpace(name) == "" {
		return "Неизвестное устройство"
	}
	return strings.TrimSpace(name)
}

func (a *App) devices(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	items, e := records(ctx, a.DB.Pool, "SELECT jsonb_build_object('id',id,'current',id=$2,'created_at',created_at,'last_seen_at',last_seen_at,'device',device) FROM web_sessions WHERE user_id=$1 AND expires_at>now() ORDER BY last_seen_at DESC LIMIT 1000", actor(ctx).ID, actor(ctx).SessionID)
	return Object{"items": items}, e
}

func (a *App) revokeDevice(w http.ResponseWriter, r *http.Request) (any, error) {
	id, e := pk(r, "id")
	if e != nil {
		return nil, e
	}
	ctx := r.Context()
	_, e = a.command(w, r, Object{}, 200, func(tx pgx.Tx) (Object, error) {
		tag, e := tx.Exec(ctx, "DELETE FROM web_sessions WHERE id=$1 AND user_id=$2", id, actor(ctx).ID)
		if e != nil {
			return nil, e
		}
		if tag.RowsAffected() == 0 {
			return nil, notFound()
		}
		if id == actor(ctx).SessionID {
			a.clearSessionCookies(w)
		}
		return Object{"ok": true}, auditAccount(ctx, tx, actor(ctx).ID, "account.session_revoked")
	})
	return nil, e
}

func (a *App) revokeDevices(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"current_password"}
	value, e := a.accountBody(w, r, fields, fields)
	if e != nil {
		return nil, e
	}
	if _, e = a.checkAccountPassword(w, r, str(value, "current_password")); e != nil {
		return nil, e
	}
	ctx := r.Context()
	// The password must not reach the idempotency record, not even as a plain hash.
	_, e = a.command(w, r, Object{}, 200, func(tx pgx.Tx) (Object, error) {
		if e := deleteAccountSessions(ctx, tx, actor(ctx).ID); e != nil {
			return nil, e
		}
		a.clearSessionCookies(w)
		return Object{"ok": true}, auditAccount(ctx, tx, actor(ctx).ID, "account.sessions_revoked")
	})
	return nil, e
}

func touchSession(ctx context.Context, db sessionExecutor, id string) {
	_, _ = db.Exec(ctx, "UPDATE web_sessions SET last_seen_at=now() WHERE id=$1 AND last_seen_at<now()-interval '1 minute'", id)
}
