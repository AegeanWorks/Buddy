package retrieval_test

import (
	"testing"

	"buddy/internal/retrieval"
)

func TestSubstringBeatsUnrelatedAndVectorBeatsUnrelated(t *testing.T) {
	now := int64(100_000_000)
	docs := []retrieval.Doc{
		{ID: "exact", Source: "journal", Text: "I noticed alpha delta today", TsMs: now},
		{ID: "shared", Source: "journal", Text: "alpha gamma something", TsMs: now},
		{ID: "unrelated", Source: "journal", Text: "omega sigma tau", TsMs: now},
	}
	hits := retrieval.Rank(docs, "alpha delta", now, 0)
	if len(hits) != 3 {
		t.Fatalf("expected 3 hits, got %d", len(hits))
	}
	if hits[0].Doc.ID != "exact" || hits[0].Substring != 1 {
		t.Fatalf("exact substring should rank first: %+v", hits[0])
	}
	if hits[1].Doc.ID != "shared" || hits[1].Similarity <= hits[2].Similarity {
		t.Fatalf("vector-shared doc should beat unrelated: %+v", hits)
	}
}

func TestRecencyDecayAndTieBreaking(t *testing.T) {
	now := int64(200_000_000)
	old := retrieval.Doc{ID: "old", Source: "notes", Text: "same text", TsMs: now - 48*3600*1000}
	fresh := retrieval.Doc{ID: "fresh", Source: "notes", Text: "same text", TsMs: now}
	hits := retrieval.Rank([]retrieval.Doc{old, fresh}, "same", now, 0)
	if hits[0].Doc.ID != "fresh" || hits[0].Recency <= hits[1].Recency {
		t.Fatalf("newer doc should win recency tie: %+v", hits)
	}
	// Equal score/timestamps break ties deterministically by id then source.
	ties := retrieval.Rank([]retrieval.Doc{
		{ID: "b", Source: "notes", Text: "x", TsMs: 1},
		{ID: "a", Source: "notes", Text: "x", TsMs: 1},
	}, "x", 1, 0)
	if ties[0].Doc.ID != "a" || ties[1].Doc.ID != "b" {
		t.Fatalf("ties not sorted by id: %+v", ties)
	}
}

func TestRankTimestampEdgesLimitsAndSourceTieBreak(t *testing.T) {
	now := int64(1000)
	future := retrieval.Rank([]retrieval.Doc{{ID: "future", Text: "x", TsMs: now + 10_000}}, "x", now, 0)
	if len(future) != 1 || future[0].Recency != 1 {
		t.Fatalf("future timestamp must clamp to fresh: %+v", future)
	}
	const maxI64 int64 = 1<<63 - 1
	const minI64 int64 = -1 << 63
	extreme := retrieval.Rank([]retrieval.Doc{{ID: "extreme", Text: "x", TsMs: minI64}}, "x", maxI64, 0)
	if len(extreme) != 1 || extreme[0].Recency != 0 {
		t.Fatalf("extreme timestamp overflowed recency: %+v", extreme)
	}
	off := retrieval.Rank([]retrieval.Doc{
		{ID: "neg", Text: "x", TsMs: -1},
		{ID: "zero-now", Text: "x", TsMs: 5},
	}, "x", 0, 0)
	for _, h := range off {
		if h.Recency != 0 {
			t.Fatalf("recency should be off for non-positive timestamps: %+v", h)
		}
	}
	docs := []retrieval.Doc{
		{ID: "a", Source: "b", Text: "x", TsMs: 1},
		{ID: "b", Source: "b", Text: "x", TsMs: 1},
		{ID: "c", Source: "b", Text: "x", TsMs: 1},
	}
	for _, limit := range []int{-1, 0, 2, 3, 4} {
		want := len(docs)
		if limit > 0 && limit < want {
			want = limit
		}
		if hits := retrieval.Rank(docs, "x", 1, limit); len(hits) != want {
			t.Fatalf("limit %d returned %d hits, want %d", limit, len(hits), want)
		}
	}
	ties := retrieval.Rank([]retrieval.Doc{
		{ID: "same", Source: "b", Text: "x", TsMs: 1},
		{ID: "same", Source: "a", Text: "x", TsMs: 1},
	}, "x", 1, 0)
	if len(ties) != 2 || ties[0].Doc.Source != "a" || ties[1].Doc.Source != "b" {
		t.Fatalf("source tie-break failed: %+v", ties)
	}
}

func TestLimitAndEmptyQueryRecency(t *testing.T) {
	now := int64(300_000_000)
	docs := []retrieval.Doc{
		{ID: "a", Text: "one", TsMs: now - 1000},
		{ID: "b", Text: "two", TsMs: now},
		{ID: "c", Text: "three", TsMs: now - 5000},
	}
	if hits := retrieval.Rank(docs, "", now, 2); len(hits) != 2 || hits[0].Doc.ID != "b" {
		t.Fatalf("empty query should rank recency with limit 2: %+v", hits)
	}
}
