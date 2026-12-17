package httpapi

import (
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"testing"
	"time"
)

type brokenAttempts struct{}

func (brokenAttempts) Allow(context.Context, string, int, time.Duration) (bool, error) {
	return false, errors.New("redis unavailable")
}

func TestProtectionFailsClosedAndReleasesPasswordCapacity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	guard := NewProtection(brokenAttempts{}, 1)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/", nil)
	if guard.allow(c, "key", 1, time.Minute) || c.Writer.Status() != 503 {
		t.Fatal("failed rate store granted access")
	}
	c, _ = gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/", nil)
	release, ok := guard.acquirePassword(c)
	if !ok {
		t.Fatal("first password worker rejected")
	}
	other, _ := gin.CreateTestContext(httptest.NewRecorder())
	other.Request = httptest.NewRequest("POST", "/", nil)
	if _, ok := guard.acquirePassword(other); ok || other.Writer.Status() != 429 {
		t.Fatal("password concurrency limit bypassed")
	}
	release()
	release, ok = guard.acquirePassword(c)
	if !ok {
		t.Fatal("password slot leaked")
	}
	release()
}

func TestMemoryAttemptWindowsExpireAndStayBounded(t *testing.T) {
	store := &memoryAttempts{entries: map[string]attemptEntry{"old": {count: 99, expires: time.Now().Add(-time.Second)}}}
	if ok, err := store.Allow(context.Background(), "old", 1, time.Hour); err != nil || !ok {
		t.Fatal("expired window did not reset")
	}
	if ok, _ := store.Allow(context.Background(), "old", 1, time.Hour); ok {
		t.Fatal("limit not enforced")
	}
}
