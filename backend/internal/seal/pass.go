package seal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/db/dbgen"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/storage"
)

// Files is what the pass needs of the recordings' store; *storage.Disk is one.
type Files interface {
	Open(name string) (io.ReadSeekCloser, error)
	// Replace puts data in the place of an existing file, at once: a reader sees the old file or the new one.
	Replace(name string, data []byte) error
}

// TxFunc runs fn in one database transaction (see db.InTx).
type TxFunc func(ctx context.Context, fn func(q dbgen.Querier) error) error

// maxFileBytes bounds what is read from a file; a recording is at most 512 KiB.
const maxFileBytes = 8 << 20

// ReadFile reads a stored recording as it is on the disk.
func ReadFile(files interface {
	Open(name string) (io.ReadSeekCloser, error)
}, message uuid.UUID) ([]byte, error) {
	file, err := files.Open(storage.RecordingName(message))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("the file is over %d bytes", maxFileBytes)
	}
	return data, nil
}

const passBatch = 100

// Pass brings what is stored in line with the settings: the accounts' keys are encrypted with the
// current master key, and recordings and transcripts from the time before encryption are encrypted. It can be stopped at
// any moment and goes on the next time. One recording that cannot be dealt with is logged and left as it is.
type Pass struct {
	Sealer *Sealer
	DB     dbgen.Querier
	Tx     TxFunc
	Files  Files
	Logger *slog.Logger
}

