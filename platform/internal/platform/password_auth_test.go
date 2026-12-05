package platform

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/poligon/platform/migrations"
)

func TestPasswordAccountsConcurrentSessions(t *testing.T) {
	db := emptyIntegrationDB(t)
	ctx := context.Background()
	initial, err := os.ReadFile("../../migrations/001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, string(initial)); err != nil {
		t.Fatal(err)
	}

	legacy := &App{DB: db, Config: Config{Env: "local", Origin: "http://platform.test"}}
	legacyClient := &fixture{http: legacy.Handler()}
	legacyLogin := legacyClient.request("GET", "/api/v1/auth/login", nil, nil)
	if legacyLogin.Code != 302 {
		t.Fatalf("legacy login: %d", legacyLogin.Code)
	}
	legacyClient.cookies = legacyLogin.Result().Cookies()
	before := requireStatus(t, legacyClient.request("GET", "/api/v1/me", nil, nil), 200)

	for range 2 {
		if err = migrations.Apply(ctx, db.Pool); err != nil {
			t.Fatal("upgrade from schema 1:", err)
		}
	}
	after := requireStatus(t, legacyClient.request("GET", "/api/v1/me", nil, nil), 200)
	if after["id"] != before["id"] {
		t.Fatal("migration did not preserve the old account")
	}

	app := &App{DB: db, Config: Config{Env: "local", AuthMode: "password"}}
	server := httptest.NewUnstartedServer(app.Handler())
	app.Config.Origin = "https://" + server.Listener.Addr().String()
	server.StartTLS()
	t.Cleanup(server.Close)

	legacyClient.http = app.Handler()
	requireStatus(t, legacyClient.request("GET", "/api/v1/auth/login", nil, nil), 405)
	requireStatus(t, legacyClient.request("GET", "/api/v1/me", nil, nil), 401)

	browser := func() *http.Client {
		client := *server.Client()
		client.Jar, _ = cookiejar.New(nil)
		return &client
	}
	request := func(t *testing.T, client *http.Client, method, path string, input Object, headers map[string]string, status int) Object {
		t.Helper()
		var payload []byte
		if input != nil {
			payload = encode(input)
		}
		req, err := http.NewRequest(method, server.URL+path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		if input != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", server.URL)
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if method == "POST" && (path == "/api/v1/auth/register" || path == "/api/v1/auth/login") &&
			(resp.StatusCode == 200 || resp.StatusCode == 201) {
			cookies := resp.Cookies()
			if len(cookies) != 2 {
				t.Fatalf("expected two fresh cookies, got %d", len(cookies))
			}
			for _, cookie := range cookies {
				if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
					t.Fatalf("unsafe cookie flags: %s", cookie.Name)
				}
			}
		}
		rec := httptest.NewRecorder()
		if _, err = rec.Body.ReadFrom(resp.Body); err != nil {
			t.Fatal(err)
		}
		rec.Code = resp.StatusCode
		return requireStatus(t, rec, status)
	}

	const register = "/api/v1/auth/register"
	const login = "/api/v1/auth/login"
	const me = "/api/v1/me"
	alice, anotherDevice, bob := browser(), browser(), browser()
	alicePassword := Object{"username": "ALICE", "password": "alice testing passphrase"}
	bobPassword := Object{"username": "bob", "password": "bob testing passphrase"}
	request(t, alice, "POST", register, alicePassword, map[string]string{"Origin": "https://other.invalid"}, 403)
	request(t, alice, "POST", register, Object{"username": "alice", "password": "short"}, nil, 422)
	aliceAccount := request(t, alice, "POST", register, Object{
		"username": "Alice", "password": alicePassword["password"], "name": "Алиса",
	}, nil, 201)
	bobAccount := request(t, bob, "POST", register, bobPassword, nil, 201)
	if aliceAccount["id"] == bobAccount["id"] || aliceAccount["name"] != "Алиса" {
		t.Fatal("accounts must have distinct IDs and retain their names")
	}
	request(t, browser(), "POST", register, alicePassword, nil, 409)
	request(t, browser(), "POST", login, Object{"username": "missing", "password": alicePassword["password"]}, nil, 401)
	request(t, browser(), "POST", login, Object{"username": "alice", "password": bobPassword["password"]}, nil, 401)
	if got := request(t, anotherDevice, "POST", login, alicePassword, nil, 200); got["id"] != aliceAccount["id"] {
		t.Fatal("a second device must use the existing account")
	}

	aliceProfile := request(t, alice, "GET", me, nil, nil, 200)
	deviceProfile := request(t, anotherDevice, "GET", me, nil, nil, 200)
	bobProfile := request(t, bob, "GET", me, nil, nil, 200)
	aliceCSRF := str(aliceProfile, "csrf_token")
	if aliceCSRF == str(deviceProfile, "csrf_token") || aliceCSRF == str(bobProfile, "csrf_token") {
		t.Fatal("sessions must have different CSRF tokens")
	}
	project := request(t, alice, "POST", "/api/v1/projects", Object{"name": "Alice project"}, map[string]string{"X-CSRF-Token": aliceCSRF}, 201)
	projectPath := "/api/v1/projects/" + str(project, "id")
	t.Run("parallel clients", func(t *testing.T) {
		for i := range 12 {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				request(t, alice, "GET", projectPath, nil, nil, 200)
				request(t, anotherDevice, "GET", projectPath, nil, nil, 200)
				request(t, bob, "GET", projectPath, nil, nil, 404)
				if profile := request(t, bob, "GET", me, nil, nil, 200); profile["id"] != bobAccount["id"] {
					t.Error("profile changed across concurrent requests")
				}
			})
		}
	})
	const logout = "/api/v1/auth/logout"
	cookieRequest, err := http.NewRequest("GET", server.URL+me, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range alice.Jar.Cookies(cookieRequest.URL) {
		cookieRequest.AddCookie(cookie)
	}
	request(t, anotherDevice, "POST", logout, nil, map[string]string{"X-CSRF-Token": aliceCSRF}, 403)
	request(t, alice, "POST", logout, nil, map[string]string{"X-CSRF-Token": aliceCSRF}, 200)
	request(t, alice, "GET", me, nil, nil, 401)
	request(t, browser(), "GET", me, nil, map[string]string{"Cookie": cookieRequest.Header.Get("Cookie")}, 401)
	request(t, anotherDevice, "GET", me, nil, nil, 200)
	request(t, bob, "GET", me, nil, nil, 200)
}

func TestPasswordAuthRateLimits(t *testing.T) {
	var gate authGate
	now := time.Now()
	for range 20 {
		if gate.enter("test-client", true, now) != 0 {
			t.Fatal("registration blocked before reaching the limit")
		}
		gate.leave()
	}
	if gate.enter("test-client", true, now) == 0 {
		t.Fatal("registration exceeded the address limit")
	}
	if gate.enter("other-client", true, now) != 0 || gate.enter("test-client", false, now) != 0 {
		t.Fatal("one address exhausted the other address or login budget")
	}
	if gate.enter("third-client", false, now) == 0 {
		t.Fatal("parallel password hashing exceeded the memory budget")
	}
	gate.leave()
	gate.leave()
	if gate.enter("test-client", true, now.Add(time.Minute)) != 0 {
		t.Fatal("expired limits were not cleared")
	}
}
