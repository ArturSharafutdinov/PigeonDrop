package transcribe

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/seal"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/storage"
)

func TestAnEncryptedRecordingIsRecognisedAndItsTextIsStoredEncrypted(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sealer, err := seal.Setup(ctx, e.q, bytes.Repeat([]byte{1}, seal.KeySize), nil)
	if err != nil {
		t.Fatal(err)
	}
	id := e.message()
	data, err := sealer.Seal(ctx, e.user, id, seal.Recording, tone(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.files.Replace(storage.RecordingName(id), data); err != nil {
		t.Fatal(err)
	}

	svc := says("позвони Ивану")
	if !e.once(e.worker(svc, Settings{Sealer: sealer})) || svc.Calls() != 1 || !bytes.HasPrefix(svc.wavs[0], []byte("RIFF")) {
		t.Fatalf("the service was not given the sound; log: %s", e.logs)
	}
	row := e.row(id)
	if row.State != StateDone || row.Text == nil || !row.TextEncrypted || strings.Contains(*row.Text, "Ивану") {
		t.Fatalf("%+v", row)
	}
	if text, err := sealer.OpenText(ctx, e.user, id, *row.Text, true); err != nil || text != "позвони Ивану" {
		t.Errorf("%q %v", text, err)
	}

	// The same file under another recording: given up on at once, not tried again for ever.
	other := e.message()
	if err := e.files.Replace(storage.RecordingName(other), data); err != nil {
		t.Fatal(err)
	}
	if !e.once(e.worker(svc, Settings{Sealer: sealer})) || svc.Calls() != 1 {
		t.Errorf("%d calls of the service", svc.Calls())
	}
	if row := e.row(other); row.State != StateFailed || row.ErrorCode == nil || *row.ErrorCode != string(CodeFileMissing) {
		t.Errorf("%+v", row)
	}
}
