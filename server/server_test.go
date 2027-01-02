package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

const password = "correct horse"

type client struct {
	t      *testing.T
	s      *server
	h      http.Handler
	cookie string
}

func start(t *testing.T) *client {
	st, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.db.Close() })
	s := &server{store: st, setupCode: "first"}
	return &client{t: t, s: s, h: s.handler()}
}

func (c *client) do(method, target, body string, header ...string) *http.Response {
	r := httptest.NewRequest(method, "https://own.example"+target, strings.NewReader(body))
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	if c.cookie != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: c.cookie})
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	return w.Result()
}

func (c *client) want(r *http.Response, status int, what string) string {
	c.t.Helper()
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != status {
		c.t.Fatalf("%s: got %d, want %d: %s", what, r.StatusCode, status, b)
	}
	return string(b)
}

// setup chooses the password and signs in.
func (c *client) setup() *client {
	c.t.Helper()
	r := c.do("POST", "/setup", url.Values{"code": {"first"}, "password": {password}}.Encode())
	c.want(r, 303, "setup")
	c.cookie = r.Cookies()[0].Value
	return c
}

func connectURL(challenge string) string {
	return "/connect?" + url.Values{"response_type": {"code"}, "client_id": {"pigeondrop"}, "state": {"st"}, "redirect_uri": {zeppRedirect}, "code_challenge": {challenge}, "code_challenge_method": {"plain"}}.Encode()
}

var verifier = strings.Repeat("v", 43)

// code walks through the page and returns the code Zepp's page would get.
func (c *client) code() string {
	c.t.Helper()
	page := c.want(c.do("GET", connectURL(verifier), ""), 200, "connect page")
	form := url.Values{}
	for _, m := range regexp.MustCompile(`name="(\w+)" value="([^"]*)"`).FindAllStringSubmatch(page, -1) {
		form.Set(m[1], m[2])
	}
	r := c.do("POST", "/connect", form.Encode())
	c.want(r, 303, "allow")
	to, _ := url.Parse(r.Header.Get("Location"))
	if !strings.HasPrefix(to.String(), zeppRedirect+"?") || to.Query().Get("state") != "st" {
		c.t.Fatalf("redirected to %s", to)
	}
	return to.Query().Get("code")
}

func (c *client) exchange(v url.Values) *http.Response {
	return c.do("POST", "/connect/token", v.Encode(), "Sec-Fetch-Site", "cross-site", "Origin", "https://app.zepp.example")
}

func (c *client) token() string {
	c.t.Helper()
	var a struct {
		AccessToken string `json:"access_token"`
	}
	body := c.want(c.exchange(url.Values{"grant_type": {"authorization_code"}, "code": {c.code()}, "code_verifier": {verifier}}), 200, "exchange")
	if json.Unmarshal([]byte(body), &a) != nil || a.AccessToken == "" {
		c.t.Fatalf("no token in %s", body)
	}
	return a.AccessToken
}

func (c *client) send(token, id, audio string) *http.Response {
	b, _ := json.Marshal(map[string]string{"messageId": id, "audio": base64.StdEncoding.EncodeToString([]byte(audio))})
	return c.do("POST", "/v1/messages", string(b), "Content-Type", "application/json", "Authorization", "Bearer "+token, "Sec-Fetch-Site", "cross-site")
}

func TestSetupWorksOnceAndOnlyWithTheCode(t *testing.T) {
	c := start(t)
	c.want(c.do("POST", "/setup", url.Values{"code": {"guess"}, "password": {password}}.Encode()), 400, "wrong code")
	c.want(c.do("POST", "/setup", url.Values{"code": {"first"}, "password": {"short"}}.Encode()), 400, "short password")
	c.setup()
	c.want(c.do("POST", "/setup", url.Values{"code": {"first"}, "password": {"another password"}}.Encode()), 400, "second setup")
	c.s.setupCode = "" // as after a restart
	c.want(c.do("POST", "/setup", url.Values{"code": {""}, "password": {"another password"}}.Encode()), 400, "setup without a code")
	c.cookie = ""
	c.want(c.do("POST", "/login", url.Values{"password": {"another password"}}.Encode()), 403, "wrong password")
	c.want(c.do("POST", "/login", url.Values{"password": {password}}.Encode()), 303, "right password")
}

