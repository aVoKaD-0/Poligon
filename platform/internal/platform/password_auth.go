package platform

import (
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

type passwordInput struct {
	username, password, name string
}

func (a *App) passwordInput(w http.ResponseWriter, r *http.Request, register bool) (passwordInput, error) {
	if a.Config.AuthMode != "password" {
		return passwordInput{}, notFound()
	}
	if r.Header.Get("Origin") != a.Config.Origin {
		return passwordInput{}, fail(403, "CSRF_REJECTED", "Недопустимый Origin")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	value, err := body(w, r)
	if err != nil {
		return passwordInput{}, err
	}
	fields := []string{"username", "password"}
	if register {
		fields = append(fields, "name")
	}
	if err = requireFields(value, fields, "username", "password"); err != nil {
		return passwordInput{}, err
	}
	input := passwordInput{
		username: strings.ToLower(strings.TrimSpace(str(value, "username"))),
		password: str(value, "password"),
	}
	if !usernamePattern.MatchString(input.username) {
		return passwordInput{}, invalid("Логин: от 3 до 32 символов, латинские буквы, цифры, точка, дефис или подчёркивание")
	}
	length := utf8.RuneCountInString(input.password)
	if length < 15 || length > 128 {
		return passwordInput{}, invalid("Пароль должен содержать от 15 до 128 символов")
	}
	if register {
		input.name = input.username
		if raw, present := value["name"]; present {
			name, ok := raw.(string)
			name = strings.TrimSpace(name)
			if !ok || name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsFunc(name, unicode.IsControl) {
				return passwordInput{}, invalid("Имя должно содержать от 1 до 80 символов без управляющих символов")
			}
			input.name = name
		}
	}
	return input, nil
}

func (a *App) passwordRegister(w http.ResponseWriter, r *http.Request) (any, error) {
	input, err := a.passwordInput(w, r, true)
	if err != nil {
		return nil, err
	}
	if retry := a.passwordGate.enter(a.authClient(r), true, time.Now()); retry > 0 {
		return nil, authRateLimit(w, retry)
	}
	defer a.passwordGate.leave()
	digest := newPasswordDigest(input.password)

	ctx := r.Context()
	tx, err := a.DB.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, "INSERT INTO users (id,issuer,subject,name,password_digest) VALUES ($1,$2,$3,$4,$5) "+
		"ON CONFLICT (issuer,subject) DO NOTHING RETURNING id::text",
		ID(), passwordIssuer, input.username, input.name, digest).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fail(409, "USERNAME_UNAVAILABLE", "Логин уже занят")
	}
	if err != nil {
		return nil, err
	}
	session, csrf, err := insertSession(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	a.writeSessionCookies(w, session, csrf)
	writeJSON(w, http.StatusCreated, Object{"id": id, "name": input.name})
	return nil, nil
}

func (a *App) passwordLogin(w http.ResponseWriter, r *http.Request) (any, error) {
	input, err := a.passwordInput(w, r, false)
	if err != nil {
		return nil, err
	}
	if retry := a.passwordGate.enter(a.authClient(r), false, time.Now()); retry > 0 {
		return nil, authRateLimit(w, retry)
	}
	defer a.passwordGate.leave()

	ctx := r.Context()
	var id, name string
	var digest []byte
	err = a.DB.Pool.QueryRow(ctx, "SELECT id::text,name,password_digest FROM users WHERE issuer=$1 AND subject=$2",
		passwordIssuer, input.username).Scan(&id, &name, &digest)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if !matchesPassword(input.password, digest) {
		return nil, fail(401, "INVALID_CREDENTIALS", "Неверный логин или пароль")
	}
	if err := a.newSession(ctx, w, id); err != nil {
		return nil, err
	}
	return Object{"id": id, "name": name}, nil
}

func authRateLimit(w http.ResponseWriter, retry int) error {
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	return fail(429, "AUTH_RATE_LIMITED", "Слишком много попыток. Попробуйте позже")
}
