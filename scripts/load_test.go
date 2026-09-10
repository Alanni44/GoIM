package main

import (
	"testing"
	"time"
)

func TestPercentileReturnsNearestRankLatency(t *testing.T) {
	values := []time.Duration{40 * time.Millisecond, 10 * time.Millisecond, 30 * time.Millisecond, 20 * time.Millisecond}

	if got := percentile(values, 50); got != 20*time.Millisecond {
		t.Fatalf("p50 = %s, want 20ms", got)
	}
	if got := percentile(values, 95); got != 40*time.Millisecond {
		t.Fatalf("p95 = %s, want 40ms", got)
	}
}

func TestPercentileReturnsZeroForNoAcknowledgements(t *testing.T) {
	if got := percentile(nil, 99); got != 0 {
		t.Fatalf("empty percentile = %s, want 0", got)
	}
}

func TestStatsTracksDuplicatesAndAcknowledgementLatency(t *testing.T) {
	var stats stats
	stats.recordAck(15*time.Millisecond, false)
	stats.recordAck(20*time.Millisecond, false)
	stats.recordReceived(101)
	stats.recordReceived(101)

	if stats.acknowledged != 2 || stats.duplicates != 1 || stats.received != 2 {
		t.Fatalf("acknowledged=%d duplicates=%d received=%d, want 2 acknowledgements, 1 duplicate, 2 received", stats.acknowledged, stats.duplicates, stats.received)
	}
}
