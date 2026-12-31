package platform

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (a *App) updateProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"nickname"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	nickname, err := accountNickname(value)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	if _, err := a.DB.Pool.Exec(ctx, "UPDATE users SET name=$2 WHERE id=$1", actor(ctx).ID, nickname); err != nil {
		return nil, err
	}
	return a.me(w, r)
}

func (a *App) checkAccountPassword(w http.ResponseWriter, r *http.Request, password string) (int64, error) {
	if err := validatePassword(password); err != nil {
		return 0, err
	}
	if retry := a.passwordGate.enter(a.authClient(r), false, time.Now()); retry > 0 {
		return 0, authRateLimit(w, retry)
	}
	defer a.passwordGate.leave()
	ctx := r.Context()
	var revision int64
	var digest []byte
	err := a.DB.Pool.QueryRow(ctx, "SELECT password_digest,auth_revision FROM users WHERE id=$1 AND issuer=$2",
		actor(ctx).ID, passwordIssuer).Scan(&digest, &revision)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	if !matchesPassword(password, digest) {
		return 0, invalidCredentials()
	}
	return revision, nil
}

func (a *App) requestProfileEmail(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"email", "current_password"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	if err := a.recentFactor(r.Context()); err != nil {
		return nil, err
	}
	email, err := accountEmail(str(value, "email"))
	if err != nil {
		return nil, err
	}
	revision, err := a.checkAccountPassword(w, r, str(value, "current_password"))
	if err != nil {
		return nil, err
	}
	var taken bool
	if err = a.DB.Pool.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM users WHERE email=$1)", email).Scan(&taken); err != nil {
		return nil, err
	}
	return a.issueEmailCode(w, r, emailChallenge{
		purpose: emailBind, email: email, user: actor(r.Context()).ID, revision: revision,
	}, !taken)
}

func (a *App) verifyProfileEmail(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"challenge_id", "code"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	err = a.confirmEmailCode(ctx, value, emailBind, actor(ctx).ID, func(tx pgx.Tx, ch emailChallenge) error {
		tag, err := tx.Exec(ctx, `
			UPDATE users SET email=$3,email_verified_at=now(),auth_revision=auth_revision+1
			WHERE id=$1 AND auth_revision=$2`, ch.user, ch.revision, ch.email)
		var constraint *pgconn.PgError
		if errors.As(err, &constraint) && constraint.Code == "23505" {
			return conflict("Этот адрес уже используется")
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return badEmailCode()
		}
		return deleteAccountSessions(ctx, tx, ch.user)
	})
	if err != nil {
		return nil, err
	}
	a.clearSessionCookies(w)
	return Object{"ok": true}, nil
}

func (a *App) requestProfilePhone(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"phone", "current_password"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	if err = a.Config.Features.need(a.Config.Features.Accounts, "вход по телефону"); err != nil {
		return nil, err
	}
	if err := a.recentFactor(r.Context()); err != nil {
		return nil, err
	}
	phone, err := accountPhone(str(value, "phone"))
	if err != nil {
		return nil, err
	}
	revision, err := a.checkAccountPassword(w, r, str(value, "current_password"))
	if err != nil {
		return nil, err
	}
	taken, err := a.contactTaken(r.Context(), contact{"phone", "sms", phone})
	if err != nil {
		return nil, err
	}
	return a.issueEmailCode(w, r, emailChallenge{
		purpose: phoneBind, email: phone, channel: "sms", user: actor(r.Context()).ID, revision: revision,
	}, !taken)
}

// verifyProfilePhone answers with the profile, so the current session stays valid while
// every other session of the account is revoked.
func (a *App) verifyProfilePhone(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"challenge_id", "code"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	err = a.confirmEmailCode(ctx, value, phoneBind, actor(ctx).ID, func(tx pgx.Tx, ch emailChallenge) error {
		tag, err := tx.Exec(ctx, `
			UPDATE users SET phone=$3,phone_verified_at=now(),auth_revision=auth_revision+1
			WHERE id=$1 AND auth_revision=$2`, ch.user, ch.revision, ch.email)
		var constraint *pgconn.PgError
		if errors.As(err, &constraint) && constraint.Code == "23505" {
			return conflict("Этот номер уже используется")
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return badEmailCode()
		}
		if _, err = tx.Exec(ctx, "DELETE FROM web_sessions WHERE user_id=$1 AND id<>$2", ch.user, actor(ctx).SessionID); err != nil {
			return err
		}
		return auditAccount(ctx, tx, ch.user, "account.phone_changed")
	})
	if err != nil {
		return nil, err
	}
	return a.me(w, r)
}

func (a *App) changePassword(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"current_password", "new_password"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	if err := a.recentFactor(r.Context()); err != nil {
		return nil, err
	}
	current, password := str(value, "current_password"), str(value, "new_password")
	if err = validatePassword(password); err != nil {
		return nil, err
	}
	if current == password {
		return nil, invalid("Новый пароль должен отличаться от текущего")
	}
	revision, err := a.checkAccountPassword(w, r, current)
	if err != nil {
		return nil, err
	}
	if retry := a.passwordGate.enter(a.authClient(r), false, time.Now()); retry > 0 {
		return nil, authRateLimit(w, retry)
	}
	digest := newPasswordDigest(password)
	a.passwordGate.leave()

	ctx := r.Context()
	user := actor(ctx).ID
	err = a.DB.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE users SET password_digest=$3,auth_revision=auth_revision+1 WHERE id=$1 AND auth_revision=$2",
			user, revision, digest)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return invalidCredentials()
		}
		return deleteAccountSessions(ctx, tx, user)
	})
	if err != nil {
		return nil, err
	}
	a.clearSessionCookies(w)
	return Object{"ok": true}, nil
}

func (a *App) deleteProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"current_password"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	if err := a.recentFactor(r.Context()); err != nil {
		return nil, err
	}
	revision, err := a.checkAccountPassword(w, r, str(value, "current_password"))
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	user := actor(ctx).ID
	err = a.DB.Tx(ctx, func(tx pgx.Tx) error {
		if err := lockAccount(ctx, tx, user, revision); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			SELECT p.id FROM projects p JOIN project_members m ON m.project_id=p.id
			WHERE m.user_id=$1 ORDER BY p.id FOR UPDATE OF p`, user); err != nil {
			return err
		}
		var needsOwner bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM project_members own WHERE own.user_id=$1 AND own.role='owner'
			AND EXISTS (SELECT 1 FROM project_members m WHERE m.project_id=own.project_id AND m.user_id<>$1)
			AND NOT EXISTS (SELECT 1 FROM project_members m WHERE m.project_id=own.project_id AND m.user_id<>$1 AND m.role='owner'))`,
			user).Scan(&needsOwner)
		if err != nil {
			return err
		}
		if needsOwner {
			return fail(409, "PROJECT_OWNER_REQUIRED", "Назначьте другого владельца в общих проектах перед удалением профиля")
		}
		if err := deleteAccountSessions(ctx, tx, user); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "DELETE FROM project_members WHERE user_id=$1", user); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "DELETE FROM users WHERE id=$1", user)
		return err
	})
	if err != nil {
		return nil, err
	}
	a.clearSessionCookies(w)
	return Object{"ok": true}, nil
}

func deleteAccountSessions(ctx context.Context, tx pgx.Tx, user string) error {
	_, err := tx.Exec(ctx, "DELETE FROM web_sessions WHERE user_id=$1", user)
	return err
}
