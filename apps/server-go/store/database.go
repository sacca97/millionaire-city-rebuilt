package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// The schema is shared with every earlier server, so old save files keep working.
const schema = `
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY,
  ext_id TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  user_id INTEGER PRIMARY KEY,
  token TEXT NOT NULL,
  sync INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  FOREIGN KEY (user_id) REFERENCES users(id)
);
CREATE TABLE IF NOT EXISTS save_documents (
  user_id INTEGER NOT NULL,
  tag TEXT NOT NULL,
  json TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (user_id, tag),
  FOREIGN KEY (user_id) REFERENCES users(id)
);
CREATE TABLE IF NOT EXISTS meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at TEXT NOT NULL
);`

// database is one SQLite connection; everything runs on it, inside the transaction of the current batch.
type database struct {
	pool *sql.DB
	conn *sql.Conn
	path string
}

func openDatabase(path string) (*database, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed // C:/...
	}
	pool, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: slashed}).String())
	if err != nil {
		return nil, err
	}
	conn, err := pool.Conn(context.Background())
	if err != nil {
		pool.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	db := &database{pool, conn, path}
	setup := []string{"PRAGMA busy_timeout = 5000", "PRAGMA journal_mode = WAL"}
	if strings.EqualFold(os.Getenv("MCITY_SQLITE_SYNCHRONOUS"), "normal") {
		// No fsync per commit: never corrupts, but a power cut can lose the last few commits.
		setup = append(setup, "PRAGMA synchronous = NORMAL")
	}
	for _, stmt := range append(setup, schema) {
		if err := db.exec(stmt); err != nil {
			db.close()
			return nil, fmt.Errorf("open %s: %w", path, err)
		}
	}
	return db, nil
}

func (db *database) close() error { return errors.Join(db.conn.Close(), db.pool.Close()) }

func (db *database) exec(query string, args ...any) error {
	_, err := db.conn.ExecContext(context.Background(), query, args...)
	return err
}

// row reads one row; found is false when there is none.
func (db *database) row(query string, args []any, dest ...any) (found bool, err error) {
	err = db.conn.QueryRowContext(context.Background(), query, args...).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (db *database) rollback() {
	if err := db.exec("ROLLBACK"); err != nil && !strings.Contains(err.Error(), "no transaction is active") {
		log.Printf("[mcity] rollback failed: %v", err)
	}
}

var unsafeInName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// backup copies the database, including what the current batch wrote so far, to backups/ next to it.
func (db *database) backup(reason string) (string, error) {
	dir := filepath.Join(filepath.Dir(db.path), "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := strings.TrimSuffix(filepath.Base(db.path), filepath.Ext(db.path))
	stamp := strings.NewReplacer("-", "", ":", "", ".", "", "T", "", "Z", "").Replace(isoNow())
	stem := filepath.Join(dir, base+"-"+stamp+"-"+strings.Trim(unsafeInName.ReplaceAllString(reason, "-"), "-"))
	path := stem + ".sqlite"
	for n := 1; ; n++ {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
		path = fmt.Sprintf("%s-%d.sqlite", stem, n)
	}
	// VACUUM can't run inside a transaction.
	if err := db.exec("COMMIT"); err != nil {
		return "", err
	}
	err := db.exec("VACUUM INTO ?", path)
	return path, errors.Join(err, db.exec("BEGIN IMMEDIATE"))
}

func isoNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }
