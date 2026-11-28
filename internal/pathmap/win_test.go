package pathmap_test

import (
	"testing"

	"holytranscode/internal/pathmap"
)

func TestIsAbsWindows(t *testing.T) {
	for _, p := range []string{`C:\Users\x`, `C:\Users\x`, `c:/users/x`, `/data`} {
		if !pathmap.IsAbs(p) {
			t.Errorf("%q should be absolute", p)
		}
	}
	for _, p := range []string{`relative`, `C:`, `\server\share`, ``} {
		if pathmap.IsAbs(p) {
			t.Errorf("%q should not be absolute", p)
		}
	}
}
