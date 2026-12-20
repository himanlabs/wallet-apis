package db

import (
	"context"
	"database/sql"
	"errors"

	"wallet-api/internal/models"
)

type WalletRepo struct {
	qEx queryExecutor
}

func (wr *WalletRepo) CreateAccount(ctx context.Context, acc models.Account) error {
	_, err := wr.qEx.ExecContext(ctx,
		`INSERT INTO accounts (id, name, balance, created_at) VALUES (?, ?, ?, ?)`,
		acc.ID, acc.Name, acc.Balance, acc.CreatedAt,
	)
	return err
}

func (wr *WalletRepo) GetAccount(ctx context.Context, id string) (models.Account, error) {
	var acc models.Account

	err := wr.qEx.QueryRowContext(ctx,
		`SELECT id, name, balance, created_at FROM accounts WHERE id = ?`, id,
	).Scan(&acc.ID, &acc.Name, &acc.Balance, &acc.CreatedAt)
	
	if errors.Is(err, sql.ErrNoRows) {
		return models.Account{}, models.ErrAccountNotFound
	}
	return acc, err
}

func (wr *WalletRepo) GetBalance(ctx context.Context, id string) (int64, error) {
	var balance int64

	err := wr.qEx.QueryRowContext(ctx,
		`SELECT balance FROM accounts WHERE id = ?`, id,
	).Scan(&balance)

	if errors.Is(err, sql.ErrNoRows) {
		return 0, models.ErrAccountNotFound
	}
	return balance, err
}

func (wr *WalletRepo) CreditBalance(ctx context.Context, id string, amount int64) error {
	_, err := wr.qEx.ExecContext(ctx,
		`UPDATE accounts SET balance = balance + ? WHERE id = ?`,
		amount, id,
	)
	return err
}

// DebitBalanceIfSufficient atomically subtracts amount only if the account
// currently holds at least that amount. It returns false when the balance is too low.

func (wr *WalletRepo) DebitBalanceIfSufficient(ctx context.Context, id string, amount int64) (bool, error) {
	res, err := wr.qEx.ExecContext(ctx,
		`UPDATE accounts SET balance = balance - ? WHERE id = ? AND balance >= ?`,
		amount, id, amount,
	)
	if err != nil {
		return false, err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return rows == 1, nil
}

func (wr *WalletRepo) InsertTransaction(ctx context.Context, tx models.Transaction) error {
	_, err := wr.qEx.ExecContext(ctx,
		`INSERT INTO transactions (id, type, from_account_id, to_account_id, amount, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		tx.ID, tx.Type, tx.FromAccountID, tx.ToAccountID, tx.Amount, tx.CreatedAt,
	)
	return err
}

func (wr *WalletRepo) GetIdempotencyKey(ctx context.Context, key string) (models.IdempotencyRecord, bool, error) {
	var rec models.IdempotencyRecord

	err := wr.qEx.QueryRowContext(ctx,
		`SELECT key, scope, request_hash, response_body, created_at FROM idempotency_keys WHERE key = ?`, key,
	).Scan(&rec.Key, &rec.Scope, &rec.RequestHash, &rec.ResponseBody, &rec.CreatedAt)
	
	if errors.Is(err, sql.ErrNoRows) {
		return models.IdempotencyRecord{}, false, nil
	}
	if err != nil {
		return models.IdempotencyRecord{}, false, err
	}
	return rec, true, nil
}

func (wr *WalletRepo) SaveIdempotencyKey(ctx context.Context, rec models.IdempotencyRecord) error {
	_, err := wr.qEx.ExecContext(ctx,
		`INSERT INTO idempotency_keys (key, scope, request_hash, response_body, created_at)
		 VALUES (?, ?, ?, ?, ?)`,
		rec.Key, rec.Scope, rec.RequestHash, rec.ResponseBody, rec.CreatedAt,
	)
	return err
}

func (wr *WalletRepo) TotalBalance(ctx context.Context) (int64, error) {
	var total int64
	
	err := wr.qEx.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(balance), 0) FROM accounts`,
	).Scan(&total)
	return total, err
}
