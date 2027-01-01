package reviewtask

import (
	"strings"
	"testing"
)

func TestOnlyAChangeShownInFullIsSeenWhole(t *testing.T) {
	for name, c := range map[string]struct {
		diff string
		want bool
	}{
		"short":         {"+a\n", true},
		"long":          {"+" + strings.Repeat("a", maxDiffShown) + "\n", false},
		"not as text":   {"diff --git a/x b/x\nBinary files a/x and b/x differ\n", false},
		"a line saying": {"+Binary files are fine\n", true},
	} {
		if got := whole(c.diff); got != c.want {
			t.Errorf("%s: whole = %v", name, got)
		}
	}
}
