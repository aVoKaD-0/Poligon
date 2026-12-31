package platform

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	emailRegister = "register"
	emailReset    = "reset"
	emailBind     = "email"
	phoneBind     = "phone"
)

var emailCodePattern = regexp.MustCompile("^[0-9]{8}$")

type emailChallenge struct {
	id, purpose, email, user, nickname string // email holds a phone when channel is sms
	channel                            string
	revision                           int64
	passwordDigest                     []byte
}

func (a *App) emailProof(id, code string) []byte {
	proof := hmac.New(sha256.New, a.Config.MasterKey)
	_, _ = proof.Write([]byte("account-email:v1:" + id + ":" + code))
	return proof.Sum(nil)
}

func (a *App) issueEmailCode(w http.ResponseWriter, r *http.Request, ch emailChallenge, deliver bool) (any, error) {
	if ch.channel == "" {
		ch.channel = "email"
	}
	if ch.channel == "sms" {
		if err := a.Config.Features.need(a.Config.Features.Accounts, "вход по телефону"); err != nil {
			return nil, err
		}
		if !a.smsConfigured() {
			return nil, fail(503, "SMS_UNAVAILABLE", "Отправка SMS не настроена")
		}
		if err := a.smsBudget(r.Context(), false); err != nil {
			return nil, err
		}
	} else if !a.mailConfigured() {
		return nil, fail(503, "EMAIL_UNAVAILABLE", "Отправка почты не настроена")
	}
	if a.activeAccountEmails.Add(1) > 8 {
		a.activeAccountEmails.Add(-1)
		return nil, authRateLimit(w, 1)
	}
	sending := false
	defer func() {
		if !sending {
			a.activeAccountEmails.Add(-1)
		}
	}()
	ch.id = ID()
	number, err := rand.Int(rand.Reader, big.NewInt(100000000))
	if err != nil {
		return nil, err
	}
	code := fmt.Sprintf("%08d", number.Int64())
	tag, err := a.DB.Pool.Exec(r.Context(), `
		INSERT INTO account_email_challenges (id,purpose,email,user_id,auth_revision,nickname,password_digest,proof,channel)
		VALUES ($1,$2,$3,NULLIF($4,'')::uuid,$5,$6,$7,$8,$9)
		ON CONFLICT (purpose,email) DO UPDATE
		SET id=EXCLUDED.id,user_id=EXCLUDED.user_id,auth_revision=EXCLUDED.auth_revision,nickname=EXCLUDED.nickname,
		    password_digest=EXCLUDED.password_digest,proof=EXCLUDED.proof,attempts=0,consumed=false,
		    issued_at=EXCLUDED.issued_at,expires_at=EXCLUDED.expires_at,
		    sends=CASE WHEN account_email_challenges.window_start <= now()-interval '1 hour' THEN 1 ELSE account_email_challenges.sends+1 END,
		    window_start=CASE WHEN account_email_challenges.window_start <= now()-interval '1 hour' THEN now() ELSE account_email_challenges.window_start END
		WHERE account_email_challenges.issued_at <= now()-interval '1 minute'
		  AND (account_email_challenges.sends < 5 OR account_email_challenges.window_start <= now()-interval '1 hour')`,
		ch.id, ch.purpose, ch.email, ch.user, ch.revision, ch.nickname, ch.passwordDigest, a.emailProof(ch.id, code), ch.channel)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		var retry int
		err := a.DB.Pool.QueryRow(r.Context(), `
			SELECT greatest(1, ceil(extract(epoch FROM (
				greatest(issued_at+interval '1 minute', CASE WHEN sends>=5 THEN window_start+interval '1 hour' ELSE issued_at END) - now()
			))))::int FROM account_email_challenges WHERE purpose=$1 AND email=$2`,
			ch.purpose, ch.email).Scan(&retry)
		if err != nil {
			return nil, err
		}
		return nil, authRateLimit(w, retry)
	}
	if deliver {
		message := "Код Полигона: " + code + "\r\n\r\nКод действует 10 минут. Если вы его не запрашивали, проигнорируйте письмо."
		const subject = "Poligon verification code"
		if ch.channel == "sms" {
			if err := a.smsBudget(r.Context(), true); err != nil {
				return nil, err
			}
			text := "Полигон: код " + code + ". Никому его не сообщайте."
			sending = true
			deliverSMS := func(ctx context.Context) {
				defer a.activeAccountEmails.Add(-1)
				if a.sendSMS(ctx, ch.id, ch.email, text) != nil {
					slog.Warn("account SMS delivery failed", "purpose", ch.purpose)
				}
			}
			if a.sendAccountSMS != nil {
				deliverSMS(r.Context())
			} else {
				go deliverSMS(context.Background())
			}
		} else if a.sendAccountEmail != nil {
			if a.sendAccountEmail(r.Context(), ch.email, subject, message) != nil {
				slog.Warn("account email delivery failed", "purpose", ch.purpose)
			}
		} else {
			// SMTP latency must not distinguish known email addresses from unknown ones.
			sending = true
			go func() {
				defer a.activeAccountEmails.Add(-1)
				if a.Config.accountSMTP.send(context.Background(), ch.email, subject, message) != nil {
					slog.Warn("account email delivery failed", "purpose", ch.purpose)
				}
			}()
		}
	}
	writeJSON(w, http.StatusAccepted, Object{"challenge_id": ch.id, "expires_in": 600, "resend_after": 60})
	return nil, nil
}

