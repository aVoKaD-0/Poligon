package platform

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

type accountHarness struct {
	*v2Fixture
	codes map[string]string
}

var digits = regexp.MustCompile(`\d{8}`)

func newAccounts(t *testing.T) *accountHarness {
	t.Helper()
	h := &accountHarness{codes: map[string]string{}}
	keep := func(_ context.Context, to string, text string) error {
		if code := digits.FindString(text); code != "" {
			h.codes[to] = code
		} else {
			h.codes[to] = text
		}
		return nil
	}
	a := &App{DB: integrationDB(t), Config: Config{Env: "local", AuthMode: "password", Origin: "http://platform.test", MasterKey: make([]byte, 32), SMSDailyLimit: 3, Features: Features{true, true, true, true, true}},
		sendAccountSMS:   keep,
		sendAccountEmail: func(ctx context.Context, to, _, body string) error { return keep(ctx, to, body) }}
	h.v2Fixture = &v2Fixture{fixture: &fixture{a: a, http: a.Handler()}}
	return h
}

// public calls an operation without a session; a session from the answer is adopted.
func (h *accountHarness) public(t *testing.T, path string, o Object, want int) Object {
	t.Helper()
	w := h.request("POST", "/api/v1/auth/"+path, o, nil)
	if w.Code != want {
		t.Fatalf("%s: HTTP %d, want %d: %s", path, w.Code, want, w.Body)
	}
	checkResponse(t, "POST", "/api/v1/auth/"+path, w)
	if cookies := w.Result().Cookies(); w.Code < 300 && len(cookies) > 0 {
		h.adopt(cookies)
	}
	return obj(w.Body.Bytes())
}
func (h *accountHarness) adopt(cookies []*http.Cookie) {
	h.cookies = cookies
	for _, c := range cookies {
		if c.Name == "poligon_csrf" {
			h.csrf = c.Value
		}
	}
}
func (h *accountHarness) clone() *accountHarness {
	fixture := *h.fixture
	return &accountHarness{&v2Fixture{&fixture, h.remote, ""}, h.codes}
}
func (h *accountHarness) register(t *testing.T, field, contact string) {
	t.Helper()
	challenge := h.public(t, "register", Object{field: contact, "password": "correct horse battery", "nickname": strings.NewReplacer("+", "u", "@", "-", ".", "-").Replace(contact)}, 202)
	h.public(t, "register/verify", Object{"challenge_id": challenge["challenge_id"], "code": h.codes[contact]}, 201)
}

func TestPhoneAccountSecondFactorAndDevices(t *testing.T) {
	h := newAccounts(t)
	const phone, password = "+79990000001", "correct horse battery"
	h.register(t, "phone", phone)
	profile := h.do(t, "GET", "/api/v1/me", nil, 0, 200)
	if str(profile, "phone") != phone || profile["phone_verified"] != true || profile["mfa_enabled"] != false {
		t.Fatalf("profile: %v", profile)
	}
	second := h.clone()
	second.public(t, "login", Object{"phone": phone, "password": password}, 200)

	setup := h.do(t, "POST", "/api/v1/me/mfa/totp/setup", Object{"current_password": password}, 0, 200)
	uri, e := url.Parse(str(setup, "otpauth_uri"))
	if e != nil {
		t.Fatal(e)
	}
	secret, e := base32Plain.DecodeString(uri.Query().Get("secret"))
	if e != nil {
		t.Fatal(e)
	}
	code := func(shift int64) string { return totpCode(secret, time.Now().Unix()/totpStep+shift) }
	h.do(t, "POST", "/api/v1/me/mfa/totp/confirm", Object{"setup_id": setup["setup_id"], "code": "000000"}, 0, 422)
	recovery := stringsOf(h.do(t, "POST", "/api/v1/me/mfa/totp/confirm", Object{"setup_id": setup["setup_id"], "code": code(-1)}, 0, 200)["recovery_codes"])
	requireStatus(t, second.request("GET", "/api/v1/me", nil, nil), 401) // password-only sessions end

	w := second.request("POST", "/api/v1/auth/login", Object{"phone": phone, "password": password}, nil)
	challenge := requireStatus(t, w, 202)
	checkResponse(t, "POST", "/api/v1/auth/login", w)
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("session before the second factor")
	}
	step := Object{"challenge_id": challenge["challenge_id"], "totp": code(0)}
	second.public(t, "mfa/verify", step, 200)
	second.public(t, "mfa/verify", step, 422) // a challenge and a code work once
	third := h.clone()
	challenge = third.public(t, "login", Object{"phone": phone, "password": password}, 202)
	third.public(t, "mfa/verify", Object{"challenge_id": challenge["challenge_id"], "totp": code(0)}, 422)
	third.public(t, "mfa/verify", Object{"challenge_id": challenge["challenge_id"], "recovery_code": strings.ToLower(recovery[0])}, 200)
	challenge = third.public(t, "login", Object{"phone": phone, "password": password}, 202)
	third.public(t, "mfa/verify", Object{"challenge_id": challenge["challenge_id"], "recovery_code": recovery[0]}, 422)

	// Sensitive actions need a recent factor in this very session.
	h.exec(t, "UPDATE web_sessions SET factor_verified_at=now()-interval '1 hour'")
	if errorCode(h.do(t, "POST", "/api/v1/me/phone", Object{"phone": "+79990000002", "current_password": password}, 0, 403)) != "REAUTH_REQUIRED" {
		t.Fatal("phone changed without a fresh factor")
	}
	devices := objects(h.do(t, "GET", "/api/v1/me/sessions", nil, 0, 200)["items"])
	if len(devices) != 3 {
		t.Fatal("devices", len(devices))
	}
	for _, device := range devices {
		if device["current"] == false {
			h.do(t, "DELETE", "/api/v1/me/sessions/"+str(device, "id"), nil, 0, 200)
			break
		}
	}
	h.do(t, "DELETE", "/api/v1/me/sessions/"+ID(), nil, 0, 404)
	h.do(t, "POST", "/api/v1/me/mfa/disable", Object{"current_password": password, "totp": code(1)}, 0, 200)
	if v := h.do(t, "GET", "/api/v1/me", nil, 0, 200); v["mfa_enabled"] != false {
		t.Fatal("factor is still enabled")
	}
	h.do(t, "POST", "/api/v1/me/sessions/revoke-all", Object{"current_password": password}, 0, 200)
	requireStatus(t, h.request("GET", "/api/v1/me", nil, nil), 401)
}

