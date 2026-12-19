package vectors_test

import (
	"math"
	"testing"

	"buddy/internal/vectors"
)

func TestEmbedDeterministicAndIdenticalCosine(t *testing.T) {
	a := vectors.Embed("Sleep restores energy every night")
	b := vectors.Embed("sleep restores energy every night!")
	if a != b {
		t.Fatal("embedding must be deterministic/case/punctuation insensitive")
	}
	if c := vectors.Cosine(a, b); math.Abs(c-1) > 1e-5 {
		t.Fatalf("identical text cosine = %v, want 1", c)
	}
}

func TestSharedTokensRaiseSimilarity(t *testing.T) {
	base := vectors.Embed("buddy notices novel items in the inbox")
	related := vectors.Embed("novel inbox items are noticed")
	unrelated := vectors.Embed("gamma delta epsilon zeta")
	if c := vectors.Cosine(base, related); c <= 0.2 {
		t.Fatalf("shared-token cosine too low: %v", c)
	}
	if c := vectors.Cosine(base, unrelated); math.Abs(c) > 0.2 {
		t.Fatalf("unrelated cosine unexpectedly high: %v", c)
	}
}

func TestEmptyAndUnicodeTokens(t *testing.T) {
	if v := vectors.Embed("   !!!  "); vectors.Cosine(v, vectors.Embed("x")) != 0 {
		t.Fatal("empty vector should have zero cosine")
	}
	v1 := vectors.Embed("Uyku enerjiyi geri yükler")
	v2 := vectors.Embed("uyku enerjiyi geri yükler")
	if v1 != v2 {
		t.Fatal("unicode lowercase tokens should match")
	}
	if c := vectors.Cosine(v1, v2); math.Abs(c-1) > 1e-5 {
		t.Fatalf("unicode identical cosine = %v", c)
	}
}
