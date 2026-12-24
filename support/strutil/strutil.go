// Package strutil holds small string helpers shared across capability, tools,
// surface, and platform, which must not import one another. It is the
// canonical home for the string/hash primitives that were previously
// duplicated between tools/core and capability/memory/core.
package strutil

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FirstNonEmpty returns the first value whose trimmed form is non-empty,
// returned verbatim, or "" if none qualify.
func FirstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func FirstNonEmptyTrimmed(values ...string) string {
	return strings.TrimSpace(FirstNonEmpty(values...))
}

// TruncateUTF8 truncates s to at most max bytes, backing off so the result
// stays valid UTF-8.
func TruncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := s[:max]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

func HashHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// HashHexTrimmed returns the hex-encoded SHA-256 digest of the trimmed s. It is
// used where cache keys, dedup hashes, and audit hashes must be insensitive to
// surrounding whitespace.
func HashHexTrimmed(s string) string { return HashHex(strings.TrimSpace(s)) }

// ExtractJSONObject extracts the first JSON object after optional prose/fences.
// Invalid or incomplete input remains unchanged so callers reject it on decode.
func ExtractJSONObject(raw string) string {
	start := strings.IndexByte(raw, '{')
	if start < 0 {
		return raw
	}
	var object json.RawMessage
	if err := json.NewDecoder(strings.NewReader(raw[start:])).Decode(&object); err != nil {
		return raw
	}
	return string(object)
}

// VisibleControls makes text safe to draw on a terminal: characters that would
// move the cursor, restyle or reorder the line, or that take no space on it,
// become marks that are read, not obeyed. Newlines and tabs are layout and stay;
// a CRLF ending is a newline.
func VisibleControls(s string) string {
	if !strings.ContainsFunc(s, unseen) {
		return s
	}
	var b strings.Builder
	runes := []rune(strings.ReplaceAll(s, "\r\n", "\n"))
	for i, r := range runes {
		switch {
		case !unseen(r) || r == utf8.RuneError || joinsEmoji(runes, i): // a raw invalid byte is written as U+FFFD
			b.WriteRune(r)
		case r < 0x20:
			b.WriteRune('␀' + r)
		case r == 0x7f:
			b.WriteRune('␡')
		default:
			fmt.Fprintf(&b, "<U+%04X>", r)
		}
	}
	return b.String()
}

// OneLine is VisibleControls for a value that is drawn on one line.
func OneLine(s string) string { return strings.ReplaceAll(VisibleControls(s), "\n", " ␊ ") }

func unseen(r rune) bool {
	switch {
	case r == '\n' || r == '\t' || unicode.Is(unicode.Prepended_Concatenation_Mark, r): // the latter are drawn, in Arabic
		return false
	case r == utf8.RuneError || r >= 0xE0000 && r < 0xE1000: // tags and variation selectors that no font draws
		return true
	}
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Other_Default_Ignorable_Code_Point)
}

// joinsEmoji reports a zero-width joiner between two emoji, which draws them as one.
func joinsEmoji(runes []rune, i int) bool {
	emoji := func(r rune) bool { return r > unicode.MaxLatin1 && unicode.IsSymbol(r) }
	return runes[i] == '\u200d' && i > 0 && i+1 < len(runes) && (emoji(runes[i-1]) || runes[i-1] == '\ufe0f') && emoji(runes[i+1])
}
