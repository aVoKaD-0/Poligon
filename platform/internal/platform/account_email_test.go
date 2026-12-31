package platform

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/poligon/platform/migrations"
)

func TestEmailAccountLifecycle(t *testing.T) {
	ctx := context.Background()
	db := emptyIntegrationDB(t)
	for _, name := range []string{"001_initial.sql", "002_password_accounts.sql"} {
		schema, err := os.ReadFile("../../migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, string(schema)); err != nil {
			t.Fatal(err)
		}
	}
	legacyID := ID()
	const oldPassword = "old legacy password for test"
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users (id,issuer,subject,name,password_digest) VALUES ($1,$2,'legacy','Legacy',$3)",
		legacyID, passwordIssuer, newPasswordDigest(oldPassword)); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db.Pool); err != nil {
		t.Fatal(err)
	}

	mail := make(map[string]string)
	app := &App{
		DB: db, Config: Config{Env: "local", Origin: "http://platform.test", AuthMode: "password", MasterKey: make([]byte, 32)},
		sendAccountEmail: func(_ context.Context, address, _, body string) error {
			mail[address] = strings.Fields(body)[2]
			return nil
		},
	}
	client := func() *fixture { return &fixture{http: app.Handler()} }
	request := func(f *fixture, method, path string, body Object, status int) Object {
		t.Helper()
		response := f.request(method, "/api/v1"+path, body, nil)
		if cookies := response.Result().Cookies(); len(cookies) != 0 {
			f.cookies = cookies
		}
		result := requireStatus(t, response, status)
		if csrf := str(result, "csrf_token"); csrf != "" {
			f.csrf = csrf
		}
		return result
	}
	legacy, other, public := client(), client(), client()
	request(legacy, http.MethodPost, "/auth/login", Object{"username": "legacy", "password": oldPassword}, 200)
	profile := request(legacy, http.MethodGet, "/me", nil, 200)
	if profile["id"] != legacyID || profile["email"] != nil || profile["email_verified"] != false {
		t.Fatal("legacy account must keep its identity")
	}
	own := request(legacy, http.MethodPost, "/projects", Object{"name": "Legacy Project"}, 201)
	request(legacy, http.MethodPatch, "/me", Object{"nickname": "Новый ник"}, 200)
	pending := request(legacy, http.MethodPost, "/me/email", Object{"email": "legacy@example.test", "current_password": oldPassword}, 202)
	verify := Object{"challenge_id": pending["challenge_id"], "code": mail["legacy@example.test"]}
	request(public, http.MethodPost, "/auth/register/verify", verify, 422)
	request(legacy, http.MethodPost, "/me/email/verify", verify, 200)
	request(legacy, http.MethodGet, "/me", nil, 401)
	request(public, http.MethodPost, "/auth/login", Object{"username": "legacy", "password": oldPassword}, 401)
	address := Object{"email": "legacy@example.test", "password": oldPassword}
	request(legacy, http.MethodPost, "/auth/login", address, 200)
	request(other, http.MethodPost, "/auth/login", address, 200)
	profile = request(legacy, http.MethodGet, "/me", nil, 200)
	if profile["id"] != legacyID || profile["nickname"] != "Новый ник" || profile["email"] != "legacy@example.test" || profile["email_verified"] != true {
		t.Fatal("profile is missing verified email and nickname", profile)
	}
	request(legacy, http.MethodGet, "/projects/"+str(own, "id"), nil, 200)
	request(public, http.MethodPost, "/auth/password/reset/request", Object{"email": "unknown@example.test"}, 202)
	if _, sent := mail["unknown@example.test"]; sent {
		t.Fatal("unknown address must not receive reset codes")
	}
	const nextPassword = "new recovery password for test"
	pending = request(public, http.MethodPost, "/auth/password/reset/request", Object{"email": "legacy@example.test"}, 202)
	code := mail["legacy@example.test"]
	wrong := "99999999"
	if code == wrong {
		wrong = "00000000"
	}
	reset := Object{"challenge_id": pending["challenge_id"], "code": wrong, "new_password": nextPassword}
	request(public, http.MethodPost, "/auth/password/reset/confirm", reset, 422)
	reset["code"] = code
	request(public, http.MethodPost, "/auth/password/reset/confirm", reset, 200)
	request(public, http.MethodPost, "/auth/password/reset/confirm", reset, 422)
	request(legacy, http.MethodGet, "/me", nil, 401)
	request(other, http.MethodGet, "/me", nil, 401)
	request(other, http.MethodPost, "/auth/login", address, 401)
	address["password"] = nextPassword
	request(legacy, http.MethodPost, "/auth/login", address, 200)
	request(legacy, http.MethodGet, "/me", nil, 200)
	const changedPassword = "changed password for test"
	request(legacy, http.MethodPost, "/me/password", Object{"current_password": nextPassword, "new_password": changedPassword}, 200)
	request(legacy, http.MethodGet, "/me", nil, 401)
	address["password"] = changedPassword
	request(legacy, http.MethodPost, "/auth/login", address, 200)
	request(legacy, http.MethodGet, "/me", nil, 200)

	memberID := ID()
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users (id,issuer,subject,name) VALUES ($1,'local',$2,'Member')", memberID, memberID); err != nil {
		t.Fatal(err)
	}
	members := "/projects/" + str(own, "id") + "/members"
	request(legacy, http.MethodPost, members, Object{"user_id": memberID, "role": "editor"}, 200)
	request(legacy, http.MethodDelete, "/me", Object{"current_password": changedPassword}, 409)
	request(legacy, http.MethodPatch, members+"/"+memberID, Object{"role": "owner"}, 200)
	request(legacy, http.MethodDelete, "/me", Object{"current_password": changedPassword}, 200)
	request(legacy, http.MethodGet, "/me", nil, 401)
	request(other, http.MethodPost, "/auth/login", address, 401)
	var owner string
	if err := db.Pool.QueryRow(ctx, "SELECT user_id::text FROM project_members WHERE project_id=$1", own["id"]).Scan(&owner); err != nil || owner != memberID {
		t.Fatalf("the shared project must keep its other owner: %s %v", owner, err)
	}
}

