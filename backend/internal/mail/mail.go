// Package mail sends the server's few letters (the code that confirms an address, the code that resets a password)
// through an SMTP server, normally that of a mail service.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// Message is one letter in plain text.
type Message struct {
	To      string
	Subject string
	Text    string
}

// Settings of the SMTP server.
type Settings struct {
	Host string
	// Port 465 means TLS from the first byte; on any other the connection is upgraded with STARTTLS before anything
	// is said.
	Port               int
	Username, Password string
	// From is the sender, "Name <address>" or just the address.
	From string
	// Timeout limits the whole conversation about one letter (default 30 s).
	Timeout time.Duration
}

// SMTP sends letters, each in a connection of its own.
type SMTP struct {
	s    Settings
	from *mail.Address
	tls  *tls.Config
	// Where to connect and whether TLS comes first; tests point them at a server of their own.
	addr     string
	tlsFirst bool
}

// NewSMTP checks the settings; it does not connect.
func NewSMTP(s Settings) (*SMTP, error) {
	from, err := mail.ParseAddress(s.From)
	if err != nil {
		return nil, fmt.Errorf("the sender %q is not an address", s.From)
	}
	if s.Timeout <= 0 {
		s.Timeout = 30 * time.Second
	}
	return &SMTP{s: s, from: from, tls: &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12},
		addr: net.JoinHostPort(s.Host, strconv.Itoa(s.Port)), tlsFirst: s.Port == 465}, nil
}

// isLocal: a server on this very machine (a test, a mail catcher in development) may be spoken to without TLS.
func isLocal(host string) bool { return host == "localhost" || host == "127.0.0.1" || host == "::1" }

// Send delivers one letter to the SMTP server. An error never contains the recipient's address: it goes to the log.
func (c *SMTP) Send(ctx context.Context, m Message) error {
	if err := c.send(ctx, m); err != nil {
		return &sendError{text: strings.ReplaceAll(err.Error(), m.To, "<the recipient>"), err: err}
	}
	return nil
}

func (c *SMTP) send(ctx context.Context, m Message) error {
	data, err := c.compose(m, time.Now())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, c.s.Timeout)
	defer cancel()

	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = conn.Close() }()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	if c.tlsFirst {
		conn = tls.Client(conn, c.tls)
	}

	client, err := smtp.NewClient(conn, c.s.Host)
	if err != nil {
		return fmt.Errorf("greeting: %w", err)
	}
	if !c.tlsFirst {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(c.tls); err != nil {
				return fmt.Errorf("STARTTLS: %w", err)
			}
		} else if !isLocal(c.s.Host) {
			return errors.New("the server does not offer STARTTLS, and letters are not sent unencrypted")
		}
	}
	if c.s.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", c.s.Username, c.s.Password, c.s.Host)); err != nil {
			return fmt.Errorf("sign in: %w", err)
		}
	}
	if err := client.Mail(c.from.Address); err != nil {
		return fmt.Errorf("sender: %w", err)
	}
	if err := client.Rcpt(m.To); err != nil {
		return fmt.Errorf("recipient: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("letter: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("letter: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("letter: %w", err)
	}
	_ = client.Quit() // the letter is accepted; how the goodbye goes does not matter
	return nil
}

// compose writes the letter with its headers.
func (c *SMTP) compose(m Message, now time.Time) ([]byte, error) {
	to, err := mail.ParseAddress(m.To)
	if err != nil || to.Address != m.To {
		return nil, errors.New("the recipient is not an address") // also what keeps a line break out of the headers
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, fmt.Errorf("random message id: %w", err)
	}
	_, domain, _ := strings.Cut(c.from.Address, "@")

	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", c.from.String()},
		{"To", to.String()},
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"}, // no out-of-office replies, please
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	w := quotedprintable.NewWriter(&b)
	if _, err := w.Write([]byte(strings.ReplaceAll(m.Text, "\n", "\r\n"))); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return b.Bytes(), nil
}

type sendError struct {
	text string
	err  error
}

func (e *sendError) Error() string { return e.text }
func (e *sendError) Unwrap() error { return e.err }

// Permanent reports whether the server refused for good (a 5xx answer), so that trying again is pointless.
func Permanent(err error) bool {
	var answer *textproto.Error
	return errors.As(err, &answer) && answer.Code >= 500
}
