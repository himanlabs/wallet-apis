package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"wallet-api/internal/db"
	"wallet-api/internal/handler"
	"wallet-api/internal/models"
	"wallet-api/internal/route"
	"wallet-api/internal/service"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

func newTestApp(t *testing.T) (*service.WalletService, http.Handler) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "wallet.db")
	store, err := db.InitSQLite(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.NewWalletService(store)
	h := handler.NewWalletHandler(svc, logger)
	return svc, route.NewRouter(h, logger)
}

func doJSON(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func createAccount(t *testing.T, h http.Handler, name string) models.Account {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"name": name})
	rr := doJSON(t, h, http.MethodPost, "/accounts", string(body), nil)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create account status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var acc models.Account
	if err := json.Unmarshal(rr.Body.Bytes(), &acc); err != nil {
		t.Fatalf("decode account: %v", err)
	}
	return acc
}

func deposit(t *testing.T, h http.Handler, accountID string, amount int64, key string) *httptest.ResponseRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]int64{"amount": amount})
	var headers map[string]string
	if key != "" {
		headers = map[string]string{"Idempotency-Key": key}
	}
	return doJSON(t, h, http.MethodPost, "/accounts/"+accountID+"/deposits", string(body), headers)
}

func getBalance(t *testing.T, h http.Handler, accountID string) int64 {
	t.Helper()
	rr := doJSON(t, h, http.MethodGet, "/accounts/"+accountID, "", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("get account status = %d, body = %s", rr.Code, rr.Body.String())
	}
	var acc models.Account
	if err := json.Unmarshal(rr.Body.Bytes(), &acc); err != nil {
		t.Fatalf("decode account: %v", err)
	}
	return acc.Balance
}

func TestTransferSucceeds(t *testing.T) {
	_, router := newTestApp(t)

	alice := createAccount(t, router, "Alice")
	bob := createAccount(t, router, "Bob")

	if rr := deposit(t, router, alice.ID, 10_000, ""); rr.Code != http.StatusOK {
		t.Fatalf("deposit status = %d, body = %s", rr.Code, rr.Body.String())
	}

	payload, _ := json.Marshal(map[string]any{
		"from_account_id": alice.ID,
		"to_account_id":   bob.ID,
		"amount":          3_750,
	})
	rr := doJSON(t, router, http.MethodPost, "/transfers", string(payload), nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("transfer status = %d, body = %s", rr.Code, rr.Body.String())
	}

	var res models.TransferResult
	if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode transfer result: %v", err)
	}
	if res.TransactionID == "" {
		t.Fatal("expected non-empty transaction_id")
	}
	if res.FromBalance != 6_250 || res.ToBalance != 3_750 {
		t.Fatalf("unexpected transfer result balances: from=%d to=%d", res.FromBalance, res.ToBalance)
	}

	if got := getBalance(t, router, alice.ID); got != 6_250 {
		t.Fatalf("alice balance = %d, want 6250", got)
	}
	if got := getBalance(t, router, bob.ID); got != 3_750 {
		t.Fatalf("bob balance = %d, want 3750", got)
	}
}

func TestTransferRefusedInsufficientFunds(t *testing.T) {
	_, router := newTestApp(t)

	alice := createAccount(t, router, "Alice")
	bob := createAccount(t, router, "Bob")

	if rr := deposit(t, router, alice.ID, 500, ""); rr.Code != http.StatusOK {
		t.Fatalf("deposit status = %d, body = %s", rr.Code, rr.Body.String())
	}

	payload, _ := json.Marshal(map[string]any{
		"from_account_id": alice.ID,
		"to_account_id":   bob.ID,
		"amount":          501,
	})
	rr := doJSON(t, router, http.MethodPost, "/transfers", string(payload), nil)
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("transfer status = %d, want %d, body = %s", rr.Code, http.StatusUnprocessableEntity, rr.Body.String())
	}

	if got := getBalance(t, router, alice.ID); got != 500 {
		t.Fatalf("alice balance = %d, want 500", got)
	}
	if got := getBalance(t, router, bob.ID); got != 0 {
		t.Fatalf("bob balance = %d, want 0", got)
	}
}

