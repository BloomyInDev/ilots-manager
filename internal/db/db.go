package db

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"strings"

	"github.com/jmoiron/sqlx"
	sqlite "modernc.org/sqlite"

	"github.com/bloomyindev/ilots-manager/migrations"
)

// DB keeps writes on a single connection so SQLite never returns SQLITE_BUSY between our own writers.
type DB struct {
	read  *sqlx.DB
	write *sqlx.DB
}

// dsnPragmas: WAL lets readers run beside the writer; busy_timeout covers a checkpoint.
const dsnPragmas = "?_pragma=journal_mode(WAL)" +
	"&_pragma=foreign_keys(1)" +
	"&_pragma=busy_timeout(10000)" +
	"&_pragma=synchronous(NORMAL)"

const (
	sqliteConstraintPrimaryKey = 1555
	sqliteConstraintUnique     = 2067
)

func sqliteCode(err error) int {
	var se *sqlite.Error
	if errors.As(err, &se) {
		return se.Code()
	}
	return 0
}

func Open(path string) (*DB, error) {
	write, err := sqlx.Connect("sqlite", path+dsnPragmas+"&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("connect sqlite writer: %w", err)
	}
	write.SetMaxOpenConns(1)

	read, err := sqlx.Connect("sqlite", path+dsnPragmas)
	if err != nil {
		_ = write.Close()
		return nil, fmt.Errorf("connect sqlite readers: %w", err)
	}
	read.SetMaxOpenConns(4)

	db := &DB{read: read, write: write}
	if err := db.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Close() error {
	return errors.Join(db.read.Close(), db.write.Close())
}

func (db *DB) migrate() error {
	if _, err := db.write.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)

	for _, name := range names {
		var applied int
		if err := db.write.Get(&applied, `SELECT COUNT(*) FROM schema_migrations WHERE name = ?`, name); err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if applied > 0 {
			continue
		}
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		if err := db.applyMigration(name, string(body)); err != nil {
			return err
		}
		slog.Info("migration applied", "name", name)
	}
	return nil
}

// fkOffMarker opens a migration that rebuilds a table: foreign keys must be off around it, or
// dropping the old table would cascade into its children. They are checked before commit.
const fkOffMarker = "-- ilots: foreign_keys=off"

func (db *DB) applyMigration(name, body string) (err error) {
	if strings.HasPrefix(body, fkOffMarker) {
		if _, err := db.write.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
			return err
		}
		defer func() {
			if _, e := db.write.Exec(`PRAGMA foreign_keys = ON`); e != nil && err == nil {
				err = e
			}
		}()
	}
	tx, err := db.write.Beginx()
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", name, err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.Exec(body); err != nil {
		return fmt.Errorf("apply migration %s: %w", name, err)
	}
	var broken int
	if err = tx.Get(&broken, `SELECT COUNT(*) FROM pragma_foreign_key_check`); err != nil {
		return fmt.Errorf("check migration %s: %w", name, err)
	}
	if broken > 0 {
		return fmt.Errorf("migration %s leaves %d broken foreign keys", name, broken)
	}
	if _, err = tx.Exec(`INSERT INTO schema_migrations (name) VALUES (?)`, name); err != nil {
		return fmt.Errorf("record migration %s: %w", name, err)
	}
	return tx.Commit()
}
