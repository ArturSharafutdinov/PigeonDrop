package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// store keeps everything in one folder: the database (server.db) and the recordings (recordings/<id>.ogg).
// Secrets that the server hands out (sessions, watch tokens) are stored only as hashes.
type store struct {
	db  *sql.DB
	dir string
}

const schema = `
CREATE TABLE IF NOT EXISTS owner (id INTEGER PRIMARY KEY CHECK (id = 1), password TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (hash BLOB PRIMARY KEY, expires INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS watches (
  id INTEGER PRIMARY KEY AUTOINCREMENT, hash BLOB NOT NULL UNIQUE, created INTEGER NOT NULL, used INTEGER);
CREATE TABLE IF NOT EXISTS recordings (
  id INTEGER PRIMARY KEY AUTOINCREMENT, watch INTEGER NOT NULL, message_id TEXT NOT NULL,
  size INTEGER NOT NULL, received INTEGER NOT NULL, UNIQUE (watch, message_id));
`

func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "recordings"), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, "server.db"))+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one person's server: no need for concurrent writers
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	return &store{db: db, dir: dir}, nil
}

// newSecret returns a random secret of 256 bits that is safe in an address and in a header.
func newSecret() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails (crypto/rand ends the program instead)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hash(secret string) []byte { h := sha256.Sum256([]byte(secret)); return h[:] }

func (s *store) password() (string, error) {
	var p string
	err := s.db.QueryRow(`SELECT password FROM owner`).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return p, err
}

// setFirstPassword reports false if there is a password already: the setup page works once.
func (s *store) setFirstPassword(encoded string) (bool, error) {
	r, err := s.db.Exec(`INSERT INTO owner (id, password) VALUES (1, ?) ON CONFLICT DO NOTHING`, encoded)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}

func (s *store) newSession(life time.Duration) (string, error) {
	secret, now := newSecret(), time.Now()
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE expires < ?`, now.Unix()); err != nil {
		return "", err
	}
	_, err := s.db.Exec(`INSERT INTO sessions (hash, expires) VALUES (?, ?)`, hash(secret), now.Add(life).Unix())
	return secret, err
}

func (s *store) validSession(secret string) bool {
	var one int
	return s.db.QueryRow(`SELECT 1 FROM sessions WHERE hash = ? AND expires > ?`, hash(secret), time.Now().Unix()).Scan(&one) == nil
}

func (s *store) endSession(secret string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE hash = ?`, hash(secret))
	return err
}

type watch struct {
	ID      int64
	Created time.Time
	Used    time.Time // zero: never
}

func (s *store) newWatch() (string, error) {
	token := "pds_" + newSecret()
	_, err := s.db.Exec(`INSERT INTO watches (hash, created) VALUES (?, ?)`, hash(token), time.Now().Unix())
	return token, err
}

// watchByToken returns 0 for a token that is unknown or was taken back.
func (s *store) watchByToken(token string) (int64, error) {
	var id int64
	err := s.db.QueryRow(`UPDATE watches SET used = ? WHERE hash = ? RETURNING id`, time.Now().Unix(), hash(token)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (s *store) watches() ([]watch, error) {
	rows, err := s.db.Query(`SELECT id, created, COALESCE(used, 0) FROM watches ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []watch
	for rows.Next() {
		var w watch
		var created, used int64
		if err := rows.Scan(&w.ID, &created, &used); err != nil {
			return nil, err
		}
		w.Created = time.Unix(created, 0)
		if used > 0 {
			w.Used = time.Unix(used, 0)
		}
		list = append(list, w)
	}
	return list, rows.Err()
}

func (s *store) removeWatch(id int64) error {
	_, err := s.db.Exec(`DELETE FROM watches WHERE id = ?`, id)
	return err
}

type recording struct {
	ID       int64
	Size     int64
	Received time.Time
}

func (s *store) file(id int64) string {
	return filepath.Join(s.dir, "recordings", fmt.Sprintf("%d.ogg", id))
}

// add stores a recording once: the watch repeats one whose confirmation was lost, and gets the same answer.
// The row is committed only after the file is complete, so a listed recording always has its file.
func (s *store) add(watchID int64, messageID string, audio []byte) (id int64, duplicate bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	err = tx.QueryRow(`SELECT id FROM recordings WHERE watch = ? AND message_id = ?`, watchID, messageID).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	err = tx.QueryRow(`INSERT INTO recordings (watch, message_id, size, received) VALUES (?, ?, ?, ?) RETURNING id`,
		watchID, messageID, len(audio), time.Now().Unix()).Scan(&id)
	if err != nil {
		return 0, false, err
	}
	if err := writeFile(s.file(id), audio); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		os.Remove(s.file(id))
		return 0, false, err
	}
	return id, false, nil
}

func writeFile(name string, data []byte) error {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

func (s *store) recordings() ([]recording, error) {
	rows, err := s.db.Query(`SELECT id, size, received FROM recordings ORDER BY id DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []recording
	for rows.Next() {
		var r recording
		var received int64
		if err := rows.Scan(&r.ID, &r.Size, &received); err != nil {
			return nil, err
		}
		r.Received = time.Unix(received, 0)
		list = append(list, r)
	}
	return list, rows.Err()
}

func (s *store) removeRecording(id int64) error {
	if err := os.Remove(s.file(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM recordings WHERE id = ?`, id)
	return err
}
