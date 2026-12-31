package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

func TestAuthMiddleware_AcceptsOnlyHS256(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/me", AuthMiddleware("secret"), func(c *gin.Context) { c.String(http.StatusOK, c.GetString("userID")) })

	sign := func(m jwt.SigningMethod) string {
		tok, err := jwt.NewWithClaims(m, &Claims{UserID: "u1", RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		}}).SignedString([]byte("secret"))
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	for _, c := range []struct {
		method jwt.SigningMethod
		want   int
	}{{jwt.SigningMethodHS256, http.StatusOK}, {jwt.SigningMethodHS384, http.StatusUnauthorized}, {jwt.SigningMethodHS512, http.StatusUnauthorized}} {
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		req.Header.Set("Authorization", "Bearer "+sign(c.method))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Errorf("%s token: status %d, want %d", c.method.Alg(), w.Code, c.want)
		}
	}
}

func TestBodyLimit_CapsPerRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(BodyLimit(10, map[string]int64{"/big": 100}))
	read := func(c *gin.Context) {
		if _, err := io.ReadAll(c.Request.Body); err != nil {
			if IsBodyTooLarge(err) {
				c.Status(http.StatusRequestEntityTooLarge)
				return
			}
			c.Status(http.StatusBadRequest)
			return
		}
		c.Status(http.StatusOK)
	}
	r.POST("/small", read)
	r.POST("/big", read)

	for _, c := range []struct {
		path    string
		size    int
		chunked bool
		want    int
	}{
		{"/small", 10, false, http.StatusOK},
		{"/small", 11, false, http.StatusRequestEntityTooLarge},
		{"/small", 11, true, http.StatusRequestEntityTooLarge}, // no Content-Length: caught while reading
		{"/big", 100, false, http.StatusOK},
		{"/big", 101, false, http.StatusRequestEntityTooLarge},
	} {
		req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(strings.Repeat("x", c.size)))
		if c.chunked {
			req.ContentLength = -1
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Errorf("%s %d bytes (chunked=%v): status %d, want %d", c.path, c.size, c.chunked, w.Code, c.want)
		}
	}
}

func TestRateLimit_PerClientWindow(t *testing.T) {
	rl := &rateLimiter{limit: 2, window: time.Minute, hits: map[string]*rateWindow{}}
	now := time.Now()
	for i, want := range []bool{true, true, false} {
		if _, ok := rl.allow("1.1.1.1", now); ok != want {
			t.Fatalf("request %d allowed=%v, want %v", i+1, ok, want)
		}
	}
	if _, ok := rl.allow("2.2.2.2", now); !ok {
		t.Fatal("another client must have its own budget")
	}
	if wait, ok := rl.allow("1.1.1.1", now.Add(30*time.Second)); ok || wait != 30*time.Second {
		t.Fatalf("mid-window: allowed=%v wait=%v", ok, wait)
	}
	if _, ok := rl.allow("1.1.1.1", now.Add(time.Minute)); !ok {
		t.Fatal("a new window must allow again")
	}
	if len(rl.hits) != 1 {
		t.Fatalf("expired windows kept: %d", len(rl.hits))
	}
}

func TestRateLimit_Answers429WithRetryAfter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/login", RateLimit(1, time.Minute), func(c *gin.Context) { c.Status(http.StatusOK) })
	codes := []int{}
	var retry string
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/login", nil))
		codes = append(codes, w.Code)
		retry = w.Header().Get("Retry-After")
	}
	if codes[0] != http.StatusOK || codes[1] != http.StatusTooManyRequests || retry == "" {
		t.Fatalf("codes %v, Retry-After %q", codes, retry)
	}
}
