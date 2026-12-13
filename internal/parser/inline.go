package parser

import (
	"net/url"
	"strings"
	"unicode"
)

// TokenKind identifies an inline element inside a rendered outliner block.
type TokenKind int

const (
	TokenText TokenKind = iota
	TokenPageLink
	TokenTag
	TokenCode
	TokenHighlight
	TokenURL
	TokenBold
	TokenItalic
	TokenStrike
)

// ParseLinePrefix detects Markdown block-level prefixes at the start of a line:
// "# " (H1), "## " (H2), "### " (H3), or "> " (blockquote).
// "#tag" without a space is NOT treated as a heading.
func ParseLinePrefix(line string) (headingLevel int, isQuote bool, body string) {
	switch {
	case strings.HasPrefix(line, "### "):
		return 3, false, line[4:]
	case strings.HasPrefix(line, "## "):
		return 2, false, line[3:]
	case strings.HasPrefix(line, "# "):
		return 1, false, line[2:]
	case strings.HasPrefix(line, "> "):
		return 0, true, line[2:]
	default:
		return 0, false, line
	}
}

// Token is one inline segment parsed from block source text.
type Token struct {
	Kind TokenKind
	Text string // display text (for TokenURL: custom Markdown label if provided, else "")
	URL  string // populated for TokenURL
	Raw  string // original source slice
}

// ParseInline splits a block's raw text into inline tokens for rendered display.
func ParseInline(s string) []Token {
	if s == "" {
		return nil
	}
	var out []Token
	var plain strings.Builder
	flush := func() {
		if plain.Len() > 0 {
			out = append(out, Token{Kind: TokenText, Text: plain.String(), Raw: plain.String()})
			plain.Reset()
		}
	}

	i := 0
	for i < len(s) {
		// [[Page Link]]
		if strings.HasPrefix(s[i:], "[[") {
			if end := strings.Index(s[i+2:], "]]"); end > 0 {
				target := s[i+2 : i+2+end]
				if !strings.ContainsAny(target, "\n\r") {
					flush()
					raw := s[i : i+2+end+2]
					out = append(out, Token{Kind: TokenPageLink, Text: target, Raw: raw})
					i += len(raw)
					continue
				}
			}
		}

		// Markdown external link: [label](https://...) or [label](http://...)
		if s[i] == '[' && !strings.HasPrefix(s[i:], "[[") {
			if label, rawURL, rawLen, ok := parseMarkdownURL(s[i:]); ok {
				flush()
				out = append(out, Token{Kind: TokenURL, Text: label, URL: rawURL, Raw: s[i : i+rawLen]})
				i += rawLen
				continue
			}
		}

		// Bare URL: https://... or http://...
		if strings.HasPrefix(s[i:], "https://") || strings.HasPrefix(s[i:], "http://") {
			if rawURL, rawLen, ok := parseBareURL(s[i:]); ok {
				flush()
				out = append(out, Token{Kind: TokenURL, Text: "", URL: rawURL, Raw: s[i : i+rawLen]})
				i += rawLen
				continue
			}
		}

		// ==Highlight==
		if strings.HasPrefix(s[i:], "==") {
			if end := strings.Index(s[i+2:], "=="); end > 0 {
				body := s[i+2 : i+2+end]
				if !strings.ContainsAny(body, "\n\r") {
					flush()
					raw := s[i : i+2+end+2]
					out = append(out, Token{Kind: TokenHighlight, Text: body, Raw: raw})
					i += len(raw)
					continue
				}
			}
		}

		// **Bold**
		if strings.HasPrefix(s[i:], "**") {
			if end := strings.Index(s[i+2:], "**"); end > 0 {
				body := s[i+2 : i+2+end]
				if !strings.ContainsAny(body, "\n\r") && strings.TrimSpace(body) != "" {
					flush()
					raw := s[i : i+2+end+2]
					out = append(out, Token{Kind: TokenBold, Text: body, Raw: raw})
					i += len(raw)
					continue
				}
			}
		}

		// ~~Strikethrough~~
		if strings.HasPrefix(s[i:], "~~") {
			if end := strings.Index(s[i+2:], "~~"); end > 0 {
				body := s[i+2 : i+2+end]
				if !strings.ContainsAny(body, "\n\r") && strings.TrimSpace(body) != "" {
					flush()
					raw := s[i : i+2+end+2]
					out = append(out, Token{Kind: TokenStrike, Text: body, Raw: raw})
					i += len(raw)
					continue
				}
			}
		}

		// *Italic* (single *, must not start/end with space so math like "3 * 4 * 5" stays plain text)
		if s[i] == '*' && !strings.HasPrefix(s[i:], "**") {
			if end := strings.IndexByte(s[i+1:], '*'); end > 0 {
				body := s[i+1 : i+1+end]
				if !strings.ContainsAny(body, "\n\r") &&
					!strings.HasPrefix(body, " ") && !strings.HasSuffix(body, " ") {
					flush()
					raw := s[i : i+1+end+1]
					out = append(out, Token{Kind: TokenItalic, Text: body, Raw: raw})
					i += len(raw)
					continue
				}
			}
		}

		// `inline code`
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end > 0 {
				body := s[i+1 : i+1+end]
				if !strings.ContainsAny(body, "\n\r") {
					flush()
					raw := s[i : i+1+end+1]
					out = append(out, Token{Kind: TokenCode, Text: body, Raw: raw})
					i += len(raw)
					continue
				}
			}
		}

		// #tag (only at start of string or preceded by whitespace / CJK punctuation)
		if s[i] == '#' && (i == 0 || isTagBoundaryBefore(s[:i])) {
			j := i + 1
			for j < len(s) {
				r, sz := decodeRuneAt(s, j)
				if !isTagRune(r) {
					break
				}
				j += sz
			}
			if j > i+1 {
				flush()
				raw := s[i:j]
				out = append(out, Token{Kind: TokenTag, Text: raw, Raw: raw})
				i = j
				continue
			}
		}

		_, sz := decodeRuneAt(s, i)
		plain.WriteString(s[i : i+sz])
		i += sz
	}
	flush()
	return out
}

