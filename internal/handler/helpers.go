package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	maxRequestBodyBytes = 1 << 20 // 1 MiB
	maxIdempotencyKey   = 255
)

func parseIdempotencyKey(r *http.Request) (string, error) {
	raw, present := r.Header["Idempotency-Key"]
	if !present {
		return "", nil
	}
	if len(raw) > 1 {
		return "", errors.New("multiple Idempotency-Key headers are not allowed")
	}
	key := strings.TrimSpace(raw[0])
	if key == "" {
		return "", errors.New("Idempotency-Key header cannot be empty")
	}
	if len(key) > maxIdempotencyKey {
		return "", fmt.Errorf("Idempotency-Key header cannot exceed %d bytes", maxIdempotencyKey)
	}
	return key, nil
}

func decodeJSON(c *gin.Context, dst any, allowEmpty bool) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()

	err := dec.Decode(dst)
	if errors.Is(err, io.EOF) && allowEmpty {
		return nil
	}
	if err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}
