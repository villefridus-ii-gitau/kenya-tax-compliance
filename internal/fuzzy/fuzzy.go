// Package fuzzy provides forgiving string matching for user-supplied identifiers:
// separator/case-insensitive keys and Levenshtein-based "did you mean" suggestions.
// It never guesses when two candidates are equally close.
package fuzzy

import (
	"strings"
	"unicode"
)

// Key reduces a value to a separator-insensitive lowercase key:
// "Horse Racing", "horse_racing" and "HorseRacing" all become "horseracing".
func Key(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Levenshtein returns the edit distance between a and b (in runes).
func Levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 0
			if ra[i-1] != rb[j-1] {
				cost = 1
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}

func min3(a, b, c int) int {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}

// Closest returns the candidate whose key is closest to input's key.
// It reports ok=false when nothing is within maxDist edits, or when two
// different candidates tie for the best distance (ambiguous input must
// never be silently mapped to an arbitrary meaning).
func Closest(input string, candidates []string, maxDist int) (best string, dist int, ok bool) {
	key := Key(input)
	if key == "" {
		return "", 0, false
	}
	bestDist := maxDist + 1
	tied := false
	for _, cand := range candidates {
		ck := Key(cand)
		if ck == "" {
			continue
		}
		d := Levenshtein(key, ck)
		switch {
		case d < bestDist:
			best, bestDist, tied = cand, d, false
		case d == bestDist && ck != Key(best):
			tied = true
		}
	}
	if best == "" || tied || bestDist > maxDist {
		return "", bestDist, false
	}
	return best, bestDist, true
}

// Suggest returns a "did you mean" candidate for input among candidates, or "".
// The allowed distance grows with input length: 1 edit for short words,
// 2 for words of 8+ key characters.
func Suggest(input string, candidates []string) string {
	key := Key(input)
	maxDist := 1
	if len([]rune(key)) >= 8 {
		maxDist = 2
	}
	if best, _, ok := Closest(input, candidates, maxDist); ok {
		return best
	}
	return ""
}

// DidYouMean formats a suggestion suffix for error messages: ` (did you mean "x"?)`.
func DidYouMean(input string, candidates []string) string {
	if s := Suggest(input, candidates); s != "" {
		return " (did you mean \"" + s + "\"?)"
	}
	return ""
}
