package run

import (
	"testing"
	"time"
)

// System sleep or a wall-clock set makes the wall and monotonic intervals
// disagree; the stall detector must treat that as a baseline reset, not a stall.
func TestClockDiverged(t *testing.T) {
	cases := []struct {
		name       string
		wall, mono time.Duration
		want       bool
	}{
		{"equal", 500 * time.Millisecond, 500 * time.Millisecond, false},
		{"within 1s tolerance", 1500 * time.Millisecond, time.Second, false},
		{"system sleep wall jump", 90 * time.Second, 500 * time.Millisecond, true},
		{"wall set backward", -time.Minute, 500 * time.Millisecond, true},
	}
	for _, c := range cases {
		if got := clockDiverged(c.wall, c.mono); got != c.want {
			t.Errorf("%s: clockDiverged(%s,%s)=%v want %v", c.name, c.wall, c.mono, got, c.want)
		}
	}
}