func badEmailCode() error {
	return fail(422, "INVALID_EMAIL_CODE", "Код неверный, истёк или уже использован")
}

func (a *App) confirmEmailCode(ctx context.Context, value Object, purpose, user string, apply func(pgx.Tx, emailChallenge) error) error {
	id, code := str(value, "challenge_id"), str(value, "code")
	if !validID(id) || !emailCodePattern.MatchString(code) {
		return badEmailCode()
	}
	var rejected bool
	err := a.DB.Tx(ctx, func(tx pgx.Tx) error {
		ch := emailChallenge{id: id, purpose: purpose}
		var expected []byte
		err := tx.QueryRow(ctx, `
			SELECT email,channel,coalesce(user_id::text,''),auth_revision,coalesce(nickname,''),password_digest,proof
			FROM account_email_challenges
			WHERE id=$1 AND purpose=$2 AND expires_at>now() AND attempts<5 AND NOT consumed FOR UPDATE`,
			id, purpose).Scan(&ch.email, &ch.channel, &ch.user, &ch.revision, &ch.nickname, &ch.passwordDigest, &expected)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && user != "" && user != ch.user) {
			rejected = true
			return nil
		}
		if err != nil {
			return err
		}
		if !hmac.Equal(expected, a.emailProof(id, code)) {
			rejected = true
			_, err = tx.Exec(ctx, "UPDATE account_email_challenges SET attempts=attempts+1 WHERE id=$1", id)
			return err
		}
		if err = apply(tx, ch); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE account_email_challenges SET consumed=true,password_digest=NULL,nickname=NULL WHERE id=$1", id)
		return err
	})
	if err == nil && rejected {
		return badEmailCode()
	}
	return err
}

func (a *App) passwordRegister(w http.ResponseWriter, r *http.Request) (any, error) {
	value, err := a.accountBody(w, r, []string{"email", "phone", "nickname", "password"}, []string{"nickname", "password"})
	if err != nil {
		return nil, err
	}
	to, err := accountContact(value)
	if err != nil {
		return nil, err
	}
	nickname, err := accountNickname(value)
	if err != nil {
		return nil, err
	}
	password := str(value, "password")
	if err = validatePassword(password); err != nil {
		return nil, err
	}
	if retry := a.passwordGate.enter(a.authClient(r), true, time.Now()); retry > 0 {
		return nil, authRateLimit(w, retry)
	}
	defer a.passwordGate.leave()
	taken, err := a.contactTaken(r.Context(), to)
	if err != nil {
		return nil, err
	}
	digest := newPasswordDigest(password)
	ch := emailChallenge{purpose: emailRegister, email: to.value, channel: to.channel}
	if !taken {
		ch.nickname, ch.passwordDigest = nickname, digest
	}
	return a.issueEmailCode(w, r, ch, !taken)
}

