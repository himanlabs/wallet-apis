package route

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"wallet-api/internal/handler"
)

func NewRouter(h *handler.WalletHandler, logger *slog.Logger) *gin.Engine {
	if logger == nil {
		logger = slog.Default()
	}

	r := gin.New()
	r.Use(recoverMiddleware(logger))

	r.GET("/health", h.Health)

	accounts := r.Group("/accounts")
	{
		accounts.POST("", h.CreateAccount)
		accounts.GET("/:id", h.GetAccount)
		accounts.POST("/:id/deposits", h.Deposit)
	}

	r.POST("/transfers", h.Transfer)

	return r
}

func recoverMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("panic recovered", "method", c.Request.Method, "path", c.Request.URL.Path, "panic", rec)
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
			}
		}()
		c.Next()
	}
}
