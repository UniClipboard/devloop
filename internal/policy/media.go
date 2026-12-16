package policy

import (
	"net/url"
	"regexp"
	"strings"
)

// PRMediaMissingError is the fail-closed actionable error returned when a PR
// requires uploaded visual media but lacks valid image or video attachments.
const PRMediaMissingError = "PR description must include uploaded visual media (image or video attachment, e.g. via `gh pr create --attach` or `gh pr edit --attach`)"

var (
	reHTMLComment   = regexp.MustCompile(`(?s)<!--.*?-->`)
	reFencedBacktic = regexp.MustCompile("(?s)```[^`]*```")
	reFencedTilde   = regexp.MustCompile(`(?s)~~~[^~]*~~~`)
	reInlineCode    = regexp.MustCompile("`[^`\n]*`")

	reGitHubAttachment = regexp.MustCompile(`https://(?:github\.com/user-attachments/assets/[^\s<>"')\]]+|(?:private-)?user-images\.githubusercontent\.com/[^\s<>"')\]]+|github\.com/[^/\s<>"')\]]+/[^/\s<>"')\]]+/assets/[^\s<>"')\]]+)`)
	reMarkdownImage    = regexp.MustCompile(`!\[[^\]]*\]\(\s*([^)\s]+)(?:\s+["'][^"']*["'])?\s*\)`)
	reHTMLMediaSrc     = regexp.MustCompile(`(?is)<(?:img|video|source)\b[^>]*?\bsrc\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))`)
)

// HasUploadedPRMedia reports whether a PR description body contains at least one
// real uploaded HTTPS image or video attachment outside HTML comments and code blocks.
// Un-uploaded local relative paths (e.g. ./foo.png), insecure http:// or file:// URLs,
// data URIs, and empty/placeholder URLs are rejected.
func HasUploadedPRMedia(body string) bool {
	if strings.TrimSpace(body) == "" {
		return false
	}
	// Strip comments and code spans/blocks so templates or examples cannot satisfy the guard.
	clean := reHTMLComment.ReplaceAllString(body, " ")
	clean = reFencedBacktic.ReplaceAllString(clean, " ")
	clean = reFencedTilde.ReplaceAllString(clean, " ")
	clean = reInlineCode.ReplaceAllString(clean, " ")

	// 1. Direct GitHub uploaded attachment URLs (including bare video URLs rendered by GitHub).
	for _, match := range reGitHubAttachment.FindAllString(clean, -1) {
		if isValidHTTPSMediaURL(match) {
			return true
		}
	}

	// 2. Markdown image embeds: ![alt](https://...)
	for _, m := range reMarkdownImage.FindAllStringSubmatch(clean, -1) {
		if len(m) >= 2 && isValidHTTPSMediaURL(m[1]) {
			return true
		}
	}

	// 3. HTML <img>, <video>, or <source> tags with an https:// src attribute.
	for _, m := range reHTMLMediaSrc.FindAllStringSubmatch(clean, -1) {
		raw := firstNonEmptyStr(m[1], m[2], m[3])
		if isValidHTTPSMediaURL(raw) {
			return true
		}
	}

	return false
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func isValidHTTPSMediaURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	raw = strings.Trim(raw, "<>")
	if raw == "" || !strings.HasPrefix(raw, "https://") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" || !strings.Contains(host, ".") || strings.Contains(host, "..") || strings.ContainsAny(host, "<>{}|\\^` ") {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	p := strings.TrimSpace(u.Path)
	if p == "" || p == "/" || p == "/..." || strings.Contains(p, "...") || strings.ContainsAny(p, "<>{}|\\^` ") {
		return false
	}
	return true
}
