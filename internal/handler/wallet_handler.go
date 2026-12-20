package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"wallet-api/internal/models"
)

type WalletService interface {
	CreateAccount(ctx context.Context, name, idempotencyKey string) (models.Account, bool, error)
	GetAccount(ctx context.Context, id string) (models.Account, error)
	Deposit(ctx context.Context, accountID string, amount int64, idempotencyKey string) (models.DepositResult, bool, error)
	Transfer(ctx context.Context, fromID, toID string, amount int64, idempotencyKey string) (models.TransferResult, bool, error)
}

type WalletHandler struct {
	service WalletService
	logger  *slog.Logger
}

func NewWalletHandler(svc WalletService, logger *slog.Logger) *WalletHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &WalletHandler{
		service: svc,
		logger:  logger,
	}
}

func (wh *WalletHandler) Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (wh *WalletHandler) CreateAccount(c *gin.Context) {
	key, err := parseIdempotencyKey(c.Request)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var req models.CreateAccountRequest
	if err := decodeJSON(c, &req, true); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	acc, replayed, err := wh.service.CreateAccount(c.Request.Context(), req.Name, key)
	if err != nil {
		if errors.Is(err, models.ErrIdempotencyConflict) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		wh.logger.Error("internal error", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		return
	}
	if replayed {
		c.Header("Idempotency-Replayed", "true")
	}
	c.JSON(http.StatusCreated, acc)
}

func (wh *WalletHandler) GetAccount(c *gin.Context) {
	id := c.Param("id")
	acc, err := wh.service.GetAccount(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, models.ErrAccountNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		wh.logger.Error("internal error", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		return
	}
	c.JSON(http.StatusOK, acc)
}


func (wh *WalletHandler) Deposit(c *gin.Context) {
	key, err := parseIdempotencyKey(c.Request)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var req models.DepositRequest
	if err := decodeJSON(c, &req, false); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	accountID := c.Param("id")
	res, replayed, err := wh.service.Deposit(c.Request.Context(), accountID, req.Amount, key)
	if err != nil {
		switch {
		case errors.Is(err, models.ErrInvalidAmount),
			errors.Is(err, models.ErrAmountOverflow):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, models.ErrAccountNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, models.ErrIdempotencyConflict):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		default:
			wh.logger.Error("internal error", "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		}
		return
	}
	if replayed {
		c.Header("Idempotency-Replayed", "true")
	}
	c.JSON(http.StatusOK, res)
}

func (wh *WalletHandler) Transfer(c *gin.Context) {
	key, err := parseIdempotencyKey(c.Request)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var req models.TransferRequest
	if err := decodeJSON(c, &req, false); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	res, replayed, err := wh.service.Transfer(c.Request.Context(), req.FromAccountID, req.ToAccountID, req.Amount, key)
	if err != nil {
		switch {
		case errors.Is(err, models.ErrInvalidAmount),
			errors.Is(err, models.ErrSelfTransfer),
			errors.Is(err, models.ErrMissingAccountID),
			errors.Is(err, models.ErrAmountOverflow):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		case errors.Is(err, models.ErrAccountNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case errors.Is(err, models.ErrIdempotencyConflict):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, models.ErrInsufficientFunds):
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		default:
			wh.logger.Error("internal error", "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		}
		return
	}
	if replayed {
		c.Header("Idempotency-Replayed", "true")
	}
	c.JSON(http.StatusOK, res)
}