func (a *App) verifyRegistration(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"challenge_id", "code"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	id := ID()
	var name, session, csrf string
	err = a.confirmEmailCode(ctx, value, emailRegister, "", func(tx pgx.Tx, ch emailChallenge) error {
		if ch.passwordDigest == nil {
			return badEmailCode()
		}
		column := contactColumn(ch.channel)
		tag, err := tx.Exec(ctx, `
			INSERT INTO users (id,issuer,subject,name,password_digest,`+column+`,`+column+`_verified_at)
			VALUES ($1,$2,$3,$4,$5,$6,now()) ON CONFLICT (`+column+`) DO NOTHING`,
			id, passwordIssuer, id, ch.nickname, ch.passwordDigest, ch.email)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return badEmailCode()
		}
		name = ch.nickname
		session, csrf, err = insertSession(ctx, tx, id, sessionInfo{device: deviceName(r)})
		return err
	})
	if err != nil {
		return nil, err
	}
	a.writeSessionCookies(w, session, csrf)
	writeJSON(w, http.StatusCreated, Object{"id": id, "name": name})
	return nil, nil
}

func (a *App) requestPasswordReset(w http.ResponseWriter, r *http.Request) (any, error) {
	value, err := a.accountBody(w, r, []string{"email", "phone"}, nil)
	if err != nil {
		return nil, err
	}
	to, err := accountContact(value)
	if err != nil {
		return nil, err
	}
	if retry := a.passwordGate.enter(a.authClient(r), true, time.Now()); retry > 0 {
		return nil, authRateLimit(w, retry)
	}
	defer a.passwordGate.leave()
	ch := emailChallenge{purpose: emailReset, email: to.value, channel: to.channel}
	err = a.DB.Pool.QueryRow(r.Context(), "SELECT id::text,auth_revision FROM users WHERE "+to.column+"=$1", to.value).Scan(&ch.user, &ch.revision)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	return a.issueEmailCode(w, r, ch, ch.user != "")
}

func (a *App) resetPassword(w http.ResponseWriter, r *http.Request) (any, error) {
	fields := []string{"challenge_id", "code", "new_password"}
	value, err := a.accountBody(w, r, fields, fields)
	if err != nil {
		return nil, err
	}
	password := str(value, "new_password")
	if err = validatePassword(password); err != nil {
		return nil, err
	}
	if retry := a.passwordGate.enter(a.authClient(r), true, time.Now()); retry > 0 {
		return nil, authRateLimit(w, retry)
	}
	defer a.passwordGate.leave()
	ctx := r.Context()
	err = a.confirmEmailCode(ctx, value, emailReset, "", func(tx pgx.Tx, ch emailChallenge) error {
		if ch.user == "" {
			return badEmailCode()
		}
		// The revision invalidates a reset issued before another credential update.
		tag, err := tx.Exec(ctx, "UPDATE users SET password_digest=$4,auth_revision=auth_revision+1 WHERE id=$1 AND "+contactColumn(ch.channel)+"=$2 AND auth_revision=$3",
			ch.user, ch.email, ch.revision, newPasswordDigest(password))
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

func contactColumn(channel string) string {
	if channel == "sms" {
		return "phone"
	}
	return "email"
}

func (a *App) mailConfigured() bool {
	return a.sendAccountEmail != nil || a.Config.accountSMTP.addr != ""
}
