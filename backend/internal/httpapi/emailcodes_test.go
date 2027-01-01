package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/mail"
)

// mailbox does the jobs at once and keeps the letters.
type mailbox struct {
	t       testing.TB
	full    bool
	letters []mail.Message
}

func (b *mailbox) Add(job mail.Job) bool {
	if b.full {
		return false
	}
	m, err := job(context.Background())
	if err != nil {
		b.t.Error(err)
	}
	if m != nil {
		b.letters = append(b.letters, *m)
	}
	return true
}

var codeInLetter = regexp.MustCompile(`[A-Z]{4}-[A-Z]{4}`)

// code returns the code in the last letter, which must be to that address.
func (b *mailbox) code(to string) string {
	b.t.Helper()
	if len(b.letters) == 0 || b.letters[len(b.letters)-1].To != to {
		b.t.Fatalf("no letter to %s: %v", to, b.letters)
	}
	return codeInLetter.FindString(b.letters[len(b.letters)-1].Text)
}

func withMail(t *testing.T, open bool) (*testEnv, *mailbox) {
	t.Helper()
	box := &mailbox{t: t}
	return newEnvWith(t, func(s *Server) { s.Mail, s.OpenRegistration = box, open }), box
}

func (e *testEnv) registerWith(fields map[string]any, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	return e.call(http.MethodPost, "/v1/auth/register", asJSON(fields), mods...)
}

func (e *testEnv) forgot(email string, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	return e.call(http.MethodPost, "/v1/auth/password/forgot", asJSON(map[string]any{"email": email}), mods...)
}

func (e *testEnv) reset(email, code, password string, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	return e.call(http.MethodPost, "/v1/auth/password/reset", asJSON(map[string]any{"email": email, "code": code, "password": password}), mods...)
}

// join registers by email on an open server.
func (e *testEnv) join(t testing.TB, box *mailbox, email string, mods ...func(*http.Request)) *http.Cookie {
	t.Helper()
	fields := map[string]any{"email": email, "password": goodPassword}
	if rec := e.registerWith(fields, mods...); rec.Code != http.StatusAccepted {
		t.Fatalf("ask for a code: %d %s", rec.Code, rec.Body.String())
	}
	fields["emailCode"] = box.code(email)
	rec := e.registerWith(fields, mods...)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	return sessionCookieOf(rec)
}

func ip(n int) func(*http.Request) { return fromIP("198.51.100." + strconv.Itoa(n)) }

func TestTheOptionsSayHowPeopleRegister(t *testing.T) {
	plain := newEnv(t)
	byInvite, _ := withMail(t, false)
	open, _ := withMail(t, true)
	for _, c := range []struct {
		e            *testEnv
		registration string
		codes        bool
	}{{plain, "invite", false}, {byInvite, "invite", true}, {open, "open", true}} {
		got := bodyOf(t, c.e.call(http.MethodGet, "/v1/auth/options", ""))
		if got["registration"] != c.registration || got["emailCodes"] != c.codes {
			t.Errorf("%v, want %s %v", got, c.registration, c.codes)
		}
	}
	if got, there := bodyOf(t, plain.call(http.MethodGet, "/v1/auth/options", ""))["privacyUrl"]; there {
		t.Errorf("a privacy statement nobody has set: %v", got)
	}
	const statement = "https://example.com/privacy.{lang}.md"
	stated := newEnvWith(t, func(s *Server) { s.PrivacyURL = statement })
	if got := bodyOf(t, stated.call(http.MethodGet, "/v1/auth/options", ""))["privacyUrl"]; got != statement {
		t.Errorf("the privacy statement: %v", got)
	}
	if rec := plain.forgot("alice@example.com"); rec.Code != http.StatusServiceUnavailable || codeOf(t, rec) != "unavailable" {
		t.Errorf("a server without email: %d", rec.Code)
	}
}

