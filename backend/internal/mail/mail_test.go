package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeSMTP is a mail server for one conversation at a time. answers replaces the answer to a command.
func fakeSMTP(t *testing.T, answers map[string]string) (port int, letters <-chan string, said func() string) {
	t.Helper()
	return fakeTLSSMTP(t, answers, nil, false)
}

// fakeTLSSMTP is fakeSMTP that speaks TLS: from the start (first), or when asked with STARTTLS.
func fakeTLSSMTP(t *testing.T, answers map[string]string, config *tls.Config, first bool) (port int, letters <-chan string, said func() string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	got, log := make(chan string, 10), make(chan string, 1000)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			if first {
				conn = tls.Server(conn, config)
			}
			say := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
			r := bufio.NewReader(conn)
			say("220 fake")
			for {
				line, err := r.ReadString('\n')
				if err != nil {
					break
				}
				line = strings.TrimSpace(line)
				log <- line
				verb, _, _ := strings.Cut(line, " ")
				if a := answers[verb]; a != "" {
					say(a)
					continue
				}
				switch verb {
				case "STARTTLS":
					say("220 go")
					conn = tls.Server(conn, config)
					r = bufio.NewReader(conn)
				case "EHLO":
					say("250-fake")
					if config != nil && !first {
						say("250-STARTTLS")
					}
					say("250 AUTH PLAIN")
				case "AUTH":
					say("235 ok")
				case "DATA":
					say("354 go")
					data, _ := textproto.NewReader(r).ReadDotBytes()
					got <- string(data)
					say("250 taken")
				case "QUIT":
					say("221 bye")
				default:
					say("250 ok")
				}
			}
			_ = conn.Close()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, got, func() string {
		var all []string
		for {
			select {
			case line := <-log:
				all = append(all, line)
			default:
				return strings.Join(all, "\n")
			}
		}
	}
}

func sender(t *testing.T, s Settings) *SMTP {
	t.Helper()
	if s.Host == "" {
		s.Host = "127.0.0.1"
	}
	s.From = "PigeonDrop <no-reply@example.com>"
	c, err := NewSMTP(s)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestALetterArrivesAsItWasWritten(t *testing.T) {
	port, letters, said := fakeSMTP(t, nil)
	c := sender(t, Settings{Port: port, Username: "user", Password: "secret"})
	want := RegisterCode("alice@example.net", "ru", "BCDF-GHJK")
	if err := c.Send(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(strings.NewReader(<-letters))
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if err != nil || strings.TrimSpace(strings.ReplaceAll(string(text), "\r\n", "\n")) != strings.TrimSpace(want.Text) {
		t.Errorf("text %q, %v", text, err)
	}
	if subject, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject")); subject != want.Subject {
		t.Errorf("subject %q", subject)
	}
	if m.Header.Get("To") != "<alice@example.net>" || !strings.Contains(m.Header.Get("From"), "<no-reply@example.com>") ||
		!strings.HasSuffix(m.Header.Get("Message-ID"), "@example.com>") || m.Header.Get("Auto-Submitted") != "auto-generated" {
		t.Errorf("headers %v", m.Header)
	}
	if _, err := m.Header.Date(); err != nil {
		t.Error(err)
	}
	conversation := said()
	for _, line := range []string{"AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00user\x00secret")), "MAIL FROM:<no-reply@example.com>", "RCPT TO:<alice@example.net>"} {
		if !strings.Contains(conversation, line) {
			t.Errorf("the client did not say %q:\n%s", line, conversation)
		}
	}
}

func TestEveryLetterExistsInBothLanguages(t *testing.T) {
	for name, letter := range map[string]func(language string) Message{
		"register": func(l string) Message { return RegisterCode("a@example.com", l, "BCDF-GHJK") },
		"reset":    func(l string) Message { return ResetCode("a@example.com", l, "BCDF-GHJK") },
		"already":  func(l string) Message { return AlreadyRegistered("a@example.com", l) },
	} {
		en, ru := letter("en"), letter("ru")
		if en.Text == ru.Text || en.Subject == ru.Subject || !strings.ContainsAny(ru.Text, "абвгде") || strings.ContainsAny(en.Text, "абвгде") {
			t.Errorf("%s: the languages are mixed up", name)
		}
		for _, m := range []Message{en, ru} {
			if strings.Contains(m.Text, "BCDF-GHJK") != (name != "already") || strings.Contains(m.Subject, "BCDF") || strings.Contains(m.Text, "{code}") || strings.Contains(m.Text, "http") {
				t.Errorf("%s: the code belongs in the text and only there, and there are no links: %+v", name, m)
			}
		}
	}
}

