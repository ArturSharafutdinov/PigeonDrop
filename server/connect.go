package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"
)

// Connecting a watch. The Zepp app's settings screen has an OAuth 2.0 sign-in (its `Auth` component): it opens
// GET /connect in a browser view, the owner signs in and allows it, and the browser is sent to a page of Zepp's
// with a code, which the Zepp app exchanges at POST /connect/token for the watch's token.
//
// Zepp's page sees the code. It is worth nothing alone: the exchange also needs the PKCE verifier. Zepp uses the method
// "plain", where the verifier is in the address of /connect; only the phone and this server see that address.
//
// The second way is a setup link (https://server/#pigeondrop=<code>) that the owner copies from the page into the
// Zepp app. Its code needs no verifier, so it is single-use and short-lived, and only a signed-in owner can make one.

const zeppRedirect = "https://zepp-os.zepp.com/app-settings/redirect.html"

const (
	codeLife  = 5 * time.Minute
	setupLife = 15 * time.Minute
	maxCodes  = 100
)

type pendingCode struct {
	setup             bool
	challenge, method string
	expires           time.Time
}

// codes lives in memory only: a restart makes the owner press the button again.
type codes struct {
	mu   sync.Mutex
	list map[[32]byte]pendingCode
}

func (c *codes) add(p pendingCode) string {
	code := newSecret()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.list == nil {
		c.list = map[[32]byte]pendingCode{}
	}
	for k, v := range c.list {
		if time.Now().After(v.expires) || len(c.list) >= maxCodes {
			delete(c.list, k)
		}
	}
	c.list[sha256.Sum256([]byte(code))] = p
	return code
}

// take removes the code whatever the outcome is: a code that was tried with a wrong verifier is spent.
func (c *codes) take(code, verifier string, setup bool) bool {
	key := sha256.Sum256([]byte(code))
	c.mu.Lock()
	p, ok := c.list[key]
	delete(c.list, key)
	c.mu.Unlock()
	if !ok || p.setup != setup || time.Now().After(p.expires) {
		return false
	}
	if setup {
		return true
	}
	if p.method == "S256" {
		h := sha256.Sum256([]byte(verifier))
		verifier = base64.RawURLEncoding.EncodeToString(h[:])
	}
	return subtle.ConstantTimeCompare([]byte(verifier), []byte(p.challenge)) == 1
}

type connectRequest struct{ Challenge, Method, State string }

// readConnect takes the parameters of GET /connect, and again from the form of the page it showed.
func readConnect(v url.Values) (connectRequest, string) {
	q := connectRequest{Challenge: v.Get("code_challenge"), Method: v.Get("code_challenge_method"), State: v.Get("state")}
	if q.Method == "" {
		q.Method = "plain" // RFC 7636, 4.3
	}
	switch {
	case v.Get("redirect_uri") != "" && v.Get("redirect_uri") != zeppRedirect:
		return q, "The address to return to is not the Zepp app's."
	case v.Get("response_type") != "" && v.Get("response_type") != "code":
		return q, "This kind of sign-in is not supported."
	case len(q.Challenge) < 32 || len(q.Challenge) > 128 || (q.Method != "plain" && q.Method != "S256"):
		return q, "The request has no usable code challenge."
	case len(q.State) > 1000:
		return q, "The request is too long."
	}
	return q, ""
}

func (s *server) connectPage(w http.ResponseWriter, r *http.Request) {
	// Names only, never values: what the Zepp app sends is not documented in full.
	names := []string{}
	for name := range r.URL.Query() {
		names = append(names, name)
	}
	slices.Sort(names)
	slog.Info("connect page", "parameters", names)
	q, problem := readConnect(r.URL.Query())
	if problem != "" {
		s.page(w, r, http.StatusBadRequest, "message", map[string]any{"Text": problem})
		return
	}
	if !s.signedIn(r) {
		s.page(w, r, http.StatusOK, "login", map[string]any{"Next": r.URL.RequestURI()})
		return
	}
	s.page(w, r, http.StatusOK, "connect", q)
}

func (s *server) connectAllow(w http.ResponseWriter, r *http.Request) {
	q, problem := readConnect(r.PostForm)
	if problem != "" {
		s.page(w, r, http.StatusBadRequest, "message", map[string]any{"Text": problem})
		return
	}
	back := url.Values{"code": {s.codes.add(pendingCode{challenge: q.Challenge, method: q.Method, expires: time.Now().Add(codeLife)})}}
	if q.State != "" {
		back.Set("state", q.State)
	}
	http.Redirect(w, r, zeppRedirect+"?"+back.Encode(), http.StatusSeeOther)
}

func (s *server) setupLink(w http.ResponseWriter, r *http.Request) {
	code := s.codes.add(pendingCode{setup: true, expires: time.Now().Add(setupLife)})
	s.page(w, r, http.StatusOK, "link", map[string]any{"Link": "https://" + r.Host + "/#pigeondrop=" + code, "Minutes": int(setupLife.Minutes())})
}

// connectToken answers any origin: it reads no cookie, and the secret is in the request itself.
func (s *server) connectToken(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	if r.Method == http.MethodOptions {
		h.Set("Access-Control-Allow-Methods", "POST")
		h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Accept")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	get := func(string) string { return "" }
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind == "application/json" {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) == nil {
			get = func(k string) string { v, _ := body[k].(string); return v }
		}
	} else if r.ParseForm() == nil {
		get = r.Form.Get
	}
	grant := get("grant_type")
	slog.Info("connect token", "type", kind, "grant", len(grant), "code", get("code") != "", "verifier", get("code_verifier") != "")
	if !s.codes.take(get("code"), get("code_verifier"), grant == "setup_code") {
		answer(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
		return
	}
	token, err := s.store.newWatch()
	if err != nil {
		s.fail(w, err)
		return
	}
	slog.Info("a watch was connected")
	answer(w, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer"})
}
