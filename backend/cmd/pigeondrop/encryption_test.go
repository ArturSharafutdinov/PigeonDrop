package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/seal"
)

// Goes the operator's way: make a key, give it to the server, see that what was there gets encrypted and can be read.
func TestEncryptionFromTheFirstKeyToTheCheck(t *testing.T) {
	c := newCLI(t)
	out, _ := c.mustRun("", "encryption", "new-key")
	key := strings.TrimSpace(out)
	if _, err := seal.ParseKey(key); err != nil {
		t.Fatalf("%q: %v", out, err)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "messages"), 0o700); err != nil {
		t.Fatal(err)
	}
	id, user, device := uuid.New(), uuid.New(), uuid.New()
	file := filepath.Join(dir, "messages", id.String()+".opus")
	if err := os.WriteFile(file, []byte("OggS sound"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.pool.Exec(context.Background(), `INSERT INTO users (id, email, password_hash) VALUES ($1, 'a@example.com', 'x')`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := c.pool.Exec(context.Background(), `INSERT INTO devices (id, user_id, name, token_hash) VALUES ($1, $2, 'w', '\x01')`, device, user); err != nil {
		t.Fatal(err)
	}
	if _, err := c.pool.Exec(context.Background(), `INSERT INTO messages (id, user_id, device_id, client_message_id, format, bytes_received, has_wav)
		VALUES ($1, $2, $3, 'one', 'ogg-opus', 10, true)`, id, user, device); err != nil {
		t.Fatal(err)
	}

	pairs := map[string]string{"DATABASE_URL": c.url, "STORAGE_DIR": dir, "LOG_LEVEL": "info"}
	c.env = envOf(pairs)
	if out, _ := c.mustRun("", "encryption", "status"); !strings.Contains(out, "off") || !strings.Contains(out, "0 of 1") {
		t.Errorf("before: %s", out)
	}
	if out, _ := c.mustRun("", "encryption", "check"); !strings.Contains(out, "1 of them not encrypted, 0 problem(s)") {
		t.Errorf("before: %s", out)
	}

	pairs["ENCRYPTION_KEY"] = key
	pairs["PORT"] = strconv.Itoa(freePort(t))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var log, errOut syncBuffer
	go func() { done <- run(ctx, []string{"serve"}, c.env, nil, &log, &errOut) }()
	eventually(t, "the recording to be encrypted", func() bool {
		data, err := os.ReadFile(file)
		return err == nil && seal.IsSealed(data) && strings.Contains(log.String(), "encrypted what was stored before")
	})
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log.String()+errOut.String(), key) {
		t.Error("the key is in the log")
	}

	if out, _ := c.mustRun("", "encryption", "status"); !strings.Contains(out, "on, and the key is the right one") || !strings.Contains(out, "1 of 1") {
		t.Errorf("after: %s", out)
	}
	if out, _ := c.mustRun("", "encryption", "check"); !strings.Contains(out, "0 of them not encrypted, 0 problem(s)") {
		t.Errorf("after: %s", out)
	}

	// Without the key, or with another, nothing starts and the operator is told why.
	for name, wrong := range map[string]string{"not set": "", "another ENCRYPTION_KEY": strings.Repeat("ab", 32)} {
		pairs["ENCRYPTION_KEY"] = wrong
		for _, args := range [][]string{{"serve"}, {"encryption", "check"}, {"encryption", "status"}} {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err := run(ctx, args, c.env, nil, &log, &errOut)
			cancel()
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%v with the key %s: %v", args, name, err)
			}
		}
	}

	pairs["ENCRYPTION_KEY"] = key
	if err := os.WriteFile(file, []byte("OggS"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _, err := c.run("", "encryption", "check"); err == nil || !strings.Contains(out, id.String()) {
		t.Errorf("a cut-off recording: %s %v", out, err)
	}
	pairs["STORAGE_DIR"] = filepath.Join(dir, "typo")
	if _, _, err := c.run("", "encryption", "check"); err == nil || !strings.Contains(err.Error(), "STORAGE_DIR") {
		t.Errorf("a wrong directory: %v", err)
	}
}
