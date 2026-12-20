package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"wallet-api/internal/db"
	"wallet-api/internal/models"
)


type WalletService struct {
	dbStore *db.DB
}

func NewWalletService(db *db.DB) *WalletService {
	return &WalletService{dbStore: db}
}

func (s *WalletService) CreateAccount(ctx context.Context, name, idempotencyKey string) (models.Account, bool, error) {
	name = strings.TrimSpace(name)
	const scope = "POST /accounts"
	reqHash := hashRequest("create_account", name)

	var (
		account  models.Account
		replayed bool
	)

	err := s.dbStore.WithTx(ctx, func(repo *db.WalletRepo) error {
		if idempotencyKey != "" {
			found, err := loadIdempotency(ctx, repo, idempotencyKey, scope, reqHash, &account)
			if err != nil {
				return err
			}
			if found {
				replayed = true
				return nil
			}
		}

		id, err := newID("acc")
		if err != nil {
			return err
		}
		account = models.Account{
			ID:        id,
			Name:      name,
			Balance:   0,
			CreatedAt: nowUTC(),
		}

		if err := repo.CreateAccount(ctx, account); err != nil {
			return err
		}
		if idempotencyKey != "" {
			return storeIdempotency(ctx, repo, idempotencyKey, scope, reqHash, account, account.CreatedAt)
		}
		return nil
	})
	if err != nil {
		return models.Account{}, false, err
	}
	return account, replayed, nil
}

func (s *WalletService) GetAccount(ctx context.Context, id string) (models.Account, error) {
	return s.dbStore.Repo().GetAccount(ctx, id)
}

func (s *WalletService) TotalBalance(ctx context.Context) (int64, error) {
	return s.dbStore.Repo().TotalBalance(ctx)
}

func (s *WalletService) Deposit(ctx context.Context, accountID string, amount int64, idempotencyKey string) (models.DepositResult, bool, error) {
	if amount <= 0 {
		return models.DepositResult{}, false, models.ErrInvalidAmount
	}

	scope := "POST /accounts/" + accountID + "/deposits"
	reqHash := hashRequest("deposit", accountID, amount)

	var (
		result   models.DepositResult
		replayed bool
	)

	err := s.dbStore.WithTx(ctx, func(repo *db.WalletRepo) error {
		if idempotencyKey != "" {
			found, err := loadIdempotency(ctx, repo, idempotencyKey, scope, reqHash, &result)
			if err != nil {
				return err
			}
			if found {
				replayed = true
				return nil
			}
		}

		currentBalance, err := repo.GetBalance(ctx, accountID)
		if err != nil {
			return err
		}
		if currentBalance > math.MaxInt64-amount {
			return models.ErrAmountOverflow
		}

		if err := repo.CreditBalance(ctx, accountID, amount); err != nil {
			return err
		}

		txID, err := newID("tx")
		if err != nil {
			return err
		}
		now := nowUTC()

		if err := repo.InsertTransaction(ctx, models.Transaction{
			ID:          txID,
			Type:        models.TransactionDeposit,
			ToAccountID: accountID,
			Amount:      amount,
			CreatedAt:   now,
		}); err != nil {
			return err
		}

		result = models.DepositResult{
			TransactionID: txID,
			AccountID:     accountID,
			Amount:        amount,
			Balance:       currentBalance + amount,
			CreatedAt:     now,
		}

		if idempotencyKey != "" {
			return storeIdempotency(ctx, repo, idempotencyKey, scope, reqHash, result, now)
		}
		return nil
	})
	if err != nil {
		return models.DepositResult{}, false, err
	}
	return result, replayed, nil
}

func (s *WalletService) Transfer(ctx context.Context, fromID, toID string, amount int64, idempotencyKey string) (models.TransferResult, bool, error) {
	if fromID == "" || toID == "" {
		return models.TransferResult{}, false, models.ErrMissingAccountID
	}
	if fromID == toID {
		return models.TransferResult{}, false, models.ErrSelfTransfer
	}
	if amount <= 0 {
		return models.TransferResult{}, false, models.ErrInvalidAmount
	}

	const scope = "POST /transfers"
	reqHash := hashRequest("transfer", fromID, toID, amount)

	var (
		result   models.TransferResult
		replayed bool
	)

	err := s.dbStore.WithTx(ctx, func(repo *db.WalletRepo) error {
		if idempotencyKey != "" {
			found, err := loadIdempotency(ctx, repo, idempotencyKey, scope, reqHash, &result)
			if err != nil {
				return err
			}
			if found {
				replayed = true
				return nil
			}
		}

		fromBalance, err := repo.GetBalance(ctx, fromID)
		if err != nil {
			return err
		}
		toBalance, err := repo.GetBalance(ctx, toID)
		if err != nil {
			return err
		}
		if toBalance > math.MaxInt64-amount {
			return models.ErrAmountOverflow
		}

		debited, err := repo.DebitBalanceIfSufficient(ctx, fromID, amount)
		if err != nil {
			return err
		}
		if !debited {
			return models.ErrInsufficientFunds
		}

		if err := repo.CreditBalance(ctx, toID, amount); err != nil {
			return err
		}

		txID, err := newID("tx")
		if err != nil {
			return err
		}
		now := nowUTC()
		from := fromID

		if err := repo.InsertTransaction(ctx, models.Transaction{
			ID:            txID,
			Type:          models.TransactionTransfer,
			FromAccountID: &from,
			ToAccountID:   toID,
			Amount:        amount,
			CreatedAt:     now,
		}); err != nil {
			return err
		}

		result = models.TransferResult{
			TransactionID: txID,
			FromAccountID: fromID,
			ToAccountID:   toID,
			Amount:        amount,
			FromBalance:   fromBalance - amount,
			ToBalance:     toBalance + amount,
			CreatedAt:     now,
		}

		if idempotencyKey != "" {
			return storeIdempotency(ctx, repo, idempotencyKey, scope, reqHash, result, now)
		}
		return nil
	})
	if err != nil {
		return models.TransferResult{}, false, err
	}
	return result, replayed, nil
}

func loadIdempotency(ctx context.Context, repo *db.WalletRepo, key, scope, reqHash string, dst any) (bool, error) {
	rec, found, err := repo.GetIdempotencyKey(ctx, key)
	if err != nil || !found {
		return false, err
	}
	if rec.Scope != scope || rec.RequestHash != reqHash {
		return false, models.ErrIdempotencyConflict
	}
	if err := json.Unmarshal([]byte(rec.ResponseBody), dst); err != nil {
		return false, fmt.Errorf("decode stored idempotency response: %w", err)
	}
	return true, nil
}

func storeIdempotency(ctx context.Context, repo *db.WalletRepo, key, scope, reqHash string, payload any, createdAt string) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode idempotency response: %w", err)
	}
	return repo.SaveIdempotencyKey(ctx, models.IdempotencyRecord{
		Key:          key,
		Scope:        scope,
		RequestHash:  reqHash,
		ResponseBody: string(body),
		CreatedAt:    createdAt,
	})
}

func hashRequest(parts ...any) string {
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func newID(prefix string) (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b[:]), nil
}

func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
