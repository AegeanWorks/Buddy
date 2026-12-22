package attention_test

import (
	"math"
	"testing"

	"buddy/internal/attention"
)

func TestSalienceClamped(t *testing.T) {
	if got := attention.Salience(0.5, 0.8, 0.5, 1.0); math.Abs(got-0.9) > 1e-9 {
		t.Fatalf("expected 0.9, got %v", got)
	}
	if got := attention.Salience(5, 1, 5, 1); got != 1 {
		t.Fatalf("salience must clamp to 1, got %v", got)
	}
	if got := attention.Salience(-1, 1, -1, 1); got != 0 {
		t.Fatalf("salience must clamp to 0, got %v", got)
	}
	if got := attention.Salience(math.NaN(), 1, 0.5, 1); got != 0 {
		t.Fatalf("NaN salience must clamp to 0, got %v", got)
	}
}

func TestMismatchBounds(t *testing.T) {
	if got := attention.Mismatch(0.2, 0.2, 0.0, 0.0); got != 0 {
		t.Fatalf("at setpoints mismatch should be 0, got %v", got)
	}
	if got := attention.Mismatch(10, 0, 10, 0); got != 1 {
		t.Fatalf("mismatch must clamp to 1, got %v", got)
	}
	if got := attention.Mismatch(math.NaN(), 0, 0, 0); got != 0 {
		t.Fatalf("NaN mismatch must clamp to 0, got %v", got)
	}
}

func TestNoveltyAndSeenness(t *testing.T) {
	if attention.Novelty(attention.Seenness(0, 60)) != 0 {
		t.Fatal("age 0 should be fully seen (novelty 0)")
	}
	if attention.Novelty(0) != 1 {
		t.Fatal("unseen should be novelty 1")
	}
	if attention.Novelty(2) != 0 {
		t.Fatal("novelty must clamp to 0")
	}
	for _, tc := range []struct {
		age, half, want float64
	}{
		{-5, 60, 1},
		{30, 0, 0},
		{30, math.NaN(), 0},
		{math.NaN(), 60, 1},
	} {
		if got := attention.Seenness(tc.age, tc.half); got != tc.want {
			t.Fatalf("Seenness(%v,%v) = %v, want %v", tc.age, tc.half, got, tc.want)
		}
	}
}
