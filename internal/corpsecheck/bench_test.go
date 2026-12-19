package corpsecheck_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/corpsecheck"
	"buddy/internal/shell/store"
)

func benchLogRecords() []store.Sequenced {
	recs := make([]store.Sequenced, 0, 8000)
	var seq uint64
	add := func(ev core.Event) {
		seq++
		recs = append(recs, store.Sequenced{Seq: seq, Kind: ev.Kind(), Event: ev})
	}
	add(core.Genesis{OrganismID: "bench"})
	for i := 0; i < 4000; i++ {
		add(core.Tick{Ts: int64(i) * 500, Dt: int64(500e6)})
		if i%200 == 0 {
			add(core.EffectRequested{ID: "e-0000000000000001", Type: "write-journal", KindName: "noticed"})
			add(core.EffectPlanned{ID: "e-0000000000000001", Type: "write-journal", Path: "p", ContentHash: "h"})
			add(core.EffectDone{ID: "e-0000000000000001", OK: true, Hash: "h"})
		}
		if i%900 == 0 {
			add(core.Slept{Energy: 0.9})
		}
	}
	return recs
}

func BenchmarkFromLog(b *testing.B) {
	recs := benchLogRecords()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _ = corpsecheck.FromLogWithStats(recs)
	}
}

func BenchmarkEvaluate(b *testing.B) {
	cfg := config.Default()
	_ = cfg
	samples, _ := corpsecheck.FromLog(benchLogRecords())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = corpsecheck.Evaluate(samples, 1.0)
	}
}
