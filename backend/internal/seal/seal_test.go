package seal

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/db"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/db/dbgen"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/storage"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/testdb"
)

var bg = context.Background()

type env struct {
	t     *testing.T
	pool  *pgxpool.Pool
	q     *dbgen.Queries
	files *storage.Disk
	logs  *bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	files, err := storage.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pool := testdb.New(t)
	return &env{t: t, pool: pool, q: dbgen.New(pool), files: files, logs: &bytes.Buffer{}}
}

func masterKey(n byte) []byte { return bytes.Repeat([]byte{n}, KeySize) }

func (e *env) setup(key, previous []byte) *Sealer {
	e.t.Helper()
	s, err := Setup(bg, e.q, key, previous)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *env) user(email string) uuid.UUID {
	e.t.Helper()
	u, err := e.q.CreateUser(bg, dbgen.CreateUserParams{Email: email, PasswordHash: "x", Language: "en", CreatedAt: time.Now()})
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID
}

// plain stores a recording with its text the way a server without encryption does.
func (e *env) plain(owner uuid.UUID, audio, text string) uuid.UUID {
	e.t.Helper()
	d, err := e.q.CreateDevice(bg, dbgen.CreateDeviceParams{UserID: owner, Name: "watch", TokenHash: []byte(uuid.NewString()), CreatedAt: time.Now()})
	if err != nil {
		e.t.Fatal(err)
	}
	id := uuid.New()
	if _, err := e.q.InsertMessage(bg, dbgen.InsertMessageParams{ID: id, UserID: owner, DeviceID: d.ID, ClientMessageID: "a", Format: "ogg-opus", BytesReceived: int64(len(audio)), HasWav: true, ReceivedAt: time.Now()}); err != nil {
		e.t.Fatal(err)
	}
	if err := e.files.Put(storage.RecordingName(id), []byte(audio)); err != nil {
		e.t.Fatal(err)
	}
	e.exec(`INSERT INTO transcriptions (message_id, state, run_after, enqueued_at, finished_at, text) VALUES ($1, 'done', now(), now(), now(), $2)`, id, text)
	return id
}

func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(bg, query, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) pass(s *Sealer, files Files) *Pass {
	return &Pass{Sealer: s, DB: e.q, Tx: db.InTx(e.pool), Files: files, Logger: slog.New(slog.NewTextHandler(e.logs, nil))}
}

