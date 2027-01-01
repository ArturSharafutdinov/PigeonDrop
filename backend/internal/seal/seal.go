// Package seal encrypts recordings and transcripts before they are stored, and opens them when they are needed.
//
// Every account has a random 256-bit key. It encrypts with AES-256-GCM, and the ids of the account and of the recording
// are authenticated with the data, so nothing can be passed off as somebody else's or as another recording. The accounts'
// keys are in the database, encrypted with the master key, which is only in the server's environment: a copy of the
// database and of the files is useless without it. A running server does have it, so this is no protection against
// somebody who controls the server.
package seal

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/db/dbgen"
)

// KeySize is the length of the master key and of the accounts' keys.
const KeySize = 32

// magic begins everything that was encrypted here; the last byte is the version of the format. No audio format and no
// text begins with it. After it come the nonce (12 bytes) and the encrypted data with its tag (16 bytes).
const magic = "PDSEAL\x00\x01"

const nonceSize = 12

// Overhead is how much longer the encrypted form is.
const Overhead = len(magic) + nonceSize + 16

// Kind says what is encrypted, so that a text cannot be passed off as a recording.
type Kind byte

// The kinds of data.
const (
	Recording  Kind = 1
	Transcript Kind = 2
)

// ErrNoKey is returned for encrypted data on a server without ENCRYPTION_KEY.
var ErrNoKey = errors.New("the data is encrypted and ENCRYPTION_KEY is not set")

// ErrDamaged is returned for data that does not open and never will: changed, cut short, or put in the place of another.
var ErrDamaged = errors.New("the encrypted data is damaged, or belongs to another recording or account")

// master is a master key and the id the accounts' keys remember it by, which tells nothing about the key.
type master struct {
	id   []byte
	aead cipher.AEAD
}

func newMaster(key []byte) (*master, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append([]byte("pigeondrop master key id:"), key...))
	return &master{id: sum[:8], aead: aead}, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("a key must have %d bytes, not %d", KeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Sealer encrypts and opens. A nil *Sealer is valid: encryption is off, data is stored as it is.
type Sealer struct {
	db       dbgen.Querier
	current  *master
	previous *master // nil unless the master key is being replaced

	mu   sync.Mutex
	keys map[uuid.UUID]cipher.AEAD
}

// Setup prepares encryption with the master key; previous is the key before it, while it is being replaced (else nil).
// With no key it returns nil, encryption off. It fails when the database holds keys that neither master key opens:
// starting anyway would mean recordings that cannot be played, and new ones under a key nobody meant.
func Setup(ctx context.Context, db dbgen.Querier, key, previous []byte) (*Sealer, error) {
	s := &Sealer{db: db, keys: map[uuid.UUID]cipher.AEAD{}}
	var err error
	if key != nil {
		if s.current, err = newMaster(key); err != nil {
			return nil, err
		}
	}
	if previous != nil {
		if s.previous, err = newMaster(previous); err != nil {
			return nil, err
		}
	}
	rows, err := db.CountAccountKeysByMaster(ctx)
	if err != nil {
		return nil, fmt.Errorf("look at the accounts' keys: %w", err)
	}
	var unknown int64
	for _, r := range rows {
		if s.masterOf(r.MasterID) == nil {
			unknown += r.Total
		}
	}
	switch {
	case unknown > 0 && key == nil:
		return nil, fmt.Errorf("the recordings of %d account(s) are encrypted and ENCRYPTION_KEY is not set: set the key they were encrypted with", unknown)
	case unknown > 0:
		return nil, fmt.Errorf("the recordings of %d account(s) are encrypted with another ENCRYPTION_KEY: set that one, or, when replacing the key, set it as ENCRYPTION_KEY_PREVIOUS", unknown)
	case key == nil:
		return nil, nil
	}
	return s, nil
}

func (s *Sealer) masterOf(id []byte) *master {
	for _, m := range []*master{s.current, s.previous} {
		if m != nil && string(m.id) == string(id) {
			return m
		}
	}
	return nil
}

// On reports whether new data is encrypted.
func (s *Sealer) On() bool { return s != nil }

// IsSealed reports whether data has the encrypted form.
func IsSealed(data []byte) bool { return len(data) >= Overhead && string(data[:len(magic)]) == magic }

// Seal encrypts data of one recording of one account. With encryption off it returns the data as it is.
func (s *Sealer) Seal(ctx context.Context, owner, message uuid.UUID, kind Kind, plain []byte) ([]byte, error) {
	if s == nil {
		return plain, nil
	}
	aead, err := s.key(ctx, owner, true)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, Overhead+len(plain))
	out = append(out, magic...)
	return sealWith(aead, out, plain, binding(owner, message, kind))
}