func TestOpenRegistrationConfirmsTheAddressFirst(t *testing.T) {
	e, box := withMail(t, true)
	fields := map[string]any{"email": " Alice@Example.com", "password": goodPassword, "language": "ru"}

	rec := e.registerWith(fields)
	if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 || sessionCookieOf(rec) != nil {
		t.Fatalf("step one: %d %q", rec.Code, rec.Body.String())
	}
	if n := e.count(t, `SELECT count(*) FROM users`); n != 0 {
		t.Fatal("an account before the address was confirmed")
	}
	code := box.code("alice@example.com")
	if !strings.Contains(box.letters[0].Subject, "код") {
		t.Errorf("the letter is not in the language of the page: %q", box.letters[0].Subject)
	}
	if n := e.count(t, `SELECT count(*) FROM email_codes WHERE position($1 in encode(code_hash, 'escape')) > 0`, strings.ReplaceAll(code, "-", "")); n != 0 {
		t.Error("the code is stored in the clear")
	}

	fields["emailCode"] = "BBBB-BBBB"
	if rec := e.registerWith(fields); rec.Code != http.StatusBadRequest || codeOf(t, rec) != "wrong_code" {
		t.Errorf("a wrong code: %d", rec.Code)
	}
	// The code belongs to its address.
	if rec := e.registerWith(map[string]any{"email": "eve@example.com", "password": goodPassword, "emailCode": code}); codeOf(t, rec) != "wrong_code" {
		t.Errorf("a code for another address: %d", rec.Code)
	}
	fields["emailCode"] = strings.ToLower(strings.ReplaceAll(code, "-", " "))
	if rec := e.registerWith(fields); rec.Code != http.StatusCreated || sessionCookieOf(rec) == nil {
		t.Fatalf("step two: %d %s", rec.Code, rec.Body.String())
	}
	if n := e.count(t, `SELECT count(*) FROM users WHERE email = 'alice@example.com' AND language = 'ru'`); n != 1 {
		t.Error("no account")
	}
	if n := e.count(t, `SELECT count(*) FROM email_codes`); n != 0 {
		t.Error("the code was not used up")
	}
	if logs := e.logs.String(); strings.Contains(strings.ToLower(logs), "alice@") || strings.Contains(logs, code) {
		t.Error("the log has the address or the code")
	}
}

func TestRegisteringDoesNotTellWhoHasAnAccount(t *testing.T) {
	e, box := withMail(t, true)
	e.join(t, box, "alice@example.com")
	taken := e.registerWith(map[string]any{"email": "alice@example.com", "password": goodPassword})
	letter := box.letters[len(box.letters)-1]
	free := e.registerWith(map[string]any{"email": "nobody@example.com", "password": goodPassword})
	if taken.Code != free.Code || taken.Body.String() != free.Body.String() {
		t.Errorf("taken %d %q, free %d %q", taken.Code, taken.Body.String(), free.Code, free.Body.String())
	}
	if letter.To != "alice@example.com" || codeInLetter.MatchString(letter.Text) {
		t.Errorf("the owner gets a letter without a code: %+v", letter)
	}
}

// With an invitation the address is confirmed too, and the invitation is spent only at the end.
func TestAnInvitationIsStillNeededUntilRegistrationIsOpen(t *testing.T) {
	e, box := withMail(t, false)
	fields := map[string]any{"email": "alice@example.com", "password": goodPassword}
	if rec := e.registerWith(fields); rec.Code != http.StatusForbidden || codeOf(t, rec) != "invalid_invite" {
		t.Fatalf("without an invitation: %d", rec.Code)
	}
	if len(box.letters) != 0 {
		t.Fatal("a letter for somebody without an invitation")
	}
	fields["inviteCode"] = e.invite(t, 24*time.Hour)
	if rec := e.registerWith(fields); rec.Code != http.StatusAccepted {
		t.Fatalf("with one: %d", rec.Code)
	}
	if n := e.count(t, `SELECT count(*) FROM invitations WHERE used_at IS NULL`); n != 1 {
		t.Error("the invitation was spent before the address was confirmed")
	}
	fields["emailCode"] = box.code("alice@example.com")
	if rec := e.registerWith(fields); rec.Code != http.StatusCreated {
		t.Fatalf("with the code: %d %s", rec.Code, rec.Body.String())
	}
	if n := e.count(t, `SELECT count(*) FROM invitations WHERE used_by IS NOT NULL`); n != 1 {
		t.Error("the invitation was not spent")
	}
}

