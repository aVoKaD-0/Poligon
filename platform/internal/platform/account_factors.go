package platform

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	totpStep         = 30
	totpPurpose      = "poligon.totp.v1"
	recoveryCount    = 8
	factorFreshness  = 5 * time.Minute
	mfaFailureLimit  = 10
	secondFactorLife = 300
)

var base32Plain = base32.StdEncoding.WithPadding(base32.NoPadding)

// totpCode implements RFC 6238 with SHA-1, 30 second steps and six digits, the variant
// that all common authenticator applications support.
func totpCode(secret []byte, step int64) string {
	mac := hmac.New(sha1.New, secret)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1000000)
}

// matchTOTP allows one step of clock drift and rejects steps that were already used.
func matchTOTP(secret []byte, code string, last int64, now time.Time) (int64, bool) {
	current := now.Unix() / totpStep
	for _, step := range []int64{current, current - 1, current + 1} {
		if step > last && subtle.ConstantTimeCompare([]byte(totpCode(secret, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func (a *App) recoveryHash(user, code string) []byte {
	code = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
	mac := hmac.New(sha256.New, a.Config.MasterKey)
	_, _ = mac.Write([]byte("recovery:v1:" + user + ":" + code))
	return mac.Sum(nil)
}

func newRecoveryCode() string {
	raw := make([]byte, 10)
	_, _ = rand.Read(raw)
	s := base32Plain.EncodeToString(raw)
	return s[:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:]
}

func badFactor() error {
	return fail(422, "INVALID_SECOND_FACTOR", "Код второго фактора неверный, истёк или уже использован")
}

// spendFactor consumes a TOTP step or a recovery code. It returns false for a wrong code
// and records the failure; the caller must commit the transaction in both cases.
func (a *App) spendFactor(ctx context.Context, tx pgx.Tx, user, totp, recovery string) (bool, error) {
	var cipher []byte
	var last int64
	var locked bool
	err := tx.QueryRow(ctx, "SELECT totp_secret,totp_last_step,coalesce(mfa_locked_until>now(),false) FROM users WHERE id=$1 AND totp_enabled_at IS NOT NULL FOR UPDATE", user).Scan(&cipher, &last, &locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if locked {
		return false, fail(429, "AUTH_RATE_LIMITED", "Слишком много неверных кодов. Повторите через 15 минут")
	}
	ok := false
	if recovery != "" {
		tag, err := tx.Exec(ctx, "UPDATE recovery_codes SET used_at=now() WHERE user_id=$1 AND code_hash=$2 AND used_at IS NULL", user, a.recoveryHash(user, recovery))
		if err != nil {
			return false, err
		}
		ok = tag.RowsAffected() == 1
	} else {
		secret, err := unseal(a.Config.MasterKey, totpPurpose, cipher)
		if err != nil {
			return false, err
		}
		var step int64
		if step, ok = matchTOTP([]byte(secret), totp, last, time.Now()); ok {
			if _, err = tx.Exec(ctx, "UPDATE users SET totp_last_step=$2 WHERE id=$1", user, step); err != nil {
				return false, err
			}
		}
	}
	if ok {
		_, err = tx.Exec(ctx, "UPDATE users SET mfa_failures=0,mfa_locked_until=NULL WHERE id=$1", user)
	} else {
		_, err = tx.Exec(ctx, `UPDATE users SET mfa_failures=CASE WHEN mfa_failures+1>=$2 THEN 0 ELSE mfa_failures+1 END,
			mfa_locked_until=CASE WHEN mfa_failures+1>=$2 THEN now()+interval '15 minutes' END WHERE id=$1`, user, mfaFailureLimit)
	}
	return ok, err
}

// startSecondFactor replaces the session after a correct password when 2FA is enabled.
func startSecondFactor(ctx context.Context, tx pgx.Tx, user string, revision int64) (Object, error) {
	if _, err := tx.Exec(ctx, "DELETE FROM login_challenges WHERE user_id=$1 AND (consumed OR expires_at<now())", user); err != nil {
		return nil, err
	}
	id := ID()
	if _, err := tx.Exec(ctx, "INSERT INTO login_challenges(id,user_id,auth_revision,expires_at) VALUES($1,$2,$3,now()+$4*interval '1 second')", id, user, revision, secondFactorLife); err != nil {
		return nil, err
	}
	var recovery bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM recovery_codes WHERE user_id=$1 AND used_at IS NULL)", user).Scan(&recovery); err != nil {
		return nil, err
	}
	methods := []string{"totp"}
	if recovery {
		methods = append(methods, "recovery")
	}
	return Object{"challenge_id": id, "expires_in": secondFactorLife, "methods": methods}, nil
}

func (a *App) verifySecondFactor(w http.ResponseWriter, r *http.Request) (any, error) {
	value, err := a.accountBody(w, r, []string{"challenge_id", "totp", "recovery_code"}, []string{"challenge_id"})
	if err != nil {
		return nil, err
	}
	if err = validateContract(requestPointer("POST", "/api/v1/auth/mfa/verify"), value); err != nil {
		return nil, err
	}
	if !validID(str(value, "challenge_id")) {
		return nil, badFactor()
	}
	if retry := a.passwordGate.enter(a.authClient(r), false, time.Now()); retry > 0 {
		return nil, authRateLimit(w, retry)
	}
	defer a.passwordGate.leave()
	ctx := r.Context()
	id := str(value, "challenge_id")
	var user, name, session, csrf string
	accepted := false
	err = a.DB.Tx(ctx, func(tx pgx.Tx) error {
		var revision int64
		err := tx.QueryRow(ctx, "UPDATE login_challenges SET attempts=attempts+1 WHERE id=$1 AND NOT consumed AND attempts<5 AND expires_at>now() RETURNING user_id::text,auth_revision", id).Scan(&user, &revision)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err = lockAccount(ctx, tx, user, revision); err != nil {
			return err
		}
		if accepted, err = a.spendFactor(ctx, tx, user, str(value, "totp"), str(value, "recovery_code")); err != nil || !accepted {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE login_challenges SET consumed=true WHERE id=$1", id); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, "SELECT name FROM users WHERE id=$1", user).Scan(&name); err != nil {
			return err
		}
		if str(value, "recovery_code") != "" {
			if err = auditAccount(ctx, tx, user, "account.recovery_code_used"); err != nil {
				return err
			}
		}
		session, csrf, err = insertSession(ctx, tx, user, sessionInfo{device: deviceName(r), factor: true})
		return err
	})
	if err != nil {
		return nil, err
	}
	if !accepted {
		return nil, badFactor()
	}
	a.writeSessionCookies(w, session, csrf)
	return Object{"id": user, "name": name}, nil
}

func (a *App) setupTOTP(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"current_password"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	if err = a.Config.Features.need(a.Config.Features.Accounts, "второй фактор"); err != nil {
		return nil, err
	}
	if _, err = a.checkAccountPassword(w, r, str(value, "current_password")); err != nil {
		return nil, err
	}
	secret := make([]byte, 20)
	_, _ = rand.Read(secret)
	cipher, err := seal(a.Config.MasterKey, totpPurpose, string(secret))
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	user, id := actor(ctx).ID, ID()
	var label string
	err = a.DB.Tx(ctx, func(tx pgx.Tx) error {
		var enabled bool
		if err := tx.QueryRow(ctx, "SELECT totp_enabled_at IS NOT NULL,coalesce(email,phone,name) FROM users WHERE id=$1 FOR UPDATE", user).Scan(&enabled, &label); err != nil {
			return err
		}
		if enabled {
			return fail(409, "MFA_ALREADY_ENABLED", "Второй фактор уже включён. Сначала отключите его")
		}
		_, err := tx.Exec(ctx, "INSERT INTO totp_setups(id,user_id,secret,expires_at) VALUES($1,$2,$3,now()+interval '10 minutes') ON CONFLICT(user_id) DO UPDATE SET id=excluded.id,secret=excluded.secret,attempts=0,expires_at=excluded.expires_at", id, user, cipher)
		return err
	})
	if err != nil {
		return nil, err
	}
	uri := "otpauth://totp/" + url.PathEscape("Полигон:"+label) + "?" + url.Values{"secret": {base32Plain.EncodeToString(secret)}, "issuer": {"Полигон"}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}.Encode()
	return Object{"setup_id": id, "otpauth_uri": strings.ReplaceAll(uri, "+", "%20"), "expires_in": 600}, nil
}

func (a *App) confirmTOTP(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"setup_id", "code"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	if !validID(str(value, "setup_id")) {
		return nil, badFactor()
	}
	ctx := r.Context()
	user := actor(ctx).ID
	codes := []string{}
	err = a.DB.Tx(ctx, func(tx pgx.Tx) error {
		var cipher []byte
		err := tx.QueryRow(ctx, "UPDATE totp_setups SET attempts=attempts+1 WHERE id=$1 AND user_id=$2 AND attempts<5 AND expires_at>now() RETURNING secret", str(value, "setup_id"), user).Scan(&cipher)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		secret, err := unseal(a.Config.MasterKey, totpPurpose, cipher)
		if err != nil {
			return err
		}
		step, ok := matchTOTP([]byte(secret), str(value, "code"), 0, time.Now())
		if !ok {
			return nil
		}
		tag, err := tx.Exec(ctx, "UPDATE users SET totp_secret=$2,totp_enabled_at=now(),totp_last_step=$3,mfa_failures=0,mfa_locked_until=NULL WHERE id=$1 AND totp_enabled_at IS NULL", user, cipher, step)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if _, err = tx.Exec(ctx, "DELETE FROM totp_setups WHERE user_id=$1", user); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id=$1", user); err != nil {
			return err
		}
		for range recoveryCount {
			code := newRecoveryCode()
			if _, err = tx.Exec(ctx, "INSERT INTO recovery_codes(user_id,code_hash) VALUES($1,$2)", user, a.recoveryHash(user, code)); err != nil {
				return err
			}
			codes = append(codes, code)
		}
		// Other devices signed in with a password only and must pass the new factor.
		if _, err = tx.Exec(ctx, "DELETE FROM web_sessions WHERE user_id=$1 AND id<>$2", user, actor(ctx).SessionID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "UPDATE web_sessions SET factor_verified_at=now() WHERE id=$1", actor(ctx).SessionID); err != nil {
			return err
		}
		return auditAccount(ctx, tx, user, "account.mfa_enabled")
	})
	if err != nil {
		return nil, err
	}
	if len(codes) == 0 {
		return nil, badFactor()
	}
	return Object{"recovery_codes": codes}, nil
}

func (a *App) disableTOTP(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"current_password", "totp"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	revision, err := a.checkAccountPassword(w, r, str(value, "current_password"))
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	user := actor(ctx).ID
	accepted := false
	err = a.DB.Tx(ctx, func(tx pgx.Tx) error {
		if err := lockAccount(ctx, tx, user, revision); err != nil {
			return err
		}
		var liveKeys bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM project_members m JOIN deployments d ON d.project_id=m.project_id JOIN deployment_keys k ON k.deployment_id=d.id
			WHERE m.user_id=$1 AND m.role='owner' AND d.state='active' AND k.revoked_at IS NULL)`, user).Scan(&liveKeys); err != nil {
			return err
		}
		if liveKeys {
			return fail(409, "MFA_REQUIRED", "Второй фактор обязателен, пока у ваших проектов есть действующие ключи")
		}
		var err error
		if accepted, err = a.spendFactor(ctx, tx, user, str(value, "totp"), ""); err != nil || !accepted {
			return err
		}
		return dropSecondFactor(ctx, tx, user, "account.mfa_disabled")
	})
	if err != nil {
		return nil, err
	}
	if !accepted {
		return nil, badFactor()
	}
	return Object{"ok": true}, nil
}

func dropSecondFactor(ctx context.Context, tx pgx.Tx, user, action string) error {
	if _, err := tx.Exec(ctx, "UPDATE users SET totp_secret=NULL,totp_enabled_at=NULL,totp_last_step=0,mfa_failures=0,mfa_locked_until=NULL WHERE id=$1", user); err != nil {
		return err
	}
	for _, table := range []string{"recovery_codes", "totp_setups", "login_challenges"} {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE user_id=$1", user); err != nil {
			return err
		}
	}
	return auditAccount(ctx, tx, user, action)
}

// ResetSecondFactor is the operator procedure for a user who lost both the device and the
// recovery codes. The operator verifies the person first; all sessions are revoked.
func (a *App) ResetSecondFactor(ctx context.Context, user string) error {
	if !validID(user) {
		return errors.New("user must be a UUID")
	}
	return a.DB.Tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE users SET auth_revision=auth_revision+1 WHERE id=$1 AND totp_enabled_at IS NOT NULL", user)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errors.New("the account does not exist or has no second factor")
		}
		if err = deleteAccountSessions(ctx, tx, user); err != nil {
			return err
		}
		return dropSecondFactor(ctx, tx, user, "account.mfa_reset_by_operator")
	})
}

// recentFactor guards sensitive operations of accounts with 2FA.
func (a *App) recentFactor(ctx context.Context) error {
	var enabled, fresh bool
	err := a.DB.Pool.QueryRow(ctx, "SELECT u.totp_enabled_at IS NOT NULL,coalesce(s.factor_verified_at>now()-$3*interval '1 second',false) FROM users u JOIN web_sessions s ON s.user_id=u.id WHERE u.id=$1 AND s.id=$2", actor(ctx).ID, actor(ctx).SessionID, factorFreshness.Seconds()).Scan(&enabled, &fresh)
	if err != nil {
		return err
	}
	if enabled && !fresh {
		return fail(403, "REAUTH_REQUIRED", "Войдите ещё раз и подтвердите второй фактор")
	}
	return nil
}
