package effect

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
)

// ArtifactMatches reports whether path exists and its bytes hash to contentHash.
// Used by boot reconciliation to distinguish "effect ran" from "effect lost".
func ArtifactMatches(path, contentHash string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]) == contentHash
}
