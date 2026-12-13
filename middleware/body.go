package middleware

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/gin-gonic/gin"
)

// maxBodyBytes caps how much of a request body middleware will buffer while
// peeking at it. Scoring payloads are a few hundred bytes.
const maxBodyBytes = 1 << 20 // 1 MiB

// bindAndRestore decodes the JSON body into dst and then puts the bytes back
// on the request so the downstream handler's ShouldBindJSON still works.
// gin.Context.ShouldBindBodyWith would also work but stores the copy in the
// context under a magic key; this keeps the request itself intact.
func bindAndRestore(c *gin.Context, dst interface{}) error {
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBodyBytes))
	if err != nil {
		return err
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))

	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, dst)
}