func parseMarkdownURL(s string) (label, rawURL string, consumed int, ok bool) {
	closeBracket := strings.IndexByte(s[1:], ']')
	if closeBracket <= 0 {
		return "", "", 0, false
	}
	label = s[1 : 1+closeBracket]
	if strings.ContainsAny(label, "\n\r[") {
		return "", "", 0, false
	}
	rest := s[1+closeBracket+1:]
	if !strings.HasPrefix(rest, "(") {
		return "", "", 0, false
	}
	closeParen := strings.IndexByte(rest[1:], ')')
	if closeParen <= 0 {
		return "", "", 0, false
	}
	rawURL = strings.TrimSpace(rest[1 : 1+closeParen])
	if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://") {
		return "", "", 0, false
	}
	if strings.ContainsAny(rawURL, " \t\n\r") {
		return "", "", 0, false
	}
	consumed = 1 + closeBracket + 1 + 1 + closeParen + 1
	return label, rawURL, consumed, true
}

func parseBareURL(s string) (rawURL string, consumed int, ok bool) {
	j := 0
	for j < len(s) {
		r, sz := decodeRuneAt(s, j)
		if unicode.IsSpace(r) || r == '<' || r == '>' || r == '"' || r == '\'' || isCJKCharOrPunct(r) {
			break
		}
		j += sz
	}
	cand := s[:j]
	// Trim trailing sentence punctuation that is almost never part of a pasted URL.
	for len(cand) > 0 {
		last := cand[len(cand)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?':
			cand = cand[:len(cand)-1]
			continue
		case ')':
			if strings.Count(cand, "(") < strings.Count(cand, ")") {
				cand = cand[:len(cand)-1]
				continue
			}
		case ']':
			if strings.Count(cand, "[") < strings.Count(cand, "]") {
				cand = cand[:len(cand)-1]
				continue
			}
		}
		break
	}
	u, err := url.Parse(cand)
	if err != nil || u.Host == "" {
		return "", 0, false
	}
	return cand, len(cand), true
}

func isCJKCharOrPunct(r rune) bool {
	if r >= 0x3000 && r <= 0x303F { // CJK symbols and punctuation (。、「」 etc.)
		return true
	}
	if r >= 0xFF00 && r <= 0xFFEF { // Fullwidth punctuation (，！？（） etc.)
		return true
	}
	if unicode.Is(unicode.Han, r) {
		return true
	}
	return false
}

// StandaloneURL reports whether content consists exclusively of a single external URL
// (either a bare URL or a single Markdown [label](url)), suitable for rendering as a Bookmark Card.
func StandaloneURL(content string) (rawURL string, customLabel string, ok bool) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || strings.ContainsAny(trimmed, "\n\r") {
		return "", "", false
	}
	tokens := ParseInline(trimmed)
	if len(tokens) == 1 && tokens[0].Kind == TokenURL {
		return tokens[0].URL, tokens[0].Text, true
	}
	return "", "", false
}

// ExtractURLs returns the deduplicated list of external URLs referenced in s.
func ExtractURLs(s string) []string {
	tokens := ParseInline(s)
	seen := map[string]struct{}{}
	var out []string
	for _, tk := range tokens {
		if tk.Kind != TokenURL || tk.URL == "" {
			continue
		}
		if _, dup := seen[tk.URL]; dup {
			continue
		}
		seen[tk.URL] = struct{}{}
		out = append(out, tk.URL)
	}
	return out
}

