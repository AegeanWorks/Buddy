package run

import (
	"testing"
	"time"
)

func TestColdScanTripBudget(t *testing.T) {
	if _, ok := coldScanTrip(50*time.Millisecond, 100*time.Millisecond); ok {
		t.Fatal("under-budget cold scan must not log a BudgetTrip")
	}
	if _, ok := coldScanTrip(100*time.Millisecond, 100*time.Millisecond); ok {
		t.Fatal("cold scan at exactly the budget must not log a BudgetTrip")
	}
	trip, ok := coldScanTrip(150*time.Millisecond, 100*time.Millisecond)
	if !ok || trip.WorkMs != 150 || trip.BudgetMs != 100 {
		t.Fatalf("cold-scan BudgetTrip = %+v, ok=%v", trip, ok)
	}
	// Zero budget falls back to the 100ms cold tier.
	if _, ok := coldScanTrip(99*time.Millisecond, 0); ok {
		t.Fatal("default cold budget must be 100ms")
	}
}
