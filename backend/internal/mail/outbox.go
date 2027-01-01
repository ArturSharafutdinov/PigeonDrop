package mail

import (
	"context"
	"log/slog"
	"time"
)

// Sender is what the outbox sends with; *SMTP is one.
type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Job prepares a letter: nil means that there is nothing to send. The work that depends on whether an address has an
// account is done here and not in the request, so that the time a request takes does not tell.
type Job func(ctx context.Context) (*Message, error)

// Outbox sends letters one after another in the background. It is kept in memory: letters that are waiting when the
// process is killed are lost, and the person asks for the code again.
type Outbox struct {
	sender Sender
	logger *slog.Logger
	jobs   chan Job
	// pauses before the second and the third attempt.
	pauses []time.Duration
}

// NewOutbox makes an outbox for up to size waiting letters.
func NewOutbox(sender Sender, logger *slog.Logger, size int) *Outbox {
	return &Outbox{sender: sender, logger: logger, jobs: make(chan Job, size), pauses: []time.Duration{2 * time.Second, 10 * time.Second}}
}

// Add puts a job in the queue, and reports false when the queue is full.
func (o *Outbox) Add(job Job) bool {
	select {
	case o.jobs <- job:
		return true
	default:
		return false
	}
}

// Close says that no more jobs will come: Run ends when the queue is empty.
func (o *Outbox) Close() { close(o.jobs) }

// Run sends until Close or until ctx ends.
func (o *Outbox) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job, ok := <-o.jobs:
			if !ok {
				return
			}
			o.do(ctx, job)
		}
	}
}

func (o *Outbox) do(ctx context.Context, job Job) {
	m, err := job(ctx)
	if err != nil {
		o.logger.Error("prepare an email", "error", err)
		return
	}
	if m == nil {
		return
	}
	for attempt := 0; ; attempt++ {
		if err = o.sender.Send(ctx, *m); err == nil {
			o.logger.Info("email sent", "attempts", attempt+1)
			return
		}
		if Permanent(err) || attempt == len(o.pauses) || ctx.Err() != nil {
			o.logger.Error("email not sent", "attempts", attempt+1, "error", err)
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(o.pauses[attempt]):
		}
	}
}