func TestLoginIsLimitedAndReturnsOnlyToConnect(t *testing.T) {
	c := start(t).setup()
	c.cookie = ""
	for next, want := range map[string]string{"https://evil.example": "/", "//evil.example": "/", "/connect?a=b": "/connect?a=b"} {
		r := c.do("POST", "/login", url.Values{"password": {password}, "next": {next}}.Encode())
		if got := r.Header.Get("Location"); got != want {
			t.Errorf("next %q leads to %q, want %q", next, got, want)
		}
	}
	for range 10 {
		c.do("POST", "/login", "password=wrong")
	}
	c.want(c.do("POST", "/login", url.Values{"password": {password}}.Encode()), 429, "after ten wrong ones")
}

func TestNothingIsShownOrChangedWithoutSignIn(t *testing.T) {
	c := start(t).setup()
	token := c.token()
	c.want(c.send(token, "a", "OggS1"), 200, "upload")
	owner := c.cookie
	for _, cookie := range []string{"", "made-up"} {
		c.cookie = cookie
		for _, call := range [][2]string{{"GET", "/recordings/1"}, {"POST", "/recordings/1/delete"}, {"POST", "/watches/1/remove"}, {"POST", "/setup-link"}, {"POST", "/connect"}} {
			r := c.do(call[0], call[1], "")
			if r.StatusCode != 303 || r.Header.Get("Location") != "/" {
				t.Errorf("%v with cookie %q: %d", call, cookie, r.StatusCode)
			}
		}
		if body := c.want(c.do("GET", connectURL(verifier), ""), 200, "connect"); strings.Contains(body, "Allow") {
			t.Error("the connect page lets a stranger allow")
		}
	}
	c.cookie = owner
	if body := c.want(c.do("GET", "/recordings/1", ""), 200, "the recording is still there"); body != "OggS1" {
		t.Errorf("recording: %q", body)
	}
	// A form on another site, sent with the owner's cookie.
	c.want(c.do("POST", "/recordings/1/delete", "", "Sec-Fetch-Site", "cross-site"), 403, "a form from elsewhere")
	c.want(c.do("POST", "/logout", ""), 303, "sign out")
	c.want(c.do("GET", "/recordings/1", ""), 303, "after signing out the cookie is worth nothing")
}

func TestCodeNeedsTheVerifierAndWorksOnce(t *testing.T) {
	c := start(t).setup()
	v := func(code, ver string) url.Values {
		return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {ver}}
	}
	// What Zepp's page sees is the code alone.
	code := c.code()
	c.want(c.exchange(v(code, "")), 400, "without the verifier")
	c.want(c.exchange(v(code, verifier)), 400, "a code that was tried is spent")
	code = c.code()
	c.want(c.exchange(url.Values{"grant_type": {"setup_code"}, "code": {code}}), 400, "passed off as a setup code")
	code = c.code()
	c.want(c.exchange(v(code, verifier)), 200, "the right verifier")
	c.want(c.exchange(v(code, verifier)), 400, "a second time")
	late := c.s.codes.add(pendingCode{challenge: verifier, method: "plain", expires: time.Now().Add(-time.Second)})
	c.want(c.exchange(v(late, verifier)), 400, "too late")
	// The example of RFC 7636, appendix B.
	s256 := c.s.codes.add(pendingCode{challenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", method: "S256", expires: time.Now().Add(time.Minute)})
	c.want(c.exchange(v(s256, "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")), 200, "S256")
}

func TestConnectRefusesOtherAddressesAndNoChallenge(t *testing.T) {
	c := start(t).setup()
	good := connectURL(verifier)
	c.want(c.do("GET", strings.Replace(good, url.QueryEscape(zeppRedirect), url.QueryEscape("https://evil.example/"), 1), ""), 400, "another address to return to")
	c.want(c.do("GET", strings.Replace(good, verifier, "", 1), ""), 400, "no challenge")
	r := c.do("GET", good, "")
	if r.Header.Get("Referrer-Policy") != "same-origin" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Error("the page may leak its address or be framed")
	}
}

