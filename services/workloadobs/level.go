package workloadobs

import (
	"fmt"
	"strings"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

// severity is one level and the ways a line spells it.
type severity struct {
	level workloadobsv1.LogLevel
	words []string
	// numbers are pino's numeric values of "level".
	numbers []string
}

var severities = []severity{
	{workloadobsv1.LogLevel_LOG_LEVEL_INFO, []string{"info", "notice"}, []string{"30"}},
	{workloadobsv1.LogLevel_LOG_LEVEL_WARN, []string{"warn", "warning"}, []string{"40"}},
	{workloadobsv1.LogLevel_LOG_LEVEL_ERROR, []string{"error", "fatal", "panic", "critical"}, []string{"50", "60"}},
}

// levelPattern is the regex over a line's text that matches lines at minimum or
// above. The collector sets no level field, so it reads the usual spellings: a
// JSON or logfmt level/severity/lvl field, a bracketed word, or an upper-case
// word standing on its own.
func levelPattern(minimum workloadobsv1.LogLevel) (string, error) {
	if _, ok := workloadobsv1.LogLevel_name[int32(minimum)]; !ok {
		return "", fmt.Errorf("%w: unknown min_level", ErrInvalidArgument)
	}
	var words, upper, numbers []string
	for _, s := range severities {
		if s.level < minimum {
			continue
		}
		numbers = append(numbers, s.numbers...)
		for _, w := range s.words {
			words = append(words, w)
			upper = append(upper, strings.ToUpper(w))
		}
	}
	oneOf := func(values []string) string { return "(?:" + strings.Join(values, "|") + ")" }
	return strings.Join([]string{
		`(?i:"(?:level|severity|lvl)"\s*:\s*"` + oneOf(words) + `"` +
			`|\b(?:level|severity|lvl)="?` + oneOf(words) + `\b` +
			`|\[` + oneOf(words) + `\])`,
		`"level"\s*:\s*` + oneOf(numbers) + `\b`,
		`(?:^|[\s|])` + oneOf(upper) + `(?:[:\s|]|$)`,
	}, "|"), nil
}
