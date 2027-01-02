package main

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxRecording = 512 << 10 // what the watch may send (docs/personal-server.md)
	maxUpload    = maxRecording*4/3 + 8<<10
	sessionLife  = 90 * 24 * time.Hour
	cookieName   = "__Host-session" // browsers take it only over HTTPS and only for this host
	minPassword  = 10
	maxPassword  = 256
)

//go:embed web/*.html web/style.css
var web embed.FS

var pages = template.Must(template.New("").Funcs(template.FuncMap{
	"time": func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" },
	"kb":   func(n int64) string { return fmt.Sprintf("%d KB", (n+1023)/1024) },
}).ParseFS(web, "web/*.html"))

type server struct {
	store *store
	codes codes
	tries limiter

	setupCode string // needed to choose the password; empty when there is one
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { answer(w, 200, map[string]any{"ok": true}) })
	mux.HandleFunc("GET /style.css", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, web, "web/style.css") })

	// For the watch (through the phone).
	mux.HandleFunc("POST /v1/messages", s.receive)
	mux.HandleFunc("/connect/token", s.connectToken)

	// For the owner's browser.
	mux.HandleFunc("GET /setup", s.setupPage)
	mux.HandleFunc("POST /setup", s.setup)
	mux.HandleFunc("GET /connect", s.connectPage)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /{$}", s.home)
	owner := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !s.signedIn(r) {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
			if r.Method == http.MethodPost && r.ParseForm() != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			h(w, r)
		})
	}
	owner("POST /connect", s.connectAllow)
	owner("POST /setup-link", s.setupLink)
	owner("POST /logout", s.logout)
	owner("GET /recordings/{id}", s.play)
	owner("POST /recordings/{id}/delete", s.change(s.store.removeRecording))
	owner("POST /watches/{id}/remove", s.change(s.store.removeWatch))

	// Forms sent from other sites are refused (by Sec-Fetch-Site and Origin). The two addresses the phone
	// calls read no cookie, and the phone may name the Zepp app's own origin.
	guard := http.NewCrossOriginProtection()
	guard.AddInsecureBypassPattern("/connect/token")
	guard.AddInsecureBypassPattern("/v1/messages")
	return headers(guard.Handler(mux))
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// The address of /connect holds the PKCE verifier, so no other site may learn it. (Not "no-referrer": with it
		// browsers send "Origin: null" with our own forms, and older ones would then fail the check above.)
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; media-src 'self'; form-action 'self' https://zepp-os.zepp.com; frame-ancestors 'none'; base-uri 'none'")
		next.ServeHTTP(w, r)
	})
}

func answer(w http.ResponseWriter, status int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // the client is gone: nobody to tell
}

func refuse(w http.ResponseWriter, status int, code, text string) {
	answer(w, status, map[string]any{"ok": false, "code": code, "error": text})
}

func (s *server) fail(w http.ResponseWriter, err error) {
	slog.Error("request failed", "error", err)
	refuse(w, http.StatusInternalServerError, "internal", "the server could not do this")
}

func (s *server) page(w http.ResponseWriter, _ *http.Request, status int, name string, data any) {
	var b bytes.Buffer
	if err := pages.ExecuteTemplate(&b, name+".html", data); err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
}

// receive implements docs/personal-server.md: the token first, then the body; a repeat is answered like the first time.
func (s *server) receive(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var watchID int64
	if ok {
		var err error
		if watchID, err = s.store.watchByToken(strings.TrimSpace(token)); err != nil {
			s.fail(w, err)
			return
		}
	}
	if watchID == 0 {
		refuse(w, http.StatusUnauthorized, "unauthorized", "unknown token")
		return
	}
	var body struct{ MessageID, Audio string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxUpload)).Decode(&body); err != nil {
		if tooLong := (*http.MaxBytesError)(nil); errors.As(err, &tooLong) {
			refuse(w, http.StatusRequestEntityTooLarge, "payload_too_large", "the recording is too long")
			return
		}
		refuse(w, http.StatusBadRequest, "invalid_request", "the body is not JSON")
		return
	}
	audio, err := base64.StdEncoding.DecodeString(body.Audio)
	if err != nil || len(audio) == 0 || body.MessageID == "" || len(body.MessageID) > 255 || strings.ContainsFunc(body.MessageID, unicode.IsControl) {
		refuse(w, http.StatusBadRequest, "invalid_request", "messageId or audio is missing or not usable")
		return
	}
	// 413 and not 400: the watch skips a recording only for 413, anything else would hold up its queue.
	if len(audio) > maxRecording || !bytes.HasPrefix(audio, []byte("OggS")) {
		refuse(w, http.StatusRequestEntityTooLarge, "payload_too_large", "not an Ogg file of at most 512 KiB")
		return
	}
	id, duplicate, err := s.store.add(watchID, body.MessageID, audio)
	if err != nil {
		s.fail(w, err)
		return
	}
	answer(w, http.StatusOK, map[string]any{"ok": true, "id": strconv.FormatInt(id, 10), "bytesReceived": len(audio), "duplicate": duplicate})
}