func TestSetupLinkWorksOnce(t *testing.T) {
	c := start(t).setup()
	page := c.want(c.do("POST", "/setup-link", ""), 200, "link")
	m := regexp.MustCompile(`https://own\.example/#pigeondrop=([\w-]{43})`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no link in %s", page)
	}
	v := url.Values{"grant_type": {"setup_code"}, "code": {m[1]}}
	r := c.exchange(v)
	if r.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Error("the Zepp app's page could not read the answer")
	}
	c.want(r, 200, "first use")
	c.want(c.exchange(v), 400, "second use")
}

func TestReceivingFollowsTheContract(t *testing.T) {
	c := start(t).setup()
	token := c.token()
	c.cookie = ""
	if body := c.want(c.send("wrong", "a", "OggS"), 401, "wrong token"); !strings.Contains(body, `"unauthorized"`) {
		t.Error(body)
	}
	c.want(c.do("POST", "/v1/messages", "{}"), 401, "the token is checked before the body")
	c.want(c.do("POST", "/v1/messages", "{}", "Authorization", "Bearer "+token), 400, "the watch's connection check")
	if got := c.want(c.send(token, "a", "OggS1"), 200, "first"); !strings.Contains(got, `"duplicate":false`) {
		t.Error(got)
	}
	if got := c.want(c.send(token, "a", "OggS2"), 200, "repeat"); !strings.Contains(got, `"duplicate":true`) {
		t.Error(got)
	}
	if b, _ := os.ReadFile(c.s.store.file(1)); string(b) != "OggS1" {
		t.Errorf("a repeat changed the file: %q", b)
	}
	c.want(c.send(token, "b", "OggS"+strings.Repeat("x", maxRecording-4)), 200, "as large as allowed")
	c.want(c.send(token, "c", "OggS"+strings.Repeat("x", maxRecording-3)), 413, "one byte more")
	c.want(c.send(token, "c", "OggS"+strings.Repeat("x", 2*maxRecording)), 413, "far too large")
	c.want(c.send(token, "d", "nonsense"), 413, "not Ogg: the watch has to skip it")
	c.want(c.send(token, "e\n", "OggS"), 400, "a control character in the name")
	list, err := c.s.store.recordings()
	if err != nil || len(list) != 2 {
		t.Fatalf("%d recordings (%v), want 2", len(list), err)
	}
}

func TestADisconnectedWatchIsRefusedAndRecordingsStay(t *testing.T) {
	c := start(t).setup()
	token := c.token()
	c.want(c.send(token, "a", "OggS"), 200, "upload")
	c.want(c.do("POST", "/watches/1/remove", ""), 303, "disconnect")
	c.want(c.send(token, "b", "OggS"), 401, "after disconnecting")
	c.want(c.do("GET", "/recordings/1", ""), 200, "the recording")
	c.want(c.send(c.token(), "a", "OggS"), 200, "another watch may use the same name")
	c.want(c.do("POST", "/recordings/1/delete", ""), 303, "delete")
	c.want(c.do("GET", "/recordings/1", ""), 404, "deleted")
	if _, err := os.Stat(c.s.store.file(1)); !os.IsNotExist(err) {
		t.Error("the file is still there")
	}
	c.want(c.do("GET", "/", ""), 200, "home")
}

func TestSecretsAreNotInTheDatabase(t *testing.T) {
	c := start(t).setup()
	token := c.token()
	for _, name := range []string{"server.db", "server.db-wal"} {
		b, _ := os.ReadFile(c.s.store.dir + "/" + name)
		for what, secret := range map[string]string{"token": token, "session": c.cookie, "password": password} {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s has the %s in plain text", name, what)
			}
		}
	}
}
