package models

import "errors"

var (
	ErrAccountNotFound     = errors.New("account not found")
	ErrInsufficientFunds   = errors.New("insufficient funds")
	ErrInvalidAmount       = errors.New("amount must be greater than zero")
	ErrSelfTransfer        = errors.New("cannot transfer to the same account")
	ErrMissingAccountID    = errors.New("from_account_id and to_account_id are required")
	ErrAmountOverflow      = errors.New("balance would exceed int64 limit")
	ErrIdempotencyConflict = errors.New("idempotency key was already used with a different request")
)

const (
	TransactionDeposit  = "deposit"
	TransactionTransfer = "transfer"
)

type Account struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Balance   int64  `json:"balance"`
	CreatedAt string `json:"created_at"`
}

type Transaction struct {
	ID            string
	Type          string
	FromAccountID *string
	ToAccountID   string
	Amount        int64
	CreatedAt     string
}

type IdempotencyRecord struct {
	Key          string
	Scope        string
	RequestHash  string
	ResponseBody string
	CreatedAt    string
}

type DepositResult struct {
	TransactionID string `json:"transaction_id"`
	AccountID     string `json:"account_id"`
	Amount        int64  `json:"amount"`
	Balance       int64  `json:"balance"`
	CreatedAt     string `json:"created_at"`
}

type TransferResult struct {
	TransactionID string `json:"transaction_id"`
	FromAccountID string `json:"from_account_id"`
	ToAccountID   string `json:"to_account_id"`
	Amount        int64  `json:"amount"`
	FromBalance   int64  `json:"from_balance"`
	ToBalance     int64  `json:"to_balance"`
	CreatedAt     string `json:"created_at"`
}

type CreateAccountRequest struct {
	Name string `json:"name"`
}

type DepositRequest struct {
	Amount int64 `json:"amount"`
}

type TransferRequest struct {
	FromAccountID string `json:"from_account_id"`
	ToAccountID   string `json:"to_account_id"`
	Amount        int64  `json:"amount"`
}