func TestAForgottenPasswordIsResetByEmail(t *testing.T) {
	const newPassword = "an entirely new passphrase"
	e, box := withMail(t, true)
	cookie := e.join(t, box, "alice@example.com")
	token, _ := e.pairDevice(t, cookie, "watch")
	sent := len(box.letters)

	known, unknown := e.forgot("ALICE@example.com"), e.forgot("nobody@example.com")
	if known.Code != http.StatusAccepted || unknown.Code != known.Code || unknown.Body.String() != known.Body.String() {
		t.Fatalf("known %d, unknown %d", known.Code, unknown.Code)
	}
	if len(box.letters) != sent+1 {
		t.Fatalf("%d letters, want one", len(box.letters)-sent)
	}
	code := box.code("alice@example.com")
	// Locked out by the attempts at the old password.
	for range 5 {
		e.login("alice@example.com", "a wrong passphrase", ip(1))
	}

	if rec := e.reset("alice@example.com", code, "short"); codeOf(t, rec) != "weak_password" {
		t.Errorf("a weak password: %d", rec.Code)
	}
	for _, c := range [][2]string{{"alice@example.com", "BBBB-BBBB"}, {"nobody@example.com", code}, {"not an address", code}, {"alice@example.com", ""}} {
		if rec := e.reset(c[0], c[1], newPassword); rec.Code != http.StatusBadRequest || codeOf(t, rec) != "wrong_code" {
			t.Errorf("%v: %d", c, rec.Code)
		}
	}
	if rec := e.reset("alice@example.com", code, newPassword); rec.Code != http.StatusNoContent {
		t.Fatalf("reset: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.me(cookie); rec.Code != http.StatusUnauthorized {
		t.Error("an old session survived")
	}
	if rec := e.login("alice@example.com", goodPassword, ip(2)); rec.Code != http.StatusUnauthorized {
		t.Errorf("the old password: %d", rec.Code)
	}
	if rec := e.login("alice@example.com", newPassword, ip(3)); rec.Code != http.StatusOK {
		t.Errorf("the new password: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.reset("alice@example.com", code, goodPassword); codeOf(t, rec) != "wrong_code" {
		t.Errorf("the code worked twice: %d", rec.Code)
	}
	if rec := e.uploadAs(token, "a.opus", fixture(t, "tone.zepp")); rec.Code >= 300 {
		t.Errorf("the watch is no longer paired: %d", rec.Code)
	}
}

func TestCodesExpireAreReplacedAndDoNotMix(t *testing.T) {
	const newPassword = "an entirely new passphrase"
	e, box := withMail(t, true)
	e.join(t, box, "alice@example.com")
	e.forgot("alice@example.com")
	first := box.code("alice@example.com")
	e.forgot("alice@example.com")
	second := box.code("alice@example.com")
	if rec := e.reset("alice@example.com", first, newPassword); codeOf(t, rec) != "wrong_code" {
		t.Errorf("a replaced code: %d", rec.Code)
	}
	e.registerWith(map[string]any{"email": "bob@example.com", "password": goodPassword})
	if rec := e.reset("bob@example.com", box.code("bob@example.com"), newPassword); codeOf(t, rec) != "wrong_code" {
		t.Errorf("a registration code as a reset code: %d", rec.Code)
	}
	e.advance(emailCodeTTL + time.Second)
	if rec := e.reset("alice@example.com", second, newPassword); codeOf(t, rec) != "wrong_code" {
		t.Errorf("an expired code: %d", rec.Code)
	}
	if n, err := e.db.DeleteExpiredEmailCodes(context.Background(), e.server.now()); err != nil || n != 2 {
		t.Errorf("purged %d, %v", n, err)
	}
}

func TestOneCodeGivesOnePasswordWhenTwoUseItAtOnce(t *testing.T) {
	e, box := withMail(t, true)
	e.join(t, box, "alice@example.com")
	e.forgot("alice@example.com")
	code := box.code("alice@example.com")
	results := make([]int, 6)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			results[i] = e.reset("alice@example.com", code, "passphrase number "+strconv.Itoa(i), ip(i)).Code
		})
	}
	wg.Wait()
	done := 0
	for _, r := range results {
		if r == http.StatusNoContent {
			done++
		}
	}
	if done != 1 {
		t.Errorf("answers %v, want one 204", results)
	}
}

func TestCodesAreLimited(t *testing.T) {
	e, box := withMail(t, true)
	// One address: three letters an hour, whoever asks, also when it has no account.
	for i := range 3 {
		if rec := e.forgot("nobody@example.com", ip(i)); rec.Code != http.StatusAccepted {
			t.Fatalf("request %d: %d", i+1, rec.Code)
		}
	}
	if rec := e.forgot("nobody@example.com", ip(9)); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("the fourth letter to one address: %d", rec.Code)
	}
	// One sender: ten an hour.
	for i := range 10 {
		e.forgot("n"+strconv.Itoa(i)+"@example.com", ip(20))
	}
	if rec := e.forgot("another@example.com", ip(20)); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the eleventh from one sender: %d", rec.Code)
	}
	// Guesses: ten from one sender, fifty at one code.
	e.registerWith(map[string]any{"email": "alice@example.com", "password": goodPassword}, ip(30))
	code := box.code("alice@example.com")
	guess := func(n, sender int) *httptest.ResponseRecorder {
		return e.registerWith(map[string]any{"email": "alice@example.com", "password": goodPassword, "emailCode": "BBBB-BBB" + string("BCDFGHJKLM"[n%10])}, ip(sender))
	}
	for i := range emailCodeAttempts {
		if rec := guess(i, 40+i/10); codeOf(t, rec) != "wrong_code" {
			t.Fatalf("guess %d: %d", i, rec.Code)
		}
	}
	if rec := guess(0, 40); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the eleventh guess of one sender: %d", rec.Code)
	}
	if rec := e.registerWith(map[string]any{"email": "alice@example.com", "password": goodPassword, "emailCode": code}, ip(50)); codeOf(t, rec) != "wrong_code" {
		t.Errorf("the right code after fifty guesses: %d", rec.Code)
	}
	// And a queue that is full says so.
	box.full = true
	if rec := e.forgot("late@example.com", ip(60)); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a full queue: %d", rec.Code)
	}
}

