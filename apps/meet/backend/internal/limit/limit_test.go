package limit

import (
	"context"
	"testing"
	"time"

	"riwaq/common/testkit"
)

// Guessing meeting codes stops being answered; another address isn't affected.
func TestLimit(t *testing.T) {
	l := &Limiter{KV: testkit.Valkey(t)}
	ctx := context.Background()
	rule := Rule{"test", 5, time.Hour}
	for i := range 5 {
		if err := l.Allow(ctx, rule, "10.0.0.1"); err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	for range 3 {
		if err := l.Allow(ctx, rule, "10.0.0.1"); err != ErrTooMany {
			t.Fatalf("got %v, want refused", err)
		}
	}
	if err := l.Allow(ctx, rule, "10.0.0.2"); err != nil {
		t.Fatalf("another address: %v", err)
	}
}