// Run does the work at once and then every hour until ctx ends. Once is not enough: while a new version of the server
// starts, the old one may still accept a recording and store it the old way.
func (p *Pass) Run(ctx context.Context) {
	for {
		p.Once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// Once does the work and returns when it is done.
func (p *Pass) Once(ctx context.Context) {
	rewrapped, err := p.rewrap(ctx)
	if err != nil {
		p.report(ctx, err)
		return
	}
	recordings, badRecordings, err := p.each(ctx, p.plainRecordings, p.recording)
	if err != nil {
		p.report(ctx, err)
		return
	}
	texts, badTexts, err := p.each(ctx, p.plainTranscripts, p.transcript)
	if err != nil {
		p.report(ctx, err)
		return
	}
	if rewrapped+recordings+texts+badRecordings+badTexts > 0 {
		p.Logger.Info("encrypted what was stored before", "account_keys", rewrapped, "recordings", recordings, "transcripts", texts, "failed", badRecordings+badTexts)
	}
	if p.Sealer.previous != nil {
		p.Logger.Info("every account's key is encrypted with the new ENCRYPTION_KEY; ENCRYPTION_KEY_PREVIOUS can be removed")
	}
}

func (p *Pass) report(ctx context.Context, err error) {
	if ctx.Err() == nil {
		p.Logger.Error("encrypting what was stored before broke off; it goes on in an hour or at the next start", "error", err)
	}
}

func (p *Pass) rewrap(ctx context.Context) (done int, err error) {
	s := p.Sealer
	rows, err := p.DB.ListAccountKeysOfOtherMasters(ctx, s.current.id)
	if err != nil {
		return 0, fmt.Errorf("list the accounts' keys: %w", err)
	}
	for _, r := range rows {
		key, err := s.unwrap(r.UserID, r.WrappedKey, r.MasterID)
		if err != nil {
			return done, err
		}
		wrapped, err := sealWith(s.current.aead, nil, key, keyContext(r.UserID))
		if err != nil {
			return done, err
		}
		if err := p.DB.RewrapAccountKey(ctx, dbgen.RewrapAccountKeyParams{UserID: r.UserID, WrappedKey: wrapped, MasterID: s.current.id, OldMasterID: r.MasterID}); err != nil {
			return done, fmt.Errorf("store an account's key: %w", err)
		}
		done++
	}
	return done, nil
}

type item struct{ message, owner uuid.UUID }

func (p *Pass) plainRecordings(ctx context.Context, after uuid.UUID) ([]item, error) {
	rows, err := p.DB.ListPlainMessages(ctx, dbgen.ListPlainMessagesParams{After: after, MaxRows: passBatch})
	items := make([]item, 0, len(rows))
	for _, r := range rows {
		items = append(items, item{r.ID, r.UserID})
	}
	return items, err
}

func (p *Pass) plainTranscripts(ctx context.Context, after uuid.UUID) ([]item, error) {
	rows, err := p.DB.ListPlainTranscripts(ctx, dbgen.ListPlainTranscriptsParams{After: after, MaxRows: passBatch})
	items := make([]item, 0, len(rows))
	for _, r := range rows {
		items = append(items, item{r.MessageID, r.UserID})
	}
	return items, err
}

// each goes through a list in the order of ids, so that one that fails is passed by and not met again.
func (p *Pass) each(ctx context.Context, list func(context.Context, uuid.UUID) ([]item, error), do func(context.Context, item) (bool, error)) (done, failed int, err error) {
	var after uuid.UUID
	for {
		items, err := list(ctx, after)
		if err != nil {
			return done, failed, fmt.Errorf("list what to encrypt: %w", err)
		}
		if len(items) == 0 {
			return done, failed, nil
		}
		for _, it := range items {
			after = it.message
			changed, err := do(ctx, it)
			switch {
			case ctx.Err() != nil:
				return done, failed, ctx.Err()
			case err != nil:
				failed++
				p.Logger.Error("could not encrypt", "message_id", it.message, "error", err)
			case changed:
				done++
			}
		}
	}
}

func (p *Pass) recording(ctx context.Context, it item) (changed bool, err error) {
	// The key first: inside the transaction it would take a second connection.
	if _, err := p.Sealer.key(ctx, it.owner, true); err != nil {
		return false, err
	}
	err = p.Tx(ctx, func(q dbgen.Querier) error {
		if _, err := q.LockPlainMessage(ctx, it.message); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		data, err := ReadFile(p.Files, it.message)
		if err != nil {
			return fmt.Errorf("read the file: %w", err)
		}
		if IsSealed(data) {
			// Replaced by an earlier run that stopped before its commit. Only if it can be opened.
			if _, err := p.Sealer.Open(ctx, it.owner, it.message, Recording, data); err != nil {
				return err
			}
		} else {
			sealed, err := p.Sealer.Seal(ctx, it.owner, it.message, Recording, data)
			if err != nil {
				return err
			}
			if err := p.Files.Replace(storage.RecordingName(it.message), sealed); err != nil {
				return fmt.Errorf("replace the file: %w", err)
			}
		}
		changed = true
		return q.MarkMessageEncrypted(ctx, it.message)
	})
	return changed && err == nil, err
}

func (p *Pass) transcript(ctx context.Context, it item) (changed bool, err error) {
	if _, err := p.Sealer.key(ctx, it.owner, true); err != nil {
		return false, err
	}
	err = p.Tx(ctx, func(q dbgen.Querier) error {
		text, err := q.LockPlainTranscript(ctx, it.message)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		stored, _, err := p.Sealer.SealText(ctx, it.owner, it.message, *text)
		if err != nil {
			return err
		}
		changed = true
		return q.EncryptTranscript(ctx, dbgen.EncryptTranscriptParams{MessageID: it.message, Text: stored})
	})
	return changed && err == nil, err
}

// Checked is what Check found.
type Checked struct {
	Recordings, Transcripts int
	// Plain counts recordings and transcripts that are not encrypted.
	Plain int
	// Problems names each recording that could not be read, and why.
	Problems []string
}

// Check opens every recording and every transcript there is, the way the server would, and changes nothing.
func Check(ctx context.Context, db dbgen.Querier, s *Sealer, files interface {
	Open(name string) (io.ReadSeekCloser, error)
}) (Checked, error) {
	var c Checked
	var after uuid.UUID
	for {
		rows, err := db.ListMessagesToCheck(ctx, dbgen.ListMessagesToCheckParams{After: after, MaxRows: passBatch})
		if err != nil {
			return c, fmt.Errorf("list the recordings: %w", err)
		}
		if len(rows) == 0 {
			return c, nil
		}
		for _, r := range rows {
			after = r.ID
			c.Recordings++
			data, err := ReadFile(files, r.ID)
			if err == nil {
				if !IsSealed(data) {
					c.Plain++
				}
				data, err = s.Open(ctx, r.UserID, r.ID, Recording, data)
			}
			if err == nil && int64(len(data)) != r.BytesReceived {
				err = fmt.Errorf("%d bytes, %d were received", len(data), r.BytesReceived)
			}
			if err != nil {
				c.Problems = append(c.Problems, fmt.Sprintf("recording %s: %v", r.ID, err))
			}
			if r.Text == nil {
				continue
			}
			c.Transcripts++
			if !r.TextEncrypted {
				c.Plain++
			}
			if _, err := s.OpenText(ctx, r.UserID, r.ID, *r.Text, r.TextEncrypted); err != nil {
				c.Problems = append(c.Problems, fmt.Sprintf("transcript of %s: %v", r.ID, err))
			}
		}
	}
}
