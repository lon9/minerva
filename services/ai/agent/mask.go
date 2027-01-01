package agent

import (
	"regexp"
	"strings"
)

// MaskCategory names a kind of sensitive text the Masker removes before it
// reaches the model. The name appears in the placeholder and in Result.Masked,
// so the categories sent (or withheld) can be recorded without the values.
type MaskCategory string

const (
	MaskPrivateKey MaskCategory = "private_key"
	MaskToken      MaskCategory = "token"
	MaskKey        MaskCategory = "key"
	MaskSecret     MaskCategory = "secret"
	MaskEmail      MaskCategory = "email"
)

// MaskAll enables every category.
var MaskAll = []MaskCategory{MaskPrivateKey, MaskToken, MaskKey, MaskSecret, MaskEmail}

type maskRule struct {
	category MaskCategory
	re       *regexp.Regexp
	// keep is the number of leading capture groups preserved around the secret
	// (for example the variable name in NAME=value). Zero replaces the match.
	keep int
}

// Rules run in this order: whole-block and self-identifying formats first, so
// the looser NAME=value rule only sees what is left.
var maskRules = []maskRule{
	{MaskPrivateKey, regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`), 0},
	{MaskToken, regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]*`), 0},
	{MaskToken, regexp.MustCompile(`(?i)(\bBearer\s+)[A-Za-z0-9._~+/=-]{8,}`), 1},
	{MaskKey, regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b|\bsk-[A-Za-z0-9_-]{16,}|\bgh[pousr]_[A-Za-z0-9]{20,}|\bAIza[0-9A-Za-z_-]{35}`), 0},
	{MaskSecret, regexp.MustCompile(`(?i)(\b[A-Za-z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key|private[_-]?key|credential)[A-Za-z0-9_.-]*\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s,;"']+)`), 1},
	{MaskEmail, regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`), 0},
}

const redactedPrefix = "[REDACTED:"

// Masker replaces secrets and personal data in text bound for the model. It is
// stateless and safe for concurrent use; a nil Masker leaves text unchanged.
//
// Masking is a best-effort pattern match, not a guarantee: it narrows what an
// external provider sees but cannot recognise every secret format.
type Masker struct {
	rules []maskRule
}

// NewMasker enables the given categories. With none it masks nothing.
func NewMasker(categories ...MaskCategory) *Masker {
	enabled := make(map[MaskCategory]bool, len(categories))
	for _, c := range categories {
		enabled[c] = true
	}
	m := &Masker{}
	for _, r := range maskRules {
		if enabled[r.category] {
			m.rules = append(m.rules, r)
		}
	}
	return m
}

// Mask returns s with sensitive text replaced by [REDACTED:<category>], and the
// number of replacements per category.
func (m *Masker) Mask(s string) (string, map[MaskCategory]int) {
	if m == nil {
		return s, nil
	}
	var counts map[MaskCategory]int
	for _, r := range m.rules {
		s = r.re.ReplaceAllStringFunc(s, func(match string) string {
			prefix := ""
			if r.keep > 0 {
				sub := r.re.FindStringSubmatch(match)
				prefix = sub[1]
				if strings.HasPrefix(match[len(prefix):], redactedPrefix) {
					return match // already masked by an earlier rule
				}
			}
			if counts == nil {
				counts = make(map[MaskCategory]int)
			}
			counts[r.category]++
			return prefix + redactedPrefix + string(r.category) + "]"
		})
	}
	return s, counts
}

func addCounts(dst map[MaskCategory]int, src map[MaskCategory]int) map[MaskCategory]int {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[MaskCategory]int, len(src))
	}
	for c, n := range src {
		dst[c] += n
	}
	return dst
}
