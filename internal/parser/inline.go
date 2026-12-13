package parser

import (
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
)

// Token is one inline segment parsed from block source text.
type Token struct {
	Kind TokenKind
	Text string // display text (without [[ ]], `, ==; tag includes leading #)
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

		// #tag (only at start of string or preceded by whitespace)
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
	// Scan backward from caretRune for "[[" before hitting "]]" or newline.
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
