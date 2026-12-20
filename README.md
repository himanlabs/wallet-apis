# Wallet API

Simple wallet service in Go (Gin + SQLite). Balances and amounts are stored in paise as integers (`int64`).

## Run

```bash
go run .
```

Runs on `http://localhost:8080` and creates `wallet.db` automatically. You can override defaults with env vars:

```bash
PORT=9090 DB_PATH=./data/wallet.db go run .
```

## Test

```bash
go test -v ./...
```

Covers valid and rejected transfers, input validation, idempotency replay/conflict, concurrent transfers keeping the total balance unchanged, and persistence across restarts.

## Endpoints

- `GET /health`
- `POST /accounts`
- `GET /accounts/:id`
- `POST /accounts/:id/deposits`
- `POST /transfers`

All `POST` endpoints accept an optional `Idempotency-Key` header. Sending the same key and payload again returns the original response with `Idempotency-Replayed: true`. Reusing a key with a different payload or endpoint returns `409 Conflict`. Failed requests (like `422` insufficient funds) are rolled back and not cached.

Full OpenAPI spec: `swagger.yaml`.

### Examples

```bash
# Create accounts
curl -X POST http://localhost:8080/accounts \
  -H "Content-Type: application/json" \
  -d '{"name":"Alice"}'

curl -X POST http://localhost:8080/accounts \
  -H "Content-Type: application/json" \
  -d '{"name":"Bob"}'

# Deposit 10000 paise (Rs 100)
curl -X POST http://localhost:8080/accounts/<ALICE_ID>/deposits \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: dep-1" \
  -d '{"amount":10000}'

# Transfer 2500 paise (Rs 25)
curl -X POST http://localhost:8080/transfers \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: tx-1" \
  -d '{"from_account_id":"<ALICE_ID>","to_account_id":"<BOB_ID>","amount":2500}'

# Check balance
curl http://localhost:8080/accounts/<ALICE_ID>
```

## Structure

- `main.go`: config, wiring, graceful shutdown
- `internal/route/`: Gin routes and panic recovery
- `internal/handler/`: request parsing and HTTP responses
- `internal/service/`: business logic and idempotency checks
- `internal/db/`: SQLite setup, migrations, and queries
- `internal/models/`: structs and error definitions
- `wallet_test.go`: tests

## One thing I'd change

Move from SQLite (single writer via `SetMaxOpenConns(1)`) to Postgres with row-level locks (`SELECT ... FOR UPDATE` ordered by account ID) and an append-only double-entry ledger table. That handles concurrent traffic across multiple instances and keeps a full audit trail of every debit and credit.

## Note on frty2

For WAWM channels (like WhatsApp webhooks that retry on timeouts), the same `Idempotency-Key` + payload hash pattern prevents duplicate processing. For Assure inspections, keeping an immutable `transactions` log makes every action easy to audit later.
