package httpapi

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/seal"
)

// encrypt switches encryption on for what is stored from now on.
func (e *testEnv) encrypt(t testing.TB, key byte) {
	t.Helper()
	s, err := seal.Setup(context.Background(), e.db, bytes.Repeat([]byte{key}, seal.KeySize), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.server.Sealer = s
}

func (e *testEnv) stored(t testing.TB, id string) []byte {
	t.Helper()
	data, err := seal.ReadFile(e.messages, uuid.MustParse(id))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestWithEncryptionThePersonSeesNoDifferenceAndTheDiskHoldsNoRecording(t *testing.T) {
	var woken atomic.Int32
	e := newEnvWith(t, recognition(time.Minute, &woken))
	owner := e.signUp(t, "alice@example.com")
	token, _ := e.pairDevice(t, owner, "watch")
	ogg := fixture(t, "tone.ogg")
	before := e.uploaded(t, token, "before", ogg)["id"].(string)
	wav := e.audioOf(owner, before, "?format=wav").Body.Bytes()

	e.encrypt(t, 1)
	id := e.uploaded(t, token, "after", ogg)["id"].(string)
	text, encrypted, err := e.server.Sealer.SealText(context.Background(), e.userID(t, owner), uuid.MustParse(id), "Позвони Ивану")
	if err != nil || !encrypted {
		t.Fatal(encrypted, err)
	}
	e.setQueue(t, before, `state = 'done', text = 'старый текст', engine = 'm', finished_at = now()`)
	e.setQueue(t, id, `state = 'done', text = $2, text_encrypted = true, engine = 'm', finished_at = now()`, text)

	if raw := e.stored(t, id); !seal.IsSealed(raw) || bytes.Contains(raw, []byte("OggS")) || bytes.Contains(raw, []byte("OpusHead")) {
		t.Error("the recording is on the disk in the clear")
	}
	if !bytes.Equal(e.stored(t, before), ogg) {
		t.Error("the file from before changed")
	}
	// The limit counts what the person recorded, not what encryption adds.
	if n := e.count(t, `SELECT count(*) FROM messages WHERE bytes_received = $1 AND encrypted = (id = $2)`, len(ogg), id); n != 2 {
		t.Errorf("%d rows as they should be, want 2", n)
	}

	for _, each := range []string{before, id} {
		if rec := e.audioOf(owner, each, "?format=original"); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), ogg) {
			t.Errorf("audio: %d, %d bytes", rec.Code, rec.Body.Len())
		}
		if rec := e.audioOf(owner, each, "?format=wav"); !bytes.Equal(rec.Body.Bytes(), wav) {
			t.Errorf("wav: %d, %d bytes", rec.Code, rec.Body.Len())
		}
	}
	part := e.audioOf(owner, id, "?format=original", func(r *http.Request) { r.Header.Set("Range", "bytes=4-9") })
	if part.Code != http.StatusPartialContent || !bytes.Equal(part.Body.Bytes(), ogg[4:10]) {
		t.Errorf("a part: %d %q", part.Code, part.Body.Bytes())
	}

	list := e.listMessages(owner, "").Body.String()
	if !strings.Contains(list, `"Позвони Ивану"`) || !strings.Contains(list, `"старый текст"`) {
		t.Errorf("the list: %s", list)
	}
	names, _, contents := unzip(t, e.archiveOf(owner).Body.Bytes())
	var audio, texts int
	for _, name := range names {
		switch {
		case contents[name] == string(ogg):
			audio++
		case strings.Contains(contents[name], "Позвони Ивану"), strings.Contains(contents[name], "старый текст"):
			texts++
		}
	}
	if audio != 2 || texts != 2 || len(names) != 4 {
		t.Errorf("the archive: %v", names)
	}
}

func TestARecordingPutInThePlaceOfAnotherIsNotServed(t *testing.T) {
	var woken atomic.Int32
	e := newEnvWith(t, recognition(time.Minute, &woken))
	e.encrypt(t, 1)
	ogg := fixture(t, "tone.ogg")
	alice, bob := e.signUp(t, "alice@example.com"), e.signUp(t, "bob@example.com")
	aliceToken, _ := e.pairDevice(t, alice, "watch")
	bobToken, _ := e.pairDevice(t, bob, "watch")
	secret := e.uploaded(t, aliceToken, "a", ogg)["id"].(string)
	own := e.uploaded(t, bobToken, "b", ogg)["id"].(string)
	other := e.uploaded(t, bobToken, "c", ogg)["id"].(string)

	// Somebody who can write to the disk and the database, but has no key, gives Bob Alice's recording and text.
	if err := e.messages.Replace(own+".opus", e.stored(t, secret)); err != nil {
		t.Fatal(err)
	}
	text, _, err := e.server.Sealer.SealText(context.Background(), e.userID(t, alice), uuid.MustParse(secret), "секрет Алисы")
	if err != nil {
		t.Fatal(err)
	}
	e.setQueue(t, own, `state = 'done', text = $2, text_encrypted = true, engine = 'm', finished_at = now()`, text)

	if rec := e.audioOf(bob, own, "?format=original"); rec.Code != http.StatusInternalServerError || rec.Body.Len() > 200 {
		t.Errorf("%d, %d bytes", rec.Code, rec.Body.Len())
	}
	// One text that cannot be opened does not take the list away, and nothing of it is shown.
	rec := e.listMessages(bob, "")
	if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, other) || strings.Contains(body, text) || strings.Contains(body, "секрет") {
		t.Errorf("%d %s", rec.Code, body)
	}
	// The archive leaves out what cannot be opened, says so, and has the rest.
	names, _, contents := unzip(t, e.archiveOf(bob).Body.Bytes())
	if len(names) != 2 || contents[names[1]] != string(ogg) && contents[names[0]] != string(ogg) || !strings.Contains(contents["NOT-INCLUDED.txt"], "the recording of 2026-") {
		t.Errorf("the archive: %v", names)
	}
	e.setQueue(t, other, `state = 'done', text = $2, text_encrypted = true, engine = 'm', finished_at = now()`, text)
	if names, _, contents := unzip(t, e.archiveOf(bob).Body.Bytes()); len(names) != 2 || !strings.Contains(contents["NOT-INCLUDED.txt"], "the text of the recording of 2026-") {
		t.Errorf("the archive with a damaged text: %v", names)
	}
	if logs := e.logs.String(); !strings.Contains(logs, "open a transcript") || strings.Contains(logs, "секрет") {
		t.Errorf("the log: %s", logs)
	}
}
