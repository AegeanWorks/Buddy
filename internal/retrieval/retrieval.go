// Package retrieval ranks memory documents by recency, substring match, and
// deterministic vector similarity (plan §4 retrieval = recency + substring;
// C-tier vector extension). Pure and deterministic: ties break by recency,
// then id, then source.
package retrieval

import (
	"math"
	"sort"
	"strings"

	"buddy/internal/vectors"
)

const (
	recencyHalfLifeMs = 24 * 60 * 60 * 1000
	wRecency          = 0.2
	wSubstring        = 0.5
	wVector           = 0.3
)

type Doc struct {
	ID     string
	Source string
	Text   string
	TsMs   int64
}

type Hit struct {
	Doc        Doc
	Score      float64
	Recency    float64
	Substring  float64
	Similarity float64
}

// Rank returns documents ordered by score = wR*recency + wS*substring +
// wV*vector similarity. limit <= 0 means no limit.
func Rank(docs []Doc, query string, nowMs int64, limit int) []Hit {
	q := strings.ToLower(strings.TrimSpace(query))
	qVec := vectors.Embed(q)
	hits := make([]Hit, 0, len(docs))
	for _, d := range docs {
		rec := 0.0
		if d.TsMs > 0 && nowMs > 0 {
			// Compute the age in float64 so extreme/min timestamps cannot overflow
			// int64 subtraction and wrap into a negative (fresh) age.
			age := float64(nowMs) - float64(d.TsMs)
			if age < 0 {
				age = 0
			}
			rec = math.Exp(-math.Ln2 * age / float64(recencyHalfLifeMs))
		}
		sub := 0.0
		if q != "" && strings.Contains(strings.ToLower(d.Text), q) {
			sub = 1
		}
		sim := 0.0
		if q != "" {
			sim = vectors.Cosine(qVec, vectors.Embed(d.Text))
			if sim < 0 {
				sim = 0 // negative lexical collisions are not relevance
			}
		}
		score := wRecency*rec + wSubstring*sub + wVector*sim
		hits = append(hits, Hit{Doc: d, Score: score, Recency: rec, Substring: sub, Similarity: sim})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Doc.TsMs != hits[j].Doc.TsMs {
			return hits[i].Doc.TsMs > hits[j].Doc.TsMs
		}
		if hits[i].Doc.ID != hits[j].Doc.ID {
			return hits[i].Doc.ID < hits[j].Doc.ID
		}
		return hits[i].Doc.Source < hits[j].Doc.Source
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}
