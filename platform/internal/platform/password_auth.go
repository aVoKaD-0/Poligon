package platform

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"
)

const (
	passwordIssuer = "platform-password"
	digestVersion  = 1
	saltSize       = 16
	passwordSize   = 32
	digestSize     = 1 + saltSize + passwordSize
)

var usernamePattern = regexp.MustCompile("^[a-z0-9][a-z0-9_.-]{2,31}$")

type authAttempts struct{ login, register int }

// Password hashing uses a separate limit from ordinary authenticated requests.
type authGate struct {
	mu       sync.Mutex
	until    time.Time
	attempts map[string]authAttempts
	active   int
}

func (g *authGate) enter(ip string, register bool, now time.Time) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.active >= 2 {
		return 1
	}
	if !now.Before(g.until) {
		g.until = now.Add(time.Minute)
		g.attempts = make(map[string]authAttempts)
	}
	count, known := g.attempts[ip]
	if (!known && len(g.attempts) >= 4096) ||
		(register && count.register >= 20) || (!register && count.login >= 60) {
		return int(g.until.Sub(now)/time.Second) + 1
	}
	if register {
		count.register++
	} else {
		count.login++
	}
	g.attempts[ip] = count
	g.active++
	return 0
}

func (g *authGate) leave() {
	g.mu.Lock()
	g.active--
	g.mu.Unlock()
}

func (a *App) authClient(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "unknown"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	ip = ip.Unmap()
	if a.Config.TrustAuthProxy && ip.IsLoopback() {
		if forwarded, err := netip.ParseAddr(r.Header.Get("X-Real-IP")); err == nil {
			ip = forwarded.Unmap()
		}
	}
	if ip.Is6() {
		return netip.PrefixFrom(ip.WithZone(""), 64).Masked().String()
	}
	return ip.String()
}

func passwordHash(password string, salt []byte) []byte {
	// Keep these Argon2id parameters fixed for digest version 1.
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, passwordSize)
}

func newPasswordDigest(password string) []byte {
	digest := make([]byte, digestSize)
	digest[0] = digestVersion
	salt := digest[1 : 1+saltSize]
	_, _ = rand.Read(salt)
	copy(digest[1+saltSize:], passwordHash(password, salt))
	return digest
}

func matchesPassword(password string, digest []byte) bool {
	valid := len(digest) == digestSize && digest[0] == digestVersion
	if !valid {
		// Unknown login still has the same password hashing cost as a wrong password.
		digest = make([]byte, digestSize)
	}
	actual := passwordHash(password, digest[1:1+saltSize])
	return subtle.ConstantTimeCompare(digest[1+saltSize:], actual) == 1 && valid
}

func (a *App) accountBody(w http.ResponseWriter, r *http.Request, allowed, required []string) (Object, error) {
	if a.Config.AuthMode != "password" {
		return nil, notFound()
	}
	if r.Header.Get("Origin") != a.Config.Origin {
		return nil, fail(403, "CSRF_REJECTED", "Недопустимый Origin")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	value, err := body(w, r)
	if err != nil {
		return nil, err
	}
	return value, requireFields(value, allowed, required...)
}

func validatePassword(password string) error {
	if length := utf8.RuneCountInString(password); length < 15 || length > 128 {
		return invalid("Пароль должен содержать от 15 до 128 символов")
	}
	return nil
}

func accountNickname(value Object) (string, error) {
	nick := strings.TrimSpace(str(value, "nickname"))
	if nick == "" || utf8.RuneCountInString(nick) > 80 || strings.ContainsFunc(nick, unicode.IsControl) {
		return "", invalid("Ник должен содержать от 1 до 80 символов без управляющих символов")
	}
	return nick, nil
}

func invalidCredentials() error {
	return fail(401, "INVALID_CREDENTIALS", "Неверные данные для входа")
}

func (a *App) passwordLogin(w http.ResponseWriter, r *http.Request) (any, error) {
	value, err := a.accountBody(w, r, []string{"email", "phone", "username", "password"}, []string{"password"})
	if err != nil {
		return nil, err
	}
	fields := "SELECT id::text,name,password_digest,auth_revision,totp_enabled_at IS NOT NULL FROM users WHERE issuer=$1 AND "
	var key, query string
	if _, legacy := value["username"]; legacy {
		if value["email"] != nil || value["phone"] != nil {
			return nil, invalid("Укажите только один идентификатор")
		}
		// The old login works until the account gets its first verified contact.
		key = strings.ToLower(strings.TrimSpace(str(value, "username")))
		if !usernamePattern.MatchString(key) {
			return nil, invalid("Некорректный прежний логин")
		}
		query = fields + "subject=$2 AND email IS NULL AND phone IS NULL"
	} else {
		c, err := accountContact(value)
		if err != nil {
			return nil, err
		}
		key, query = c.value, fields+c.column+"=$2"
	}
	password := str(value, "password")
	if err = validatePassword(password); err != nil {
		return nil, err
	}
	if retry := a.passwordGate.enter(a.authClient(r), false, time.Now()); retry > 0 {
		return nil, authRateLimit(w, retry)
	}
	defer a.passwordGate.leave()

	ctx := r.Context()
	var id, name string
	var revision int64
	var digest []byte
	var factor bool
	err = a.DB.Pool.QueryRow(ctx, query, passwordIssuer, key).Scan(&id, &name, &digest, &revision, &factor)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if !matchesPassword(password, digest) {
		return nil, invalidCredentials()
	}

	var session, csrf string
	var challenge Object
	err = a.DB.Tx(ctx, func(tx pgx.Tx) error {
		if err := lockAccount(ctx, tx, id, revision); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT totp_enabled_at IS NOT NULL FROM users WHERE id=$1", id).Scan(&factor); err != nil {
			return err
		}
		if factor {
			challenge, err = startSecondFactor(ctx, tx, id, revision)
			return err
		}
		session, csrf, err = insertSession(ctx, tx, id, sessionInfo{device: deviceName(r)})
		return err
	})
	if err != nil {
		return nil, err
	}
	if challenge != nil {
		writeJSON(w, http.StatusAccepted, challenge)
		return nil, nil
	}
	a.writeSessionCookies(w, session, csrf)
	return Object{"id": id, "name": name}, nil
}

func lockAccount(ctx context.Context, tx pgx.Tx, user string, revision int64) error {
	var active bool
	err := tx.QueryRow(ctx, "SELECT true FROM users WHERE id=$1 AND issuer=$2 AND auth_revision=$3 FOR UPDATE", user, passwordIssuer, revision).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalidCredentials()
	}
	return err
}

func authRateLimit(w http.ResponseWriter, retry int) error {
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	return fail(429, "AUTH_RATE_LIMITED", "Слишком много попыток. Попробуйте позже")
}
