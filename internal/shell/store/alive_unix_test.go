//go:build !windows

package store

import "testing"

func TestParseProcStatState(t *testing.T) {
	cases := []struct {
		raw  string
		want byte
		ok   bool
	}{
		{"123 (buddy) Z 1 2 3", 'Z', true},
		{"456 (my (odd) proc) R 4 5", 'R', true},
		{"789 (proc) X 0", 'X', true},
		{"malformed", 0, false},
		{"123 (proc)", 0, false},
		{"123 (proc)Z", 0, false},
	}
	for _, c := range cases {
		got, ok := parseProcStatState(c.raw)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("parseProcStatState(%q) = (%q,%v), want (%q,%v)", c.raw, got, ok, c.want, c.ok)
		}
	}
}