func TestPhoneChangeAndSMSLimit(t *testing.T) {
	h := newAccounts(t)
	h.register(t, "email", "owner@example.test")
	password := "correct horse battery"
	challenge := h.do(t, "POST", "/api/v1/me/phone", Object{"phone": "+79990000003", "current_password": password}, 0, 202)
	h.do(t, "POST", "/api/v1/me/phone/verify", Object{"challenge_id": challenge["challenge_id"], "code": "00000000"}, 0, 422)
	v := h.do(t, "POST", "/api/v1/me/phone/verify", Object{"challenge_id": challenge["challenge_id"], "code": h.codes["+79990000003"]}, 0, 200)
	if str(v, "phone") != "+79990000003" {
		t.Fatalf("profile: %v", v)
	}
	h.exec(t, "UPDATE sms_daily_usage SET sent=3")
	w := h.request("POST", "/api/v1/auth/register", Object{"phone": "+79990000004", "password": password, "nickname": "new-user"}, nil)
	if w.Code != 429 && w.Code != 503 {
		t.Fatal("daily SMS limit ignored", w.Code, w.Body)
	}
}

func TestInvitationJoinsOnlyTheAddressee(t *testing.T) {
	h := newAccounts(t)
	h.register(t, "email", "owner@example.test")
	p := str(requireStatus(t, h.request("POST", "/api/v1/projects", Object{"name": "Проект"}, nil), 201), "id")
	h.base = "/api/v1/projects/" + p
	key := ID()
	o := Object{"email": "guest@example.test", "role": "editor"}
	first := h.send(t, "POST", "/invitations", o, 0, 201, key)
	if again := h.send(t, "POST", "/invitations", o, 0, 201, key); again["id"] != first["id"] {
		t.Fatal("repeated invitation")
	}
	if _, e := h.a.DeliverMessages(context.Background()); e != nil {
		t.Fatal(e)
	}
	letter := h.codes["guest@example.test"]
	_, rest, ok := strings.Cut(letter, "#token=")
	if !ok {
		t.Fatal("letter:", letter)
	}
	secret := strings.Fields(rest)[0]
	h.do(t, "POST", "/api/v1/invitations/accept", Object{"token": secret}, 0, 403)
	guest := h.clone()
	guest.register(t, "email", "guest@example.test")
	guest.do(t, "POST", "/api/v1/invitations/accept", Object{"token": secret}, 0, 200)
	guest.do(t, "POST", "/api/v1/invitations/accept", Object{"token": secret}, 0, 422)
	guest.base = h.base
	guest.do(t, "GET", "/briefs", nil, 0, 200)
	guest.do(t, "POST", "/invitations", Object{"email": "x@example.test", "role": "viewer"}, 0, 403)
}
