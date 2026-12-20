package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"wallet-api/internal/db"
	"wallet-api/internal/handler"
	"wallet-api/internal/route"
	"wallet-api/internal/service"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	port := envOrDefault("PORT", "8080")
	dbPath := envOrDefault("DB_PATH", "wallet.db")

	dbConnection, err := db.InitSQLite(dbPath)
	if err != nil {
		logger.Error("failed to open database", "db_path", dbPath, "error", err)
		os.Exit(1)
	}
	defer func() {
		if err := dbConnection.Close(); err != nil {
			logger.Error("failed to close database", "error", err)
		}
	}()

	walletSvc := service.NewWalletService(dbConnection)
	walletHandler := handler.NewWalletHandler(walletSvc, logger)
	router := route.NewRouter(walletHandler, logger)

	srv := &http.Server{
		Addr:         ":" + port,
		Handler:      router,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("wallet service listening", "addr", srv.Addr, "db_path", dbPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
