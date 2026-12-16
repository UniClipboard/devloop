package policy

import (
	"errors"
	"path"
	"strings"
)

// ValidateGlob checks that a repository policy glob pattern is well-formed.
func ValidateGlob(pattern string) error {
	if strings.TrimSpace(pattern) == "" {
		return errors.New("empty glob pattern")
	}
	if strings.Contains(pattern, "\\") {
		return errors.New("glob pattern must use forward slashes")
	}
	if strings.HasPrefix(pattern, "/") {
		return errors.New("glob pattern must be repository-relative")
	}
	expanded, err := expandBraces(pattern)
	if err != nil {
		return err
	}
	for _, p := range expanded {
		for _, seg := range strings.Split(p, "/") {
			if seg == "**" {
				continue
			}
			if strings.Contains(seg, "**") {
				return errors.New("double-star wildcard must occupy a full path segment: " + pattern)
			}
			if _, err := path.Match(seg, ""); err != nil {
				return errors.New("invalid glob segment " + seg + ": " + err.Error())
			}
		}
	}
	return nil
}

// MatchGlob reports whether slash-separated file path p matches pattern.
// Supports '*', '?', full-segment '**', and single-level '{a,b,c}' brace expansion.
func MatchGlob(pattern, p string) bool {
	p = strings.TrimPrefix(path.Clean(p), "./")
	expanded, err := expandBraces(pattern)
	if err != nil {
		return false
	}
	pathSegs := strings.Split(p, "/")
	for _, exp := range expanded {
		patSegs := strings.Split(exp, "/")
		if matchSegments(patSegs, pathSegs) {
			return true
		}
	}
	return false
}

// MatchAnyGlob reports whether p matches any pattern in patterns.
func MatchAnyGlob(patterns []string, p string) bool {
	for _, pat := range patterns {
		if MatchGlob(pat, p) {
			return true
		}
	}
	return false
}

func matchSegments(pat, segs []string) bool {
	// Dynamic programming / memoized segment match for '**' support.
	dp := make([][]bool, len(pat)+1)
	for i := range dp {
		dp[i] = make([]bool, len(segs)+1)
	}
	dp[0][0] = true
	for i := 1; i <= len(pat); i++ {
		if pat[i-1] == "**" {
			dp[i][0] = dp[i-1][0]
		}
	}
	for i := 1; i <= len(pat); i++ {
		for j := 1; j <= len(segs); j++ {
			if pat[i-1] == "**" {
				dp[i][j] = dp[i-1][j] || dp[i][j-1]
			} else if ok, err := path.Match(pat[i-1], segs[j-1]); err == nil && ok {
				dp[i][j] = dp[i-1][j-1]
			}
		}
	}
	return dp[len(pat)][len(segs)]
}

func expandBraces(pattern string) ([]string, error) {
	open := strings.IndexByte(pattern, '{')
	if open < 0 {
		if strings.IndexByte(pattern, '}') >= 0 {
			return nil, errors.New("unmatched '}' in glob pattern: " + pattern)
		}
		return []string{pattern}, nil
	}
	depth := 0
	closeIdx := -1
	for i := open; i < len(pattern); i++ {
		switch pattern[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				closeIdx = i
			}
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx < 0 {
		return nil, errors.New("unclosed '{' in glob pattern: " + pattern)
	}
	prefix := pattern[:open]
	body := pattern[open+1 : closeIdx]
	suffix := pattern[closeIdx+1:]
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("empty brace expansion in glob pattern: " + pattern)
	}
	parts := splitTopLevelCommas(body)
	if len(parts) == 0 {
		return nil, errors.New("empty brace alternatives in glob pattern: " + pattern)
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		sub, err := expandBraces(prefix + part + suffix)
		if err != nil {
			return nil, err
		}
		out = append(out, sub...)
	}
	return out, nil
}

func splitTopLevelCommas(s string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}
