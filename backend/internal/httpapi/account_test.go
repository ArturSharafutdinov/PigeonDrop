package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (e *testEnv) deleteAccount(c *http.Cookie, password string, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	if c != nil {
		mods = append(mods, withCookie(c))
	}
	return e.call(http.MethodPost, "/v1/me/delete", asJSON(map[string]any{"password": password}), mods...)
}

func (e *testEnv) exec(t testing.TB, query string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

// Fills every table that refers to a user, and then looks for what is left of them in all of them. The tables are read
// from the database, so that one added later without ON DELETE CASCADE, or without a row here, is noticed.
func TestDeletingAnAccountLeavesNothingOfItAndNothingOfOthersIsTouched(t *testing.T) {
	e := newEnv(t)
	e.encrypt(t, 1)
	recording := fixture(t, "tone.zepp")
	type person struct {
		cookie *http.Cookie
		token  string
		id     string
	}
	people := map[string]person{}
	for i, email := range []string{"alice@example.com", "bob@example.com"} {
		c := e.signUp(t, email)
		token, _ := e.pairDevice(t, c, "watch")
		e.uploaded(t, token, "one.opus", recording)
		second := e.uploaded(t, token, "two.opus", recording)
		user := e.userID(t, c)
		e.exec(t, `INSERT INTO transcriptions (message_id, state, run_after, enqueued_at) VALUES ($1, 'pending', now(), now())`, second["id"])
		e.exec(t, `INSERT INTO recognition_accounts (user_id, last_at, day) VALUES ($1, now(), now())`, user)
		e.exec(t, `INSERT INTO telegram_links (user_id, chat_id, linked_at) VALUES ($1, $2, now())`, user, 100+i)
		e.exec(t, `INSERT INTO telegram_link_codes (code_hash, user_id, created_at, expires_at) VALUES ($1, $2, now(), now() + interval '1 hour')`, []byte(email), user)
		e.exec(t, `INSERT INTO telegram_deliveries (message_id, state, run_after, wait_until, enqueued_at) VALUES ($1, 'pending', now(), now(), now())`, second["id"])
		people[email] = person{c, token, user.String()}
	}
	alice, bob := people["alice@example.com"], people["bob@example.com"]

	rows, err := e.pool.Query(context.Background(), `
		SELECT c.conrelid::regclass::text, a.attname FROM pg_constraint c
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass`)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]string{}
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			t.Fatal(err)
		}
		refs[table] = column
	}
	if rows.Err() != nil || len(refs) < 6 {
		t.Fatalf("tables that refer to a user: %v %v", refs, rows.Err())
	}
	for table, column := range refs {
		if e.count(t, "SELECT count(*) FROM "+table+" WHERE "+column+" = $1", alice.id) == 0 {
			t.Errorf("the test puts nothing of Alice's in %s, so it cannot tell whether that goes", table)
		}
	}

	rec := e.deleteAccount(alice.cookie, goodPassword)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if c := sessionCookieOf(rec); c == nil || c.MaxAge >= 0 || c.Value != "" {
		t.Errorf("the cookie was not cleared: %v", c)
	}

	for table, column := range refs {
		if n := e.count(t, "SELECT count(*) FROM "+table+" WHERE "+column+" = $1", alice.id); n != 0 {
			t.Errorf("%d rows of Alice's are left in %s", n, table)
		}
		if n := e.count(t, "SELECT count(*) FROM "+table+" WHERE "+column+" = $1", bob.id); n == 0 {
			t.Errorf("Bob's rows in %s are gone too", table)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM users`: 1, `SELECT count(*) FROM invitations`: 1, `SELECT count(*) FROM messages`: 2,
		`SELECT count(*) FROM transcriptions`: 1, `SELECT count(*) FROM telegram_deliveries`: 1,
	} {
		if n := e.count(t, query); n != want {
			t.Errorf("%s: %d, want %d", query, n, want)
		}
	}
	files := e.storedNames(t)
	if len(files) != 2 {
		t.Errorf("files left: %v, want Bob's two", files)
	}
	for _, name := range files {
		if n := e.count(t, `SELECT count(*) FROM messages WHERE id::text || '.opus' = $1 AND user_id = $2`, name, bob.id); n != 1 {
			t.Errorf("the file %s is not one of Bob's recordings", name)
		}
	}

	if rec := e.me(alice.cookie); rec.Code != http.StatusUnauthorized {
		t.Errorf("the session still works: %d", rec.Code)
	}
	if rec := e.uploadAs(alice.token, "three.opus", recording); rec.Code != http.StatusUnauthorized || codeOf(t, rec) != "unauthorized" {
		t.Errorf("the watch still uploads: %d", rec.Code)
	}
	if rec := e.login("alice@example.com", goodPassword); rec.Code != http.StatusUnauthorized {
		t.Errorf("signing in still works: %d", rec.Code)
	}
	if rec := e.me(bob.cookie); rec.Code != http.StatusOK {
		t.Errorf("Bob is signed out: %d", rec.Code)
	}
	if strings.Contains(e.logs.String(), "alice@example.com") {
		t.Error("the log names the address of the deleted account")
	}
	// The address is free again.
	if rec := e.register(e.invite(t, time.Hour), "alice@example.com", goodPassword); rec.Code != http.StatusCreated {
		t.Errorf("registering again: %d %s", rec.Code, rec.Body.String())
	}
}

func TestDeletingAnAccountNeedsThePassword(t *testing.T) {
	e := newEnv(t)
	c := e.signUp(t, "alice@example.com")

	if rec := e.deleteAccount(nil, goodPassword); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", rec.Code)
	}
	if rec := e.deleteAccount(c, strings.Repeat("x", 2000)); rec.Code != http.StatusBadRequest {
		t.Errorf("a password too big to be right: %d", rec.Code)
	}
	if rec := e.deleteAccount(c, goodPassword, withHeader("Sec-Fetch-Site", "cross-site")); rec.Code != http.StatusForbidden || codeOf(t, rec) != "forbidden_origin" {
		t.Errorf("from another site: %d", rec.Code)
	}
	for i := range 5 {
		if rec := e.deleteAccount(c, "guess number "+strconv.Itoa(i)); rec.Code != http.StatusForbidden || codeOf(t, rec) != "wrong_password" {
			t.Fatalf("guess %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if rec := e.deleteAccount(c, goodPassword); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("the right password after five wrong ones: %d", rec.Code)
	}
	if n := e.count(t, `SELECT count(*) FROM users`); n != 1 {
		t.Fatalf("the account is gone after refused requests only: %d users", n)
	}
	e.advance(16 * time.Minute)
	if rec := e.deleteAccount(c, goodPassword); rec.Code != http.StatusNoContent {
		t.Errorf("after the wait: %d %s", rec.Code, rec.Body.String())
	}
}

// An upload that is under way while the account is deleted must leave neither a row nor a file, whoever comes first.
func TestAnUploadRacingWithTheDeletionLeavesNoFile(t *testing.T) {
	e := newEnv(t)
	recording := fixture(t, "tone.zepp")
	for round := range 8 {
		c := e.signUp(t, "racer"+strconv.Itoa(round)+"@example.com")
		token, _ := e.pairDevice(t, c, "watch")
		done := make(chan struct{})
		for i := range 3 {
			go func() {
				e.uploadAs(token, "r"+strconv.Itoa(i)+".opus", recording)
				done <- struct{}{}
			}()
		}
		if rec := e.deleteAccount(c, goodPassword); rec.Code != http.StatusNoContent {
			t.Fatalf("round %d: %d %s", round, rec.Code, rec.Body.String())
		}
		for range 3 {
			<-done
		}
		if files, rows := e.storedNames(t), e.count(t, `SELECT count(*) FROM messages`); len(files) != 0 || rows != 0 {
			t.Fatalf("round %d: files %v, rows %d", round, files, rows)
		}
	}
}

func TestBrowsersAreToldToStayOnHTTPS(t *testing.T) {
	const header = "Strict-Transport-Security"
	e := newEnv(t)
	for _, path := range []string{"/pair", "/v1/me", "/nothing"} {
		if got := e.call(http.MethodGet, path, "").Header().Get(header); got != "max-age=31536000" {
			t.Errorf("%s: %q", path, got)
		}
	}
	plain := newEnvWith(t, func(s *Server) { s.CookieSecure = false })
	if got := plain.call(http.MethodGet, "/pair", "").Header().Get(header); got != "" {
		t.Errorf("a development server over plain http sends %q", got)
	}
}