func TestRegistrationCodeExpiresAndLocksAfterFiveFailures(t *testing.T) {
	db := integrationDB(t)
	app := &App{DB: db, Config: Config{Env: "local", Origin: "http://platform.test", AuthMode: "password", MasterKey: make([]byte, 32)}}
	client := &fixture{http: app.Handler()}
	input := Object{"email": "new@example.test", "nickname": "New", "password": "a new account passphrase"}
	requireStatus(t, client.request(http.MethodPost, "/api/v1/auth/register", input, nil), 503)
	var code string
	app.sendAccountEmail = func(_ context.Context, _, _, body string) error {
		code = strings.Fields(body)[2]
		return nil
	}
	client.http = app.Handler()
	pending := requireStatus(t, client.request(http.MethodPost, "/api/v1/auth/register", input, nil), 202)
	challenge := Object{"challenge_id": pending["challenge_id"], "code": "00000000"}
	if code == "00000000" {
		challenge["code"] = "99999999"
	}
	for range 5 {
		requireStatus(t, client.request(http.MethodPost, "/api/v1/auth/register/verify", challenge, nil), 422)
	}
	challenge["code"] = code
	requireStatus(t, client.request(http.MethodPost, "/api/v1/auth/register/verify", challenge, nil), 422)

	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, "UPDATE account_email_challenges SET attempts=0,expires_at=now()-interval '1 second' WHERE id=$1", pending["challenge_id"]); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, client.request(http.MethodPost, "/api/v1/auth/register/verify", challenge, nil), 422)
	var count int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed challenges must not create accounts: %d %v", count, err)
	}
}
