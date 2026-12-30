package publish

import (
	"testing"
	"time"
)

func TestEstimateFreshness(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		offset time.Duration
		fresh  bool
	}{
		{0, true},
		{-24 * time.Hour, true},
		{-24*time.Hour - time.Nanosecond, false},
		{time.Nanosecond, false},
	} {
		if got := freshEstimate(now.Add(tt.offset), now); got != tt.fresh {
			t.Errorf("offset %s: got %v, want %v", tt.offset, got, tt.fresh)
		}
	}
}