func TestValidationAndEdgeCases(t *testing.T) {
	_, router := newTestApp(t)

	alice := createAccount(t, router, "Alice")
	bob := createAccount(t, router, "Bob")
	if rr := deposit(t, router, alice.ID, 1_000, ""); rr.Code != http.StatusOK {
		t.Fatalf("deposit failed: %s", rr.Body.String())
	}

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{
			name:   "non-positive deposit",
			method: http.MethodPost,
			path:   "/accounts/" + alice.ID + "/deposits",
			body:   `{"amount":0}`,
			want:   http.StatusBadRequest,
		},
		{
			name:   "negative deposit",
			method: http.MethodPost,
			path:   "/accounts/" + alice.ID + "/deposits",
			body:   `{"amount":-100}`,
			want:   http.StatusBadRequest,
		},
		{
			name:   "fractional paise rejected",
			method: http.MethodPost,
			path:   "/accounts/" + alice.ID + "/deposits",
			body:   `{"amount":10.5}`,
			want:   http.StatusBadRequest,
		},
		{
			name:   "unknown field rejected",
			method: http.MethodPost,
			path:   "/accounts/" + alice.ID + "/deposits",
			body:   `{"amount":100,"currency":"USD"}`,
			want:   http.StatusBadRequest,
		},
		{
			name:   "self transfer rejected",
			method: http.MethodPost,
			path:   "/transfers",
			body:   `{"from_account_id":"` + alice.ID + `","to_account_id":"` + alice.ID + `","amount":100}`,
			want:   http.StatusBadRequest,
		},
		{
			name:   "unknown destination account",
			method: http.MethodPost,
			path:   "/transfers",
			body:   `{"from_account_id":"` + alice.ID + `","to_account_id":"acc_missing","amount":100}`,
			want:   http.StatusNotFound,
		},
		{
			name:   "unknown source account",
			method: http.MethodPost,
			path:   "/transfers",
			body:   `{"from_account_id":"acc_missing","to_account_id":"` + bob.ID + `","amount":100}`,
			want:   http.StatusNotFound,
		},
		{
			name:   "get missing account",
			method: http.MethodGet,
			path:   "/accounts/acc_missing",
			want:   http.StatusNotFound,
		},
		{
			name:   "trailing garbage rejected",
			method: http.MethodPost,
			path:   "/transfers",
			body:   `{"from_account_id":"` + alice.ID + `","to_account_id":"` + bob.ID + `","amount":100}{}`,
			want:   http.StatusBadRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rr := doJSON(t, router, tc.method, tc.path, tc.body, nil)
			if rr.Code != tc.want {
				t.Fatalf("status = %d, want %d, body = %s", rr.Code, tc.want, rr.Body.String())
			}
		})
	}

	// Guard against int64 overflow on deposit.
	if rr := deposit(t, router, bob.ID, math.MaxInt64, ""); rr.Code != http.StatusOK {
		t.Fatalf("max deposit status = %d, body = %s", rr.Code, rr.Body.String())
	}
	if rr := deposit(t, router, bob.ID, 1, ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("overflow deposit status = %d, want %d, body = %s", rr.Code, http.StatusBadRequest, rr.Body.String())
	}
}