func TestErrorsDoNotNameTheRecipientAndTellWhetherToTryAgain(t *testing.T) {
	for answer, permanent := range map[string]bool{"550 no such user <alice@example.net>": true, "451 later, alice@example.net": false} {
		port, _, _ := fakeSMTP(t, map[string]string{"RCPT": answer})
		err := sender(t, Settings{Port: port}).Send(context.Background(), Check("alice@example.net"))
		if err == nil || strings.Contains(err.Error(), "alice") || Permanent(err) != permanent {
			t.Errorf("%s: %v, permanent %v", answer, err, Permanent(err))
		}
	}
	for _, to := range []string{"alice@example.net\r\nBcc: eve@example.net", "Alice <alice@example.net>", ""} {
		if _, err := sender(t, Settings{Port: 1}).compose(Check(to), time.Now()); err == nil {
			t.Errorf("a letter to %q", to)
		}
	}
}

// The code in a letter must not cross the internet in the clear, nor the password of the mail service.
func TestNothingIsSentToARemoteServerWithoutTLS(t *testing.T) {
	port, letters, said := fakeSMTP(t, nil)
	c := sender(t, Settings{Port: 587, Host: "example.com", Username: "user", Password: "secret"})
	c.addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	if err := c.Send(context.Background(), Check("alice@example.net")); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Errorf("sent without TLS: %v", err)
	}
	if len(letters) != 0 || strings.Contains(said(), "AUTH") {
		t.Error("something was said before TLS")
	}
}

// Both ways a mail service speaks TLS, with a certificate for example.com that only the test trusts.
func TestLettersGoOverTLS(t *testing.T) {
	web := httptest.NewTLSServer(nil) // for its certificate
	t.Cleanup(web.Close)
	trusted := x509.NewCertPool()
	trusted.AddCert(web.Certificate())
	server := &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS12}

	for _, port := range []int{465, 587} {
		for name, roots := range map[string]*x509.CertPool{"trusted": trusted, "forged": x509.NewCertPool()} {
			t.Run(strconv.Itoa(port)+" "+name, func(t *testing.T) {
				listening, letters, said := fakeTLSSMTP(t, nil, server, port == 465)
				c := sender(t, Settings{Port: port, Host: "example.com", Username: "user", Password: "secret"})
				c.addr, c.tls.RootCAs = net.JoinHostPort("127.0.0.1", strconv.Itoa(listening)), roots
				err := c.Send(context.Background(), Check("alice@example.net"))
				if name == "trusted" {
					if err != nil || len(letters) != 1 || !strings.Contains(said(), "AUTH") {
						t.Errorf("not sent: %v", err)
					}
					return
				}
				if err == nil || len(letters) != 0 || strings.Contains(said(), "AUTH") {
					t.Errorf("a server with a forged certificate was spoken to: %v", err)
				}
			})
		}
	}
}

type scripted struct {
	errs []error
	sent []string
}

func (s *scripted) Send(_ context.Context, m Message) error {
	s.sent = append(s.sent, m.To)
	err := s.errs[0]
	s.errs = s.errs[1:]
	return err
}

func TestTheOutboxTriesAgainUnlessItIsPointless(t *testing.T) {
	later, never := errors.New("connection lost"), &textproto.Error{Code: 550, Msg: "no"}
	s := &scripted{errs: []error{later, nil, never, later, later, later, nil}}
	o := NewOutbox(s, slog.New(slog.DiscardHandler), 10)
	o.pauses = []time.Duration{0, 0}
	letter := func(to string) Job {
		return func(context.Context) (*Message, error) { return &Message{To: to}, nil }
	}
	o.Add(letter("second time"))
	o.Add(letter("refused"))
	o.Add(func(context.Context) (*Message, error) { return nil, nil })
	o.Add(func(context.Context) (*Message, error) { return nil, errors.New("database") })
	o.Add(letter("given up"))
	o.Add(letter("fine"))
	o.Close()
	o.Run(context.Background()) // ends by itself when the queue is empty
	if got, want := strings.Join(s.sent, ","), "second time,second time,refused,given up,given up,given up,fine"; got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
	full := NewOutbox(s, slog.New(slog.DiscardHandler), 1)
	if !full.Add(letter("a")) || full.Add(letter("b")) {
		t.Error("a full queue must say so")
	}
}
