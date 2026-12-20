# Wallet API

A small Go HTTP service (using **Gin**) for accounts holding balances in **paise** (`int64`), backed by pure-Go SQLite (`modernc.org/sqlite`). Zero CGO required.

## Run

```bash
go run .
```

Starts on `:8080` and persists state to `wallet.db`. Override with `PORT` and `DB_PATH`:

```bash
PORT=9090 DB_PATH=./data/wallet.db go run .
```

## Test

```bash
go test -v ./...
```

Includes tests for:
- Core: valid transfer and refused transfer (insufficient funds)
- Validation & edge cases: non-positive/fractional amounts, unknown fields, self-transfer, missing accounts, `int64` overflow
- Idempotency: duplicate deposit/transfer replay, canonical JSON key-order handling, `409 Conflict` on mismatched reuse, concurrent retries with the same key
- Concurrency: 40 workers × 20 random transfers (800 concurrent requests) asserting no negative balances and an unchanged total sum
- Restart durability: closing and reopening the SQLite file preserves balances and idempotency keys

## API

| Method & Path | Description |
| --- | --- |
| `GET /health` | Health check (`{"status":"ok"}`) |
| `POST /accounts` | Create an account (`{"name":"Alice"}`, optional body) |
| `GET /accounts/{id}` | Read an account and its balance in paise |
| `POST /accounts/{id}/deposits` | Deposit `{"amount":10000}` into an account |
| `POST /transfers` | Transfer `{"from_account_id":"...","to_account_id":"...","amount":2500}` |

All mutating endpoints accept an optional `Idempotency-Key` header. Retrying a committed request with the same key and payload replays the original response with `Idempotency-Replayed: true`. Reusing a key with a different endpoint or payload returns `409 Conflict`. Failed requests (e.g. `422` insufficient funds) roll back completely and are not cached.

### Quick Example

```bash
# Create two accounts
curl -s -X POST http://localhost:8080/accounts -d '{"name":"Alice"}'
curl -s -X POST http://localhost:8080/accounts -d '{"name":"Bob"}'

# Deposit ₹100 (10000 paise) into Alice
curl -s -X POST http://localhost:8080/accounts/<ALICE_ID>/deposits \
  -H 'Idempotency-Key: dep-1' \
  -d '{"amount":10000}'

# Transfer ₹25 (2500 paise) from Alice to Bob
curl -s -X POST http://localhost:8080/transfers \
  -H 'Idempotency-Key: tx-1' \
  -d '{"from_account_id":"<ALICE_ID>","to_account_id":"<BOB_ID>","amount":2500}'

# Check balances
curl -s http://localhost:8080/accounts/<ALICE_ID>
curl -s http://localhost:8080/accounts/<BOB_ID>
```

## Layout

```text
main.go                           # Entrypoint: config, dependency wiring, server lifecycle
internal/
  models/wallet.go                # Shared structs and models sentinel errors
  db/
    sqlite.go                     # SQLite connection pool, pragmas, schema migrations, WithTx
    wallet_repo.go                # Parameterized SQL queries (no business or HTTP logic)
  service/wallet_service.go       # Business rules, overflow checks, idempotency, tx orchestration
  handler/
    wallet_handler.go             # Gin HTTP handlers calling the WalletService interface
    helpers.go                    # Strict JSON decoding, header validation, error mapping
  route/routes.go                 # Central Gin route registration and panic-recovery middleware
wallet_test.go                    # End-to-end tests across all layers
```

Request flow: `route` → `handler` → `service` → `db` (`WithTx` + `WalletRepo`) → SQLite.

## Key Correctness Choices

- **Integer paise everywhere (`int64`)**: JSON floats (e.g. `10.5`) are rejected; credits check for `int64` overflow before updating.
- **Defense in depth against negative balances**: Transfers run inside a single SQL transaction, debit with `WHERE id = ? AND balance >= ?`, and SQLite enforces `CHECK (balance >= 0)`.
- **Atomic idempotency**: The `idempotency_keys` row is inserted in the same transaction as the balance update and `transactions` record, using a SHA-256 hash of canonical request fields (so JSON key ordering doesn't cause false conflicts).
- **Single pooled SQLite connection (`SetMaxOpenConns(1)`)** with WAL mode, `foreign_keys = ON`, `busy_timeout = 5000`, and `synchronous = FULL` to avoid `SQLITE_BUSY` read-to-write upgrade deadlocks while keeping writes strictly serialized.

## One Thing I'd Change

Replace the mutable `accounts.balance` column + single-writer SQLite connection with PostgreSQL backed by a **true append-only double-entry ledger** (two balanced posting rows per transfer, `debit` + `credit`, summing to zero) and ordered row locks (`SELECT ... FOR UPDATE` sorted by `account_id` to prevent deadlocks). That scales past one process, gives a complete audit trail where balances can always be reconciled from ledger entries, and avoids contention when many independent accounts transact at once.

## Note on frty2

The same correctness primitives here show up directly in **WAWM**'s channels and **Assure**'s inspections: channel webhooks (e.g. WhatsApp) retry aggressively on timeouts, so scoping `Idempotency-Key` + canonical payload hashing to each operation prevents duplicate replies or double-billed actions. For Assure inspections, an immutable `transactions` log paired with explicit status/error contracts makes every credit change or workflow transition auditable after the fact.