func TestIdempotency(t *testing.T) {
	_, router := newTestApp(t)

	alice := createAccount(t, router, "Alice")
	bob := createAccount(t, router, "Bob")

	// Duplicate deposit applies once and replays exact response.
	rr1 := deposit(t, router, alice.ID, 5_000, "dep-key-1")
	rr2 := deposit(t, router, alice.ID, 5_000, "dep-key-1")
	if rr1.Code != http.StatusOK || rr2.Code != http.StatusOK {
		t.Fatalf("deposit statuses = %d, %d", rr1.Code, rr2.Code)
	}
	if rr2.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("expected Idempotency-Replayed: true on duplicate deposit")
	}
	if rr1.Body.String() != rr2.Body.String() {
		t.Fatalf("replayed deposit body mismatch:\nfirst:  %s\nsecond: %s", rr1.Body.String(), rr2.Body.String())
	}
	if got := getBalance(t, router, alice.ID); got != 5_000 {
		t.Fatalf("alice balance after duplicate deposit = %d, want 5000", got)
	}

	// Reusing deposit key with a different amount returns 409.
	if rr := deposit(t, router, alice.ID, 9_999, "dep-key-1"); rr.Code != http.StatusConflict {
		t.Fatalf("mismatched key reuse status = %d, want %d", rr.Code, http.StatusConflict)
	}

	// Duplicate transfer applies once even with different JSON key order.
	bodyA := `{"from_account_id":"` + alice.ID + `","to_account_id":"` + bob.ID + `","amount":1500}`
	bodyB := `{"amount":1500,"to_account_id":"` + bob.ID + `","from_account_id":"` + alice.ID + `"}`
	hdr := map[string]string{"Idempotency-Key": "tx-key-1"}

	tr1 := doJSON(t, router, http.MethodPost, "/transfers", bodyA, hdr)
	tr2 := doJSON(t, router, http.MethodPost, "/transfers", bodyB, hdr)
	if tr1.Code != http.StatusOK || tr2.Code != http.StatusOK {
		t.Fatalf("transfer statuses = %d, %d", tr1.Code, tr2.Code)
	}
	if tr2.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("expected Idempotency-Replayed: true on duplicate transfer")
	}
	if tr1.Body.String() != tr2.Body.String() {
		t.Fatalf("replayed transfer body mismatch:\nfirst:  %s\nsecond: %s", tr1.Body.String(), tr2.Body.String())
	}
	if got := getBalance(t, router, alice.ID); got != 3_500 {
		t.Fatalf("alice balance = %d, want 3500", got)
	}
	if got := getBalance(t, router, bob.ID); got != 1_500 {
		t.Fatalf("bob balance = %d, want 1500", got)
	}

	// Reusing transfer key on a different endpoint returns 409.
	if rr := deposit(t, router, alice.ID, 1_500, "tx-key-1"); rr.Code != http.StatusConflict {
		t.Fatalf("cross-endpoint key reuse status = %d, want %d", rr.Code, http.StatusConflict)
	}

	// Concurrent retries with the exact same key apply only once.
	const workers = 12
	var wg sync.WaitGroup
	results := make(chan int, workers)
	txIDs := make(chan string, workers)
	concurrentBody := `{"from_account_id":"` + alice.ID + `","to_account_id":"` + bob.ID + `","amount":500}`

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr := doJSON(t, router, http.MethodPost, "/transfers", concurrentBody, map[string]string{"Idempotency-Key": "tx-race-key"})
			results <- rr.Code
			var res models.TransferResult
			if err := json.Unmarshal(rr.Body.Bytes(), &res); err == nil {
				txIDs <- res.TransactionID
			}
		}()
	}
	wg.Wait()
	close(results)
	close(txIDs)

	for code := range results {
		if code != http.StatusOK {
			t.Fatalf("concurrent idempotent status = %d, want 200", code)
		}
	}
	var firstTxID string
	for id := range txIDs {
		if firstTxID == "" {
			firstTxID = id
		} else if id != firstTxID {
			t.Fatalf("expected identical transaction_id across concurrent retries, got %q and %q", firstTxID, id)
		}
	}
	if got := getBalance(t, router, alice.ID); got != 3_000 {
		t.Fatalf("alice balance after concurrent idempotent transfer = %d, want 3000", got)
	}
}

