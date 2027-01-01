package transcribe

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// as makes the next recordings those of another person.
func (e *env) as(email string) {
	e.t.Helper()
	ctx := context.Background()
	if err := e.pool.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ($1, 'x') RETURNING id`, email).Scan(&e.user); err != nil {
		e.t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO devices (user_id, name, token_hash) VALUES ($1, 'watch', $2) RETURNING id`, e.user, []byte(uuid.NewString())).Scan(&e.device); err != nil {
		e.t.Fatal(err)
	}
}

func TestAccountsTakeTurns(t *testing.T) {
	e := newEnv(t)
	owner := map[uuid.UUID]string{}
	var order []uuid.UUID
	record := func(name string, n int) {
		for range n {
			owner[e.message()] = name
			e.clock.Advance(time.Millisecond)
		}
	}
	record("a", 5) // a busy watch first, and two people who come after it
	e.as("bob@example.com")
	record("b", 2)
	e.as("carol@example.com")
	record("c", 1)

	w := e.worker(says("x"), Settings{})
	done := map[uuid.UUID]bool{}
	for e.once(w) {
		e.clock.Advance(time.Second)
		for id := range owner {
			if !done[id] && e.row(id).State == StateDone {
				done[id] = true
				order = append(order, id)
			}
		}
	}
	var got strings.Builder
	for _, id := range order {
		got.WriteString(owner[id])
	}
	if got.String() != "abcabaaa" {
		t.Errorf("the turns: %s", got.String())
	}
}

func TestWhatIsOverTheDailyLimitWaitsForTomorrowAndOthersDoNot(t *testing.T) {
	e := newEnv(t)
	svc := says("x")
	// How long the recording is for the model.
	first := e.message()
	w := e.worker(svc, Settings{})
	e.once(w)
	length := time.Duration(audioMs(svc.wavs[0])) * time.Millisecond
	if length < time.Second/2 {
		t.Fatalf("the test recording is %s", length)
	}

	w = e.worker(svc, Settings{DailyAudio: 2 * length})
	ids := []uuid.UUID{first, e.message(), e.message(), e.message()}
	if !e.once(w) { // the second of today reaches the limit
		t.Fatal("under the limit, and not taken")
	}
	if e.once(w) {
		t.Fatal("over the limit, and taken")
	}
	// Deleting what was recognized does not give the minutes back.
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM messages WHERE id = $1`, first); err != nil {
		t.Fatal(err)
	}
	if e.once(w) {
		t.Fatal("deleting a recording gave its minutes back")
	}
	waiting := 0
	for _, id := range ids[1:] {
		if row := e.row(id); row.State == StatePending && row.Attempts == 0 {
			waiting++
		}
	}
	if waiting != 2 {
		t.Errorf("%d recordings wait, want 2", waiting)
	}

	alice := e.user
	e.as("bob@example.com")
	e.message()
	if !e.once(w) {
		t.Error("somebody else's recording waits too")
	}
	e.user = alice

	e.clock.Advance(24 * time.Hour)
	for range 2 {
		if !e.once(w) {
			t.Error("the next day does not begin anew")
		}
	}
	if e.once(w) {
		t.Error("nothing was left, and something was taken")
	}
}

func TestOnlyTheModelsWorkCountsTowardsTheDay(t *testing.T) {
	e := newEnv(t)
	used := func() (ms int64) {
		if err := e.pool.QueryRow(context.Background(), `SELECT audio_ms FROM recognition_accounts WHERE user_id = $1`, e.user).Scan(&ms); err != nil {
			t.Fatal(err)
		}
		return ms
	}
	e.message()
	for _, kind := range []Kind{Unavailable, Busy} {
		e.once(e.worker(failing(scriptedError(kind, 0)), Settings{}))
		e.clock.Advance(time.Hour)
	}
	if n := used(); n != 0 {
		t.Errorf("%d ms counted for a service that did nothing", n)
	}
	e.once(e.worker(failing(scriptedError(Failed, 0)), Settings{}))
	if used() == 0 {
		t.Error("an attempt that kept the model busy was not counted")
	}
}