// Open gives back what Seal was given. Data that was stored before encryption was switched on is returned as it is.
func (s *Sealer) Open(ctx context.Context, owner, message uuid.UUID, kind Kind, data []byte) ([]byte, error) {
	if !IsSealed(data) {
		return data, nil
	}
	if s == nil {
		return nil, ErrNoKey
	}
	aead, err := s.key(ctx, owner, false)
	if err != nil {
		return nil, err
	}
	return openWith(aead, data[len(magic):], binding(owner, message, kind))
}

// SealText is Seal for a transcript, in the form its column holds. encrypted goes into the column beside it.
func (s *Sealer) SealText(ctx context.Context, owner, message uuid.UUID, text string) (stored string, encrypted bool, err error) {
	if s == nil {
		return text, false, nil
	}
	data, err := s.Seal(ctx, owner, message, Transcript, []byte(text))
	if err != nil {
		return "", false, err
	}
	return base64.StdEncoding.EncodeToString(data), true, nil
}

// OpenText gives back what SealText was given.
func (s *Sealer) OpenText(ctx context.Context, owner, message uuid.UUID, stored string, encrypted bool) (string, error) {
	if !encrypted {
		return stored, nil
	}
	data, err := base64.StdEncoding.DecodeString(stored)
	if err != nil || !IsSealed(data) {
		return "", ErrDamaged
	}
	text, err := s.Open(ctx, owner, message, Transcript, data)
	return string(text), err
}

// binding is what is authenticated along with the data.
func binding(owner, message uuid.UUID, kind Kind) []byte {
	out := make([]byte, 0, len(magic)+1+2*len(owner))
	out = append(out, magic...)
	out = append(out, byte(kind))
	out = append(out, owner[:]...)
	return append(out, message[:]...)
}

func keyContext(owner uuid.UUID) []byte { return append([]byte("account key:"), owner[:]...) }

// sealWith appends a fresh nonce and the encrypted data to dst.
func sealWith(aead cipher.AEAD, dst, plain, with []byte) ([]byte, error) {
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("random nonce: %w", err)
	}
	return aead.Seal(append(dst, nonce...), nonce, plain, with), nil
}

func openWith(aead cipher.AEAD, data, with []byte) ([]byte, error) {
	if len(data) < nonceSize {
		return nil, ErrDamaged
	}
	plain, err := aead.Open(nil, data[:nonceSize], data[nonceSize:], with)
	if err != nil {
		return nil, ErrDamaged
	}
	return plain, nil
}

// key returns the account's key, making one if there is none and create is set.
func (s *Sealer) key(ctx context.Context, owner uuid.UUID, create bool) (cipher.AEAD, error) {
	s.mu.Lock()
	aead := s.keys[owner]
	s.mu.Unlock()
	if aead != nil {
		return aead, nil
	}

	row, err := s.db.GetAccountKey(ctx, owner)
	if errors.Is(err, pgx.ErrNoRows) && create {
		fresh := make([]byte, KeySize)
		if _, err := rand.Read(fresh); err != nil {
			return nil, fmt.Errorf("random key: %w", err)
		}
		wrapped, err := sealWith(s.current.aead, nil, fresh, keyContext(owner))
		if err != nil {
			return nil, err
		}
		if err := s.db.PutAccountKey(ctx, dbgen.PutAccountKeyParams{UserID: owner, WrappedKey: wrapped, MasterID: s.current.id, CreatedAt: time.Now()}); err != nil {
			return nil, fmt.Errorf("store the account's key: %w", err)
		}
		// Read back and not assumed: two uploads may have made the first key at once, and only one of them stays.
		row, err = s.db.GetAccountKey(ctx, owner)
		if err != nil {
			return nil, fmt.Errorf("read the account's key: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("read the account's key: %w", err)
	}

	key, err := s.unwrap(owner, row.WrappedKey, row.MasterID)
	if err != nil {
		return nil, err
	}
	if aead, err = newAEAD(key); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.keys[owner] = aead
	s.mu.Unlock()
	return aead, nil
}

func (s *Sealer) unwrap(owner uuid.UUID, wrapped, masterID []byte) ([]byte, error) {
	m := s.masterOf(masterID)
	if m == nil {
		return nil, errors.New("the account's key was encrypted with another ENCRYPTION_KEY")
	}
	key, err := openWith(m.aead, wrapped, keyContext(owner))
	if err != nil {
		return nil, fmt.Errorf("the account's key: %w", err)
	}
	return key, nil
}

// ParseKey reads a master key as it is written in the environment: 64 hexadecimal digits.
func ParseKey(text string) ([]byte, error) {
	key, err := hex.DecodeString(text)
	if err != nil || len(key) != KeySize {
		return nil, fmt.Errorf("must be %d hexadecimal digits (pigeondrop encryption new-key prints one)", 2*KeySize) // not echoed: it is a secret
	}
	return key, nil
}

// NewKey returns a fresh master key in the form ParseKey reads.
func NewKey() (string, error) {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return "", fmt.Errorf("random key: %w", err)
	}
	return hex.EncodeToString(key), nil
}
