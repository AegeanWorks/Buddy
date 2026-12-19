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
