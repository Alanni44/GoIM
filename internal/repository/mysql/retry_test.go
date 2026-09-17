package mysql

import (
	"context"
	"errors"
	"fmt"
	"testing"

	driver "github.com/go-sql-driver/mysql"
	"goim/internal/message"
)

func TestRetryMessageTransactionRetriesRolledBackDeadlocks(t *testing.T) {
	for _, number := range []uint16{1213, 1205} {
		calls := 0
		result, err := retryMessageTransaction(context.Background(), func() (message.Result, error) {
			calls++
			if calls < 3 {
				return message.Result{}, fmt.Errorf("statement failed: %w", &driver.MySQLError{Number: number})
			}
			return message.Result{MessageID: 42, Sequence: 8, Duplicate: true}, nil
		})
		if err != nil || calls != 3 || result.MessageID != 42 || !result.Duplicate {
			t.Fatalf("result=%+v calls=%d err=%v", result, calls, err)
		}
	}
}

func TestRetryMessageTransactionBoundedAndCancelable(t *testing.T) {
	for _, kind := range []string{"deadlock", "permanent", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			_, err := retryMessageTransaction(ctx, func() (message.Result, error) {
				calls++
				if kind == "canceled" {
					cancel()
				}
				if kind == "permanent" {
					return message.Result{}, errors.New("network failure")
				}
				return message.Result{}, &driver.MySQLError{Number: 1213}
			})
			if err == nil {
				t.Fatal("expected failure")
			}
			if kind == "deadlock" && calls != 4 {
				t.Fatalf("attempts=%d want 4", calls)
			}
			if kind != "deadlock" && calls != 1 {
				t.Fatalf("attempts=%d want 1", calls)
			}
			if kind == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}
