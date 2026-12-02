package menu

import (
	"strings"
	"unicode/utf8"
)

// The Python app handles names, places and messages with Python's own string
// methods. These exported forms of the helpers in pystr.go let the other
// packages treat text exactly as the Python app does.

// Strip is Python's str.strip() with no arguments.
func Strip(s string) string { return pyStrip(s) }

// JoinWords is Python's " ".join(s.split()).
func JoinWords(s string) string { return pyJoinWords(s) }

// Prefix is Python's s[:n], counting code points.
func Prefix(s string, n int) string { return pyPrefix(s, n) }

// Len is Python's len(s): the number of code points.
func Len(s string) int { return utf8.RuneCountInString(s) }

// Lower is Python's str.lower().
func Lower(s string) string { return pyLower(s) }

// Int is Python's int(s), false where Python raises ValueError.
func Int(s string) (int, bool) { return pyInt(s) }

// Casefold is Python's str.casefold() for the text people type: the full
// lowercase mapping, with the common characters whose case folding differs
// from their lowercase form (such as ß, which folds to "ss") folded as
// Python folds them.
func Casefold(s string) string {
	return casefoldExtra.Replace(pyLower(s))
}

var casefoldExtra = strings.NewReplacer(
	"ß", "ss", "ẞ", "ss", "ς", "σ", "ſ", "s", "ﬀ", "ff", "ﬁ", "fi", "ﬂ", "fl", "ﬃ", "ffi", "ﬄ", "ffl",
	"ﬅ", "st", "ﬆ", "st", "ϐ", "β", "ϑ", "θ", "ϕ", "φ", "ϖ", "π", "ϰ", "κ", "ϱ", "ρ", "ϵ", "ε",
	"µ", "μ", "ŉ", "ʼn", "ǰ", "ǰ", "ΐ", "ΐ", "ΰ", "ΰ", "և", "եւ", "ẖ", "ẖ", "ẗ", "ẗ",
	"ẘ", "ẘ", "ẙ", "ẙ", "ẚ", "aʾ", "ẛ", "ṡ",
)
