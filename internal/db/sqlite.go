package db

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

type queryExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type DB struct {
	sql *sql.DB
}

func InitSQLite(dbPath string) (*DB, error) {
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)

	pragmas := []string{
		`PRAGMA foreign_keys = ON`,
		`PRAGMA busy_timeout = 5000`,
		`PRAGMA journal_mode = WAL`,
		`PRAGMA synchronous = FULL`,
	}
	for _, p := range pragmas {
		if _, err := conn.Exec(p); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("exec %q: %w", p, err)
		}
	}

	if err := migrate(conn); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}

	return &DB{sql: conn}, nil
}

func (d *DB) Close() error {
	return d.sql.Close()
}

// Repo returns a repository bound to the connection pool for non-transactional reads.
func (d *DB) Repo() *WalletRepo {
	return &WalletRepo{qEx: d.sql}
}

func (d *DB) WithTx(ctx context.Context, fn func(repo *WalletRepo) error) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(&WalletRepo{qEx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

func migrate(conn *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	id            TEXT PRIMARY KEY,
	name          TEXT NOT NULL DEFAULT '',
	balance    INTEGER NOT NULL DEFAULT 0 CHECK (balance >= 0),
	created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS transactions (
	id              TEXT PRIMARY KEY,
	type            TEXT NOT NULL CHECK (type IN ('deposit', 'transfer')),
	from_account_id TEXT REFERENCES accounts(id),
	to_account_id   TEXT NOT NULL REFERENCES accounts(id),
	amount          INTEGER NOT NULL CHECK (amount > 0),
	created_at      TEXT NOT NULL,
	CHECK (
		(type = 'deposit'  AND from_account_id IS NULL) OR
		(type = 'transfer' AND from_account_id IS NOT NULL AND from_account_id <> to_account_id)
	)
);

CREATE TABLE IF NOT EXISTS idempotency_keys (
	key           TEXT PRIMARY KEY,
	scope         TEXT NOT NULL,
	request_hash  TEXT NOT NULL,
	response_body TEXT NOT NULL,
	created_at    TEXT NOT NULL
);
`
	_, err := conn.Exec(schema)
	return err
}
