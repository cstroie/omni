// Package msg implements APRS message reliability: segmentation,
// duplicate suppression, message ids, acks and retries.
package msg

import (
	"strings"
	"unicode/utf8"
)

// MaxText is the APRS message text limit.
const MaxText = 67

// Split breaks text into parts of at most width runes, on word
// boundaries where possible. At most max parts are returned; if text
// is truncated, the last part ends with "..". max <= 0 means no limit.
func Split(text string, width, max int) []string {
	words := strings.Fields(text)
	var parts []string
	cur := ""
	flush := func() {
		if cur != "" {
			parts = append(parts, cur)
			cur = ""
		}
	}
	for _, w := range words {
		for utf8.RuneCountInString(w) > width {
			// Hard-split overlong word.
			flush()
			r := []rune(w)
			parts = append(parts, string(r[:width]))
			w = string(r[width:])
		}
		switch {
		case cur == "":
			cur = w
		case utf8.RuneCountInString(cur)+1+utf8.RuneCountInString(w) <= width:
			cur += " " + w
		default:
			flush()
			cur = w
		}
	}
	flush()
	if max > 0 && len(parts) > max {
		parts = parts[:max]
		last := []rune(parts[max-1])
		if len(last) > width-2 {
			last = last[:width-2]
		}
		parts[max-1] = strings.TrimRight(string(last), " ") + ".."
	}
	return parts
}
