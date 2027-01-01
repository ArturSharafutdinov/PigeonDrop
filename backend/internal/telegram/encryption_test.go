package telegram

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/seal"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/storage"
)

func TestAnEncryptedRecordingAndItsTextArriveInTheChatOpened(t *testing.T) {
	e := newDeliveryEnv(t, DeliverySettings{})
	ctx := context.Background()
	sealer, err := seal.Setup(ctx, e.q, bytes.Repeat([]byte{1}, seal.KeySize), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.d.settings.Sealer = sealer
	user := e.user("en")
	e.link(user, 100)
	id := e.recording(user, "ogg-opus", 3000)
	data, err := sealer.Seal(ctx, user, id, seal.Recording, []byte(recordingBytes))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.files.Replace(storage.RecordingName(id), data); err != nil {
		t.Fatal(err)
	}
	text, _, err := sealer.SealText(ctx, user, id, "Call Ivan")
	if err != nil {
		t.Fatal(err)
	}
	e.transcript(id, "done", text)
	if _, err := e.pool.Exec(ctx, `UPDATE transcriptions SET text_encrypted = true`); err != nil {
		t.Fatal(err)
	}

	e.mustSend(id)
	calls := e.sender.all()
	if len(calls) != 1 || string(calls[0].Voice.Audio) != recordingBytes || !strings.Contains(calls[0].Voice.Caption, "Call Ivan") {
		t.Errorf("%+v", calls)
	}

	// The same text under another recording is not sent, the recording is; and the same file is given up on at once.
	other := e.recording(user, "ogg-opus", 3000)
	e.transcript(other, "done", text)
	if _, err := e.pool.Exec(ctx, `UPDATE transcriptions SET text_encrypted = true`); err != nil {
		t.Fatal(err)
	}
	e.mustSend(other)
	if calls := e.sender.all(); len(calls) != 2 || string(calls[1].Voice.Audio) != recordingBytes || calls[1].Voice.Caption != "" {
		t.Errorf("%+v", calls)
	}
	swapped := e.recording(user, "ogg-opus", 3000)
	if err := e.files.Replace(storage.RecordingName(swapped), data); err != nil {
		t.Fatal(err)
	}
	if row := e.mustSend(swapped); row.State != "failed" || len(e.sender.all()) != 2 {
		t.Errorf("%+v", row)
	}
}
