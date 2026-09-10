package ratelimit

import (
	"context"
	"testing"
	"time"
)

func TestLimiterRejectsThirdMessageWithinWindow(t *testing.T) {
	client := &fakeEvaluator{}
	limiter := New(client, 2, time.Minute)
	ctx := context.Background()

	for attempt, want := range []bool{true, true, false} {
		got, err := limiter.Allow(ctx, 7)
		if err != nil {
			t.Fatalf("Allow() attempt %d error = %v", attempt+1, err)
		}
		if got != want {
			t.Fatalf("Allow() attempt %d = %t, want %t", attempt+1, got, want)
		}
	}
}

type fakeEvaluator struct{ count int64 }

func (f *fakeEvaluator) Eval(context.Context, string, []string, ...any) (int64, error) {
	f.count++
	return f.count, nil
}