func TestConcurrentTransfersPreserveTotalBalance(t *testing.T) {
	svc, router := newTestApp(t)

	const numAccounts = 8
	const initialBalance = int64(100_000)
	accounts := make([]models.Account, numAccounts)
	for i := range numAccounts {
		accounts[i] = createAccount(t, router, "user")
		if rr := deposit(t, router, accounts[i].ID, initialBalance, ""); rr.Code != http.StatusOK {
			t.Fatalf("seed deposit failed: %s", rr.Body.String())
		}
	}

	const expectedTotal = numAccounts * initialBalance
	const workers = 40
	const transfersPerWorker = 20

	var wg sync.WaitGroup
	errCh := make(chan error, workers*transfersPerWorker)

	for w := range workers {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed))
			for range transfersPerWorker {
				from := rng.Intn(numAccounts)
				to := rng.Intn(numAccounts - 1)
				if to >= from {
					to++
				}
				amount := int64(rng.Intn(40_000) + 1)

				payload, _ := json.Marshal(map[string]any{
					"from_account_id": accounts[from].ID,
					"to_account_id":   accounts[to].ID,
					"amount":          amount,
				})
				rr := doJSON(t, router, http.MethodPost, "/transfers", string(payload), nil)
				if rr.Code != http.StatusOK && rr.Code != http.StatusUnprocessableEntity {
					errCh <- &unexpectedStatusError{code: rr.Code, body: rr.Body.String()}
				}
			}
		}(int64(w + 1))
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("unexpected error during concurrent transfers: %v", err)
	}

	var sum int64
	for _, acc := range accounts {
		bal := getBalance(t, router, acc.ID)
		if bal < 0 {
			t.Fatalf("account %s went negative: %d", acc.ID, bal)
		}
		sum += bal
	}
	if sum != expectedTotal {
		t.Fatalf("sum of balances = %d, want %d (money appeared or disappeared)", sum, expectedTotal)
	}

	dbTotal, err := svc.TotalBalance(context.Background())
	if err != nil {
		t.Fatalf("total balance query: %v", err)
	}
	if dbTotal != expectedTotal {
		t.Fatalf("db total balance = %d, want %d", dbTotal, expectedTotal)
	}
}

type unexpectedStatusError struct {
	code int
	body string
}

func (e *unexpectedStatusError) Error() string {
	return http.StatusText(e.code) + ": " + e.body
}

func TestPersistenceAcrossRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "persist.db")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	store1, err := db.InitSQLite(dbPath)
	if err != nil {
		t.Fatalf("open store1: %v", err)
	}
	router1 := route.NewRouter(handler.NewWalletHandler(service.NewWalletService(store1), logger), logger)

	alice := createAccount(t, router1, "Alice")
	bob := createAccount(t, router1, "Bob")
	if rr := deposit(t, router1, alice.ID, 8_000, ""); rr.Code != http.StatusOK {
		t.Fatalf("deposit failed: %s", rr.Body.String())
	}

	transferBody := `{"from_account_id":"` + alice.ID + `","to_account_id":"` + bob.ID + `","amount":2500}`
	tr1 := doJSON(t, router1, http.MethodPost, "/transfers", transferBody, map[string]string{"Idempotency-Key": "persist-tx-1"})
	if tr1.Code != http.StatusOK {
		t.Fatalf("transfer failed: %d %s", tr1.Code, tr1.Body.String())
	}

	if err := store1.Close(); err != nil {
		t.Fatalf("close store1: %v", err)
	}

	// Simulate restart against the same SQLite file.
	store2, err := db.InitSQLite(dbPath)
	if err != nil {
		t.Fatalf("open store2: %v", err)
	}
	defer func() { _ = store2.Close() }()
	router2 := route.NewRouter(handler.NewWalletHandler(service.NewWalletService(store2), logger), logger)

	if got := getBalance(t, router2, alice.ID); got != 5_500 {
		t.Fatalf("alice balance after restart = %d, want 5500", got)
	}
	if got := getBalance(t, router2, bob.ID); got != 2_500 {
		t.Fatalf("bob balance after restart = %d, want 2500", got)
	}

	// Replaying the idempotency key after restart still returns the original response.
	tr2 := doJSON(t, router2, http.MethodPost, "/transfers", transferBody, map[string]string{"Idempotency-Key": "persist-tx-1"})
	if tr2.Code != http.StatusOK {
		t.Fatalf("replayed transfer after restart status = %d, body = %s", tr2.Code, tr2.Body.String())
	}
	if tr2.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("expected Idempotency-Replayed: true after restart")
	}
	if got := getBalance(t, router2, alice.ID); got != 5_500 {
		t.Fatalf("alice balance changed after restart replay: %d, want 5500", got)
	}
}
