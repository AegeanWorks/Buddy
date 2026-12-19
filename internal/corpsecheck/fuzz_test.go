package corpsecheck_test

import (
	"fmt"
	"math"
	"testing"

	"buddy/internal/core"
	"buddy/internal/corpsecheck"
)

// Arbitrary sample streams must never panic Evaluate and must keep all verdict
// statistics finite.
func FuzzEvaluateArbitrarySamples(f *testing.F) {
	f.Add([]byte{1, 0, 1, 2, 1, 0, 2, 3, 1, 0, 3, 4})
	f.Add([]byte{2, 0, 60, 1, 2, 1, 120, 2})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 512 {
			return
		}
		var samples []corpsecheck.Sample
		for i := 0; i+3 < len(data) && len(samples) < 128; i += 4 {
			samples = append(samples, corpsecheck.Sample{
				Action:       core.Action(data[i] % 4),
				Mode:         core.Mode(data[i+1] % 3),
				TsMs:         int64(data[i+2]) * 1000,
				TemplateHash: fmt.Sprintf("%x", data[i+3]),
				JournalHash:  fmt.Sprintf("jh-%x", data[i+3]),
			})
		}
		v := corpsecheck.Evaluate(samples, 1.0)
		for name, val := range map[string]float64{
			"entropy": v.Entropy, "per_hour": v.JournalPerHour, "cv": v.IntervalCV,
			"autocorr": v.Autocorr1, "peak": v.SpectralPeak, "gap": v.MaxAwakeGapS,
		} {
			if math.IsNaN(val) || math.IsInf(val, 0) {
				t.Fatalf("%s became non-finite: %v", name, val)
			}
		}
	})
}