// SmartURLLabel computes a clean offline display label, site kind ("x", "youtube", "github", "web"),
// and normalized host for rawURL.
func SmartURLLabel(rawURL string) (siteKind, shortLabel, domain string) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return "web", rawURL, ""
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	if host == "mobile.twitter.com" || host == "mobile.x.com" {
		host = "x.com"
	}
	domain = host

	pathSegs := splitNonEmpty(u.Path)

	switch host {
	case "x.com", "twitter.com":
		domain = "x.com"
		if len(pathSegs) >= 1 && pathSegs[0] != "i" && pathSegs[0] != "home" && pathSegs[0] != "search" {
			return "x", "@" + pathSegs[0], domain
		}
		return "x", "x.com", domain

	case "youtube.com", "m.youtube.com", "youtu.be":
		domain = "youtube.com"
		videoID := ""
		if host == "youtu.be" && len(pathSegs) >= 1 {
			videoID = pathSegs[0]
		} else if v := u.Query().Get("v"); v != "" {
			videoID = v
		} else if len(pathSegs) >= 2 && (pathSegs[0] == "shorts" || pathSegs[0] == "live" || pathSegs[0] == "embed") {
			videoID = pathSegs[1]
		}
		if videoID != "" {
			return "youtube", "YouTube · " + videoID, domain
		}
		return "youtube", "YouTube", domain

	case "github.com":
		if len(pathSegs) >= 2 {
			return "github", pathSegs[0] + "/" + pathSegs[1], domain
		}
		return "github", "github.com", domain

	case "bilibili.com", "m.bilibili.com", "b23.tv":
		if len(pathSegs) >= 2 && pathSegs[0] == "video" {
			return "bilibili", "Bilibili · " + pathSegs[1], "bilibili.com"
		}
		return "bilibili", "Bilibili", "bilibili.com"

	case "reddit.com", "old.reddit.com", "redd.it":
		if len(pathSegs) >= 2 && pathSegs[0] == "r" {
			return "reddit", "r/" + pathSegs[1], "reddit.com"
		}
		return "reddit", "Reddit", "reddit.com"

	case "notion.so", "notion.site":
		return "notion", "Notion", domain

	case "figma.com":
		return "figma", "Figma", domain
	}
	if strings.HasSuffix(host, ".notion.site") {
		return "notion", "Notion", domain
	}

	// Generic clean short URL: host + trimmed path without noisy query strings
	cleanPath := strings.TrimSuffix(u.Path, "/")
	combined := host + cleanPath
	runes := []rune(combined)
	if len(runes) > 36 {
		combined = string(runes[:35]) + "…"
	}
	return "web", combined, domain
}

func splitNonEmpty(p string) []string {
	raw := strings.Split(p, "/")
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func isTagBoundaryBefore(prefix string) bool {
	if prefix == "" {
		return true
	}
	r := []rune(prefix)
	last := r[len(r)-1]
	return unicode.IsSpace(last) || last == '（' || last == '(' || last == '、' || last == '，' || last == '。' || last == '；' || last == '：'
}

func isTagRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '/'
}

func decodeRuneAt(s string, i int) (rune, int) {
	for _, r := range s[i:] {
		return r, len(string(r))
	}
	return 0, 1
}

// ExtractPageLinks returns the deduplicated list of [[Page Title]] targets referenced in s.
func ExtractPageLinks(s string) []string {
	tokens := ParseInline(s)
	seen := map[string]struct{}{}
	var out []string
	for _, tk := range tokens {
		if tk.Kind != TokenPageLink {
			continue
		}
		title := strings.TrimSpace(tk.Text)
		if title == "" {
			continue
		}
		if _, dup := seen[title]; dup {
			continue
		}
		seen[title] = struct{}{}
		out = append(out, title)
	}
	return out
}

// ActiveWikiQuery inspects text at caretRune to check whether the user is currently
// typing inside an unclosed [[query. If so, it returns the query text, the rune offset
// of the opening "[[", and true.
func ActiveWikiQuery(text string, caretRune int) (query string, openRune int, ok bool) {
	runes := []rune(text)
	if caretRune < 2 || caretRune > len(runes) {
		return "", 0, false
	}
	for i := caretRune - 1; i >= 1; i-- {
		if runes[i] == '\n' || runes[i] == '\r' {
			return "", 0, false
		}
		if runes[i] == ']' && runes[i-1] == ']' {
			return "", 0, false
		}
		if runes[i] == '[' && runes[i-1] == '[' {
			return string(runes[i+1 : caretRune]), i - 1, true
		}
	}
	return "", 0, false
}
