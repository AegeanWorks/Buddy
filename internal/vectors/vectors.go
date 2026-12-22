// Package vectors is a deterministic, dependency-free lexical vector space:
// lowercased word tokens are hashed (FNV-1a, signed) into a fixed 256-dim
// vector and L2-normalized for cosine similarity. No model, no RNG, no I/O.
package vectors

import (
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

// Dim is the fixed vector dimension.
const Dim = 256

const maxTokens = 2048

type Vector [Dim]float32

func hashToken(tok string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(tok))
	return h.Sum64()
}

func tokenize(text string) []string {
	out := make([]string, 0, 16)
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			// Stop before starting a token past the cap so a partially accumulated
			// trailing token is never silently written.
			if len(out) >= maxTokens {
				break
			}
			b.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	if len(out) < maxTokens {
		flush()
	}
	return out
}

// Embed maps text to an L2-normalized signed hashed bag-of-words vector.
// The zero vector is returned for text with no tokens.
func Embed(text string) Vector {
	var v Vector
	for _, tok := range tokenize(text) {
		sum := hashToken(tok)
		idx := int(sum % Dim)
		if sum&(1<<63) != 0 {
			v[idx]--
		} else {
			v[idx]++
		}
	}
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm > 0 {
		inv := float32(1 / math.Sqrt(norm))
		for i := range v {
			v[i] *= inv
		}
	}
	return v
}

// Cosine returns cosine similarity in [-1,1]; zero for a zero vector.
func Cosine(a, b Vector) float64 {
	var dot, na, nb float64
	for i := 0; i < Dim; i++ {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	c := dot / math.Sqrt(na*nb)
	if math.IsNaN(c) {
		return 0
	}
	if c > 1 {
		c = 1
	} else if c < -1 {
		c = -1
	}
	return c
}