func TestOneSenderCannotMakeManyAccounts(t *testing.T) {
	e, box := withMail(t, true)
	for i := range 5 {
		if i == 3 {
			e.advance(time.Hour) // the limit on letters is not what this is about
		}
		e.join(t, box, "a"+strconv.Itoa(i)+"@example.com", ip(1))
	}
	e.advance(time.Hour)
	if rec := e.registerWith(map[string]any{"email": "a6@example.com", "password": goodPassword}, ip(1)); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the sixth account: %d", rec.Code)
	}
	e.join(t, box, "other@example.com", ip(2))
}

func TestDeletingAnAccountTakesItsCodesWithIt(t *testing.T) {
	e, box := withMail(t, true)
	c := e.join(t, box, "alice@example.com")
	e.forgot("alice@example.com")
	if rec := e.deleteAccount(c, goodPassword); rec.Code != http.StatusNoContent {
		t.Fatal(rec.Code)
	}
	if n := e.count(t, `SELECT count(*) FROM email_codes`); n != 0 {
		t.Error("the address is still there")
	}
}

// A wrong code must cost the server the same whoever the address belongs to: a write in one case only would show in the
// time of the answer.
func TestAWrongCodeDoesTheSameWorkWithAndWithoutAnAccount(t *testing.T) {
	e, box := withMail(t, true)
	e.join(t, box, "alice@example.com")
	letters := len(box.letters)
	for i, email := range []string{"alice@example.com", "nobody@example.com"} {
		if rec := e.forgot(email, ip(10+i)); rec.Code != http.StatusAccepted {
			t.Fatalf("%s: %d", email, rec.Code)
		}
		if rec := e.reset(email, "BBBB-BBBB", "another good password", ip(20+i)); rec.Code != http.StatusBadRequest || codeOf(t, rec) != "wrong_code" {
			t.Errorf("%s: %d", email, rec.Code)
		}
		fields := map[string]any{"email": email, "password": goodPassword}
		if rec := e.registerWith(fields, ip(30+i)); rec.Code != http.StatusAccepted {
			t.Fatalf("%s: %d", email, rec.Code)
		}
		fields["emailCode"] = "BBBB-BBBB"
		if rec := e.registerWith(fields, ip(40+i)); rec.Code != http.StatusBadRequest || codeOf(t, rec) != "wrong_code" {
			t.Errorf("%s: %d", email, rec.Code)
		}
		if n := e.count(t, `SELECT count(*) FROM email_codes WHERE email = $1 AND attempts = 1`, email); n != 2 {
			t.Errorf("%s: %d counted attempts, want one for each purpose", email, n)
		}
	}
	// Nobody without an account is written to about a password, and Alice gets no code for an account she has.
	if got := box.letters[letters:]; len(got) != 3 || codeInLetter.MatchString(got[1].Text) {
		t.Errorf("letters: %v", got)
	}
}

func TestOpenRegistrationEndsWhenTheServerIsFull(t *testing.T) {
	box := &mailbox{t: t}
	e := newEnvWith(t, func(s *Server) { s.Mail, s.OpenRegistration, s.MaxAccounts = box, true, 2 })
	registration := func() any { return bodyOf(t, e.call(http.MethodGet, "/v1/auth/options", ""))["registration"] }
	e.join(t, box, "one@example.com", ip(1))
	if got := registration(); got != "open" {
		t.Errorf("with room: %v", got)
	}
	// This one asked while there was room; the last place goes to somebody faster.
	late := map[string]any{"email": "late@example.com", "password": goodPassword}
	if rec := e.registerWith(late, ip(2)); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Code)
	}
	late["emailCode"] = box.code("late@example.com")
	two := e.join(t, box, "two@example.com", ip(3))

	if got := registration(); got != "invite" {
		t.Errorf("when full: %v", got)
	}
	if rec := e.registerWith(late, ip(2)); rec.Code != http.StatusForbidden || codeOf(t, rec) != "invalid_invite" {
		t.Errorf("when full, without an invitation: %d", rec.Code)
	}
	late["inviteCode"] = e.invite(t, time.Hour) // whom the operator invites comes in all the same
	if rec := e.registerWith(late, ip(2)); rec.Code != http.StatusCreated {
		t.Errorf("when full, with an invitation: %d %s", rec.Code, rec.Body.String())
	}
	for _, c := range []*http.Cookie{two, sessionCookieOf(e.login("late@example.com", goodPassword))} {
		if rec := e.deleteAccount(c, goodPassword); rec.Code != http.StatusNoContent {
			t.Fatal(rec.Code)
		}
	}
	if got := registration(); got != "open" {
		t.Errorf("when somebody has left: %v", got)
	}
}