func (e *env) counts() dbgen.CountEncryptedRow {
	e.t.Helper()
	c, err := e.q.CountEncrypted(bg)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func TestWhatWasSealedOpensAndNothingElseDoes(t *testing.T) {
	e := newEnv(t)
	alice, bob, message, other := e.user("alice@example.com"), e.user("bob@example.com"), uuid.New(), uuid.New()
	s := e.setup(masterKey(1), nil)
	plain := []byte("OggS a secret recording")
	sealed, err := s.Seal(bg, alice, message, Recording, plain)
	if err != nil {
		t.Fatal(err)
	}
	if !IsSealed(sealed) || len(sealed) != len(plain)+Overhead || bytes.Contains(sealed, []byte("secret")) {
		t.Fatalf("not encrypted: %q", sealed)
	}
	again, _ := s.Seal(bg, alice, message, Recording, plain)
	if bytes.Equal(sealed, again) {
		t.Error("the same data gives the same encrypted form")
	}
	// A server started anew has nothing but the database and the master key.
	if got, err := e.setup(masterKey(1), nil).Open(bg, alice, message, Recording, sealed); err != nil || !bytes.Equal(got, plain) {
		t.Errorf("%q %v", got, err)
	}

	if _, err := s.Seal(bg, bob, message, Recording, plain); err != nil { // so that Bob has a key
		t.Fatal(err)
	}
	flipped := bytes.Clone(sealed)
	flipped[len(flipped)-1] ^= 1
	for name, open := range map[string]func() ([]byte, error){
		"another account":   func() ([]byte, error) { return s.Open(bg, bob, message, Recording, sealed) },
		"another recording": func() ([]byte, error) { return s.Open(bg, alice, other, Recording, sealed) },
		"as a transcript":   func() ([]byte, error) { return s.Open(bg, alice, message, Transcript, sealed) },
		"changed":           func() ([]byte, error) { return s.Open(bg, alice, message, Recording, flipped) },
		"cut short":         func() ([]byte, error) { return s.Open(bg, alice, message, Recording, sealed[:len(sealed)-1]) },
	} {
		if got, err := open(); err == nil {
			t.Errorf("%s: opened as %q", name, got)
		}
	}
	var off *Sealer
	if _, err := off.Open(bg, alice, message, Recording, sealed); !errors.Is(err, ErrNoKey) {
		t.Errorf("without a key: %v", err)
	}
}

func TestDataFromBeforeEncryptionAndServersWithoutItKeepWorking(t *testing.T) {
	e := newEnv(t)
	owner, id := e.user("alice@example.com"), uuid.New()
	for name, s := range map[string]*Sealer{"off": e.setup(nil, nil), "on": e.setup(masterKey(1), nil)} {
		if got, err := s.Open(bg, owner, id, Recording, []byte("OggS old")); err != nil || string(got) != "OggS old" {
			t.Errorf("%s: %q %v", name, got, err)
		}
		if got, err := s.OpenText(bg, owner, id, "an old text", false); err != nil || got != "an old text" {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	var off *Sealer
	if text, encrypted, err := off.SealText(bg, owner, id, "hello"); text != "hello" || encrypted || err != nil || off.On() {
		t.Errorf("off: %q %v %v", text, encrypted, err)
	}
	on := e.setup(masterKey(1), nil)
	for _, text := range []string{"", "Позвони Ивану", "PDSEAL\x00"} {
		stored, encrypted, err := on.SealText(bg, owner, id, text)
		if err != nil || !encrypted || (text != "" && strings.Contains(stored, text)) {
			t.Fatalf("%q: %q %v %v", text, stored, encrypted, err)
		}
		if got, err := on.OpenText(bg, owner, id, stored, true); err != nil || got != text {
			t.Errorf("%q came back as %q, %v", text, got, err)
		}
	}
	// Marked as encrypted but not: never shown as if it were the text.
	if _, err := on.OpenText(bg, owner, id, base64.StdEncoding.EncodeToString([]byte("plain")), true); err == nil {
		t.Error("a damaged text was opened")
	}
}

func TestTheServerDoesNotStartWithTheWrongMasterKey(t *testing.T) {
	e := newEnv(t)
	if _, err := e.setup(masterKey(1), nil).Seal(bg, e.user("alice@example.com"), uuid.New(), Recording, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := Setup(bg, e.q, masterKey(2), nil); err == nil || !strings.Contains(err.Error(), "ENCRYPTION_KEY_PREVIOUS") {
		t.Errorf("another key: %v", err)
	}
	if _, err := Setup(bg, e.q, nil, nil); err == nil || !strings.Contains(err.Error(), "not set") {
		t.Errorf("no key: %v", err)
	}
	e.setup(masterKey(1), nil)
	e.setup(masterKey(2), masterKey(1))
}

func TestManyFirstRecordingsAtOnceShareOneKey(t *testing.T) {
	e := newEnv(t)
	owner := e.user("alice@example.com")
	var wg sync.WaitGroup
	sealed := make([][]byte, 8)
	id := uuid.New()
	for i := range sealed {
		wg.Go(func() {
			s, err := Setup(bg, e.q, masterKey(1), nil) // each like a server of its own
			if err == nil {
				sealed[i], err = s.Seal(bg, owner, id, Recording, []byte("x"))
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	s := e.setup(masterKey(1), nil)
	for _, data := range sealed {
		if _, err := s.Open(bg, owner, id, Recording, data); err != nil {
			t.Error(err)
		}
	}
}

func TestThePassEncryptsWhatWasStoredBefore(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.user("alice@example.com"), e.user("bob@example.com")
	a, b := e.plain(alice, "OggS alice", "the text of alice"), e.plain(bob, "OggS bob", "")
	gone := e.plain(bob, "OggS lost", "the text of a lost file")
	if err := e.files.Remove(storage.RecordingName(gone)); err != nil {
		t.Fatal(err)
	}
	half := e.plain(alice, "OggS half", "half done")
	s := e.setup(masterKey(1), nil)
	// An earlier run replaced this file and was stopped before it could say so.
	data, _ := s.Seal(bg, alice, half, Recording, []byte("OggS half"))
	if err := e.files.Replace(storage.RecordingName(half), data); err != nil {
		t.Fatal(err)
	}

	e.pass(s, e.files).Once(bg)
	if c := e.counts(); c.RecordingsEncrypted != 3 || c.TranscriptsEncrypted != 4 {
		t.Errorf("%+v\n%s", c, e.logs)
	}
	if !strings.Contains(e.logs.String(), gone.String()) || strings.Contains(e.logs.String(), "text of") {
		t.Errorf("the log: %s", e.logs)
	}
	for id, want := range map[uuid.UUID]string{a: "OggS alice", b: "OggS bob", half: "OggS half"} {
		raw, err := ReadFile(e.files, id)
		if err != nil || !IsSealed(raw) {
			t.Errorf("%s is not encrypted on the disk: %q %v", want, raw, err)
		}
	}
	var dump string
	if err := e.pool.QueryRow(bg, `SELECT string_agg(t::text, ' ') FROM transcriptions t`).Scan(&dump); err != nil || strings.Contains(dump, "text of") {
		t.Errorf("a text is still in the clear: %s %v", dump, err)
	}

	// Everything opens, and the check finds the one that is lost.
	c, err := Check(bg, e.q, s, e.files)
	if err != nil || c.Recordings != 4 || c.Transcripts != 4 || c.Plain != 0 || len(c.Problems) != 1 || !strings.Contains(c.Problems[0], gone.String()) {
		t.Errorf("%+v %v", c, err)
	}
	// A second run has nothing to do.
	before, _ := ReadFile(e.files, a)
	e.pass(s, e.files).Once(bg)
	if after, _ := ReadFile(e.files, a); !bytes.Equal(before, after) {
		t.Error("an encrypted file was encrypted again")
	}
}

// slowFiles lets a test do something at the moment a file is about to be replaced.
type slowFiles struct {
	*storage.Disk
	before func()
}

func (f slowFiles) Replace(name string, data []byte) error {
	f.before()
	return f.Disk.Replace(name, data)
}

// A recording deleted at the very moment it is being encrypted must not come back as a file without a row.
func TestThePassDoesNotBringBackADeletedRecording(t *testing.T) {
	e := newEnv(t)
	owner := e.user("alice@example.com")
	id := e.plain(owner, "OggS", "text")
	deleted := make(chan error, 1)
	files := slowFiles{e.files, func() {
		go func() { // what the server does: the row, and when that is committed the file
			_, err := e.q.DeleteMessage(bg, dbgen.DeleteMessageParams{ID: id, UserID: owner})
			if err == nil {
				err = e.files.Remove(storage.RecordingName(id))
			}
			deleted <- err
		}()
		time.Sleep(200 * time.Millisecond) // the deletion waits for the lock; without one it would be done by now
	}}
	e.pass(e.setup(masterKey(1), nil), files).Once(bg)
	if err := <-deleted; err != nil {
		t.Error(err)
	}
	if left, _ := e.files.List(); len(left) != 0 {
		t.Errorf("files left: %v", left)
	}
}

func TestTheMasterKeyCanBeReplaced(t *testing.T) {
	e := newEnv(t)
	owner := e.user("alice@example.com")
	id := e.plain(owner, "OggS alice", "the text")
	e.pass(e.setup(masterKey(1), nil), e.files).Once(bg)
	raw, _ := ReadFile(e.files, id)

	both := e.setup(masterKey(2), masterKey(1))
	if got, err := both.Open(bg, owner, id, Recording, raw); err != nil || string(got) != "OggS alice" { // before the pass
		t.Errorf("%q %v", got, err)
	}
	e.pass(both, e.files).Once(bg)
	if got, err := e.setup(masterKey(2), nil).Open(bg, owner, id, Recording, raw); err != nil || string(got) != "OggS alice" {
		t.Errorf("with the new key alone: %q %v", got, err)
	}
	if _, err := Setup(bg, e.q, masterKey(1), nil); err == nil {
		t.Error("the old key still opens the accounts' keys")
	}
	if after, _ := ReadFile(e.files, id); !bytes.Equal(raw, after) {
		t.Error("replacing the master key must not touch the recordings")
	}
	if !strings.Contains(e.logs.String(), "can be removed") {
		t.Errorf("the operator is not told: %s", e.logs)
	}
}

func TestKeysAreReadStrictly(t *testing.T) {
	text, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if key, err := ParseKey(text); err != nil || len(key) != KeySize {
		t.Errorf("%v", err)
	}
	for _, bad := range []string{"", "secret", text[:62], text + "00", "z" + text[1:]} {
		if _, err := ParseKey(bad); err == nil || (bad != "" && strings.Contains(err.Error(), bad)) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