func (s *server) signedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && s.store.validSession(c.Value)
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, next string) {
	secret, err := s.store.newSession(sessionLife)
	if err != nil {
		s.fail(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: secret, Path: "/", MaxAge: int(sessionLife.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	// Only back to the connect page or home: never to an address somebody else chose.
	if !strings.HasPrefix(next, "/connect?") {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *server) home(w http.ResponseWriter, r *http.Request) {
	if !s.signedIn(r) {
		p, err := s.store.password()
		if err != nil {
			s.fail(w, err)
		} else if p == "" {
			s.page(w, r, http.StatusOK, "message", map[string]any{"Text": "This server is not set up yet. Open the setup address from its log."})
		} else {
			s.page(w, r, http.StatusOK, "login", map[string]any{"Next": "/"})
		}
		return
	}
	recordings, err := s.store.recordings()
	if err != nil {
		s.fail(w, err)
		return
	}
	watches, err := s.store.watches()
	if err != nil {
		s.fail(w, err)
		return
	}
	s.page(w, r, http.StatusOK, "home", map[string]any{"Recordings": recordings, "Watches": watches})
}

func (s *server) setupPage(w http.ResponseWriter, r *http.Request) {
	s.page(w, r, http.StatusOK, "setup", map[string]any{"Code": r.URL.Query().Get("code"), "Min": minPassword})
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	password, code := r.PostFormValue("password"), r.PostFormValue("code")
	wrong := func(text string) {
		s.page(w, r, http.StatusBadRequest, "setup", map[string]any{"Code": code, "Min": minPassword, "Problem": text})
	}
	if !s.tries.allow() {
		wrong("Too many tries. Wait a few minutes.")
		return
	}
	if s.setupCode == "" || !same(code, s.setupCode) {
		wrong("The setup address is not right, or this server is set up already. Look for the newest one in the log.")
		return
	}
	if len(password) < minPassword || len(password) > maxPassword {
		wrong(fmt.Sprintf("The password needs %d to %d characters.", minPassword, maxPassword))
		return
	}
	first, err := s.store.setFirstPassword(encodePassword(password))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !first {
		wrong("This server is set up already.")
		return
	}
	slog.Info("the password was chosen; the setup address no longer works")
	s.startSession(w, r, "/")
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	password, next := r.PostFormValue("password"), r.PostFormValue("next")
	status, problem := http.StatusForbidden, "Wrong password."
	if !s.tries.allow() {
		status, problem = http.StatusTooManyRequests, "Too many tries. Wait a few minutes."
	} else {
		stored, err := s.store.password()
		if err != nil {
			s.fail(w, err)
			return
		}
		if stored != "" && len(password) <= maxPassword && checkPassword(stored, password) {
			s.tries.reset()
			s.startSession(w, r, next)
			return
		}
	}
	s.page(w, r, status, "login", map[string]any{"Next": next, "Problem": problem})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		if err := s.store.endSession(c.Value); err != nil {
			s.fail(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) play(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "audio/ogg")
	if r.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="recording-%d.ogg"`, id))
	}
	http.ServeFile(w, r, s.store.file(id))
}

func (s *server) change(do func(int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if err := do(id); err != nil {
			s.fail(w, err)
			return
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// limiter allows 10 passwords in 5 minutes, for everybody together: the server has one owner, and behind a proxy the
// client's address cannot be trusted without more settings. Somebody who keeps guessing can delay the owner's sign-in,
// but not sessions and watches that are connected already.
type limiter struct {
	mu    sync.Mutex
	since time.Time
	count int
}

func (l *limiter) allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.since) > 5*time.Minute {
		l.since, l.count = time.Now(), 0
	}
	l.count++
	return l.count <= 10
}

func (l *limiter) reset() { l.mu.Lock(); l.count = 0; l.mu.Unlock() }
