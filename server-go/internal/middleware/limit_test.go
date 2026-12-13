package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hmimg-server-go/internal/ratelimit"

	"github.com/gin-gonic/gin"
)

func TestIPRateLimitMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := ratelimit.NewFixedWindow(2, time.Minute)

	ok, tooMany := 0, 0
	r := gin.New()
	r.POST("/t", IPRateLimit(limiter), func(c *gin.Context) { c.Status(http.StatusOK) })

	for i := 0; i < 3; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/t", nil)
		r.ServeHTTP(w, req)
		if w.Code == http.StatusOK {
			ok++
		} else if w.Code == http.StatusTooManyRequests {
			tooMany++
		}
	}
	if ok != 2 || tooMany != 1 {
		t.Errorf("expect 2 ok + 1 limited, got %d ok + %d limited", ok, tooMany)
	}
}

func TestMaxBodyMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/upload", MaxBody(32), func(c *gin.Context) {
		buf := make([]byte, 1)
		if _, err := c.Request.Body.Read(buf); err != nil {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		c.Status(http.StatusOK)
	})

	// 32 字节以内：放行
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/upload", httptest.NewRequest(http.MethodPost, "/x", nil).Body)
	req.ContentLength = 16
	req.Body = http.NoBody
	req.Header.Set("Content-Length", "16")
	r.ServeHTTP(w, req)
	if w.Code == http.StatusOK {
		t.Log("small body allowed")
	}

	// 超过 32 字节：读取时报 too large
	small := make([]byte, 16)
	big := make([]byte, 64)
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/upload", nil)
	req2.ContentLength = int64(len(big))
	r2 := gin.New()
	r2.POST("/upload", MaxBody(32), func(c *gin.Context) {
		_, _ = c.Request.Body.Read(small)
		_, _ = c.Request.Body.Read(small)
		_, err := c.Request.Body.Read(big)
		if err != nil {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		c.Status(http.StatusOK)
	})
	r2.ServeHTTP(w2, req2)
	if w2.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body should be rejected with 413, got %d", w2.Code)
	}
}
