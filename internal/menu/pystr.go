package menu

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// The Python app trims, splits, lowercases and parses form text with
// Python's own string methods, whose idea of whitespace, case and digits
// differs from Go's in places. The helpers in this file reproduce Python's
// behaviour so that the till text is byte-for-byte the same. The tests check
// them against Python's tables for every code point.

// pyIsSpace reports whether Python's str.isspace is true for r. Python
// counts the information separators U+001C to U+001F as whitespace, which
// Go's unicode.IsSpace does not.
func pyIsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x1c, 0x1d, 0x1e, 0x1f, 0x85, 0xa0,
		0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000:
		return true
	}
	return 0x2000 <= r && r <= 0x200a
}

// pyStrip is Python's str.strip() with no arguments.
func pyStrip(s string) string {
	return strings.TrimFunc(s, pyIsSpace)
}

// pyJoinWords is Python's " ".join(s.split()): runs of whitespace become
// one space, and leading and trailing whitespace goes.
func pyJoinWords(s string) string {
	return strings.Join(strings.FieldsFunc(s, pyIsSpace), " ")
}

// pyPrefix is Python's s[:n], which counts code points rather than bytes.
func pyPrefix(s string, n int) string {
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

// pyLower is Python's str.lower(). Python uses the full lowercase mapping,
// so U+0130 (capital I with dot above) becomes "i" followed by a combining
// dot, and a capital sigma at the end of a word becomes the final form ς.
func pyLower(s string) string {
	var rs []rune
	for _, r := range s {
		rs = append(rs, r)
	}
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range rs {
		switch {
		case r == 0x130:
			b.WriteString("i̇")
		case r == 0x3a3:
			if finalSigma(rs, i) {
				b.WriteRune(0x3c2)
			} else {
				b.WriteRune(0x3c3)
			}
		default:
			b.WriteRune(pyLowerRune(r))
		}
	}
	return b.String()
}

// pyLowerRune is the simple lowercase mapping of one code point, as Python
// sees it.
func pyLowerRune(r rune) rune {
	if newerThanPython(r) {
		return r
	}
	return unicode.ToLower(r)
}

// finalSigma reports whether the capital sigma at rs[i] ends a word, by the
// rule Python follows: a cased letter comes before it and none after it,
// skipping case-ignorable characters on both sides.
func finalSigma(rs []rune, i int) bool {
	j := i - 1
	for j >= 0 && isCaseIgnorable(rs[j]) {
		j--
	}
	if j < 0 || !isCased(rs[j]) {
		return false
	}
	j = i + 1
	for j < len(rs) && isCaseIgnorable(rs[j]) {
		j++
	}
	return j == len(rs) || !isCased(rs[j])
}

// isCased is Unicode's Cased property: lowercase, uppercase or titlecase.
func isCased(r rune) bool {
	if r == casedInPython {
		return true
	}
	if newerThanPython(r) {
		return false
	}
	return unicode.In(r, unicode.Ll, unicode.Lu, unicode.Lt, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

// isCaseIgnorable is Unicode's Case_Ignorable property: marks, format
// characters, modifier letters and symbols, and the word-break classes
// MidLetter, MidNumLet and Single_Quote, which the unicode package does not
// carry and are listed here.
func isCaseIgnorable(r rune) bool {
	if r == caseIgnorableInPython {
		return true
	}
	if newerThanPython(r) {
		return false
	}
	switch r {
	case '\'', '.', ':', 0xb7, 0x387, 0x55f, 0x5f4, 0x2018, 0x2019, 0x2024, 0x2027,
		0xfe13, 0xfe52, 0xfe55, 0xff07, 0xff0e, 0xff1a:
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// pyDecimal returns the value of a decimal digit (general category Nd) in any
// script, as Python's int() reads it. Unicode keeps each script's digits
// together in order from zero, in blocks of ten, so the value is the
// distance from the start of the run of digits, modulo ten.
func pyDecimal(r rune) (int, bool) {
	if !unicode.Is(unicode.Nd, r) || newerThanPython(r) {
		return 0, false
	}
	start := r
	for start > 0 && unicode.Is(unicode.Nd, start-1) && !newerThanPython(start-1) {
		start--
	}
	return int(r-start) % 10, true
}

// maxIntDigits is Python's default limit on the digits int() reads from a
// string (sys.get_int_max_str_digits()).
const maxIntDigits = 4300

// pyInt reads s as Python's int(s) does, reporting false where Python
// raises ValueError. Python accepts surrounding whitespace, a sign, digits
// from any script and single underscores between digits. The value is only
// compared with small numbers, so a larger one is returned clamped.
func pyInt(s string) (int, bool) {
	// Python first turns non-ASCII whitespace into spaces and non-ASCII
	// digits into ASCII ones; any other non-ASCII character is refused.
	ascii := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r < utf8.RuneSelf:
			ascii = append(ascii, byte(r))
		case pyIsSpace(r):
			ascii = append(ascii, ' ')
		default:
			d, ok := pyDecimal(r)
			if !ok {
				return 0, false
			}
			ascii = append(ascii, byte('0'+d))
		}
	}
	// Then it reads the ASCII text, where only C's whitespace counts.
	t := strings.Trim(string(ascii), " \t\n\v\f\r")
	neg := false
	if t != "" && (t[0] == '+' || t[0] == '-') {
		neg = t[0] == '-'
		t = t[1:]
	}
	const clamp = 1 << 30
	value, digits := 0, 0
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case '0' <= c && c <= '9':
			digits++
			if value < clamp {
				value = value*10 + int(c-'0')
			}
		case c == '_' && i > 0 && i+1 < len(t) && t[i-1] != '_' && t[i+1] != '_':
		default:
			return 0, false
		}
	}
	if digits == 0 || digits > maxIntDigits {
		return 0, false
	}
	if value > clamp {
		value = clamp
	}
	if neg {
		value = -value
	}
	return value, true
}

// Go's unicode package follows a later Unicode edition (17.0) than the
// reference Python 3.13 (15.1). The code points below have case or digit
// properties in Go's edition that Python does not give them, almost all
// because they were added after Unicode 15.1, so Python treats them as
// unassigned. The test of every code point against Python's tables keeps
// this list exact.
var newerThanPythonRanges = [][2]rune{
	{0x897, 0x897}, {0x1ACF, 0x1ADD}, {0x1AE0, 0x1AEB}, {0x1C89, 0x1C8A}, {0xA7CB, 0xA7CF},
	{0xA7D2, 0xA7D2}, {0xA7D4, 0xA7D4}, {0xA7DA, 0xA7DC}, {0xA7F1, 0xA7F1}, {0x10D40, 0x10D49},
	{0x10D4E, 0x10D4E}, {0x10D50, 0x10D65}, {0x10D69, 0x10D6D}, {0x10D6F, 0x10D85},
	{0x10EC5, 0x10EC5}, {0x10EFA, 0x10EFC}, {0x113BB, 0x113C0}, {0x113CE, 0x113CE},
	{0x113D0, 0x113D0}, {0x113D2, 0x113D2}, {0x113E1, 0x113E2}, {0x116D0, 0x116E3},
	{0x11B60, 0x11B60}, {0x11B62, 0x11B64}, {0x11B66, 0x11B66}, {0x11BF0, 0x11BF9},
	{0x11DD9, 0x11DD9}, {0x11DE0, 0x11DE9}, {0x11F5A, 0x11F5A}, {0x1611E, 0x16129},
	{0x1612D, 0x16139}, {0x16D40, 0x16D42}, {0x16D6B, 0x16D6C}, {0x16D70, 0x16D79},
	{0x16EA0, 0x16EB8}, {0x16EBB, 0x16ED3}, {0x16FF2, 0x16FF3}, {0x1CCF0, 0x1CCF9},
	{0x1E5EE, 0x1E5EF}, {0x1E5F1, 0x1E5FA}, {0x1E6E3, 0x1E6E3}, {0x1E6E6, 0x1E6E6},
	{0x1E6EE, 0x1E6EF}, {0x1E6F5, 0x1E6F5}, {0x1E6FF, 0x1E6FF},
}

// Two code points changed their properties after Unicode 15.1: U+0295 (ʕ)
// was a lowercase letter, so cased, and U+1171E (an Ahom sign) was a
// nonspacing mark, so case-ignorable.
const (
	casedInPython         = 0x295
	caseIgnorableInPython = 0x1171E
)

// newerThanPython reports whether r has case or digit properties in Go's
// Unicode edition that the reference Python does not give it.
func newerThanPython(r rune) bool {
	if r < 0x897 {
		return false
	}
	for _, rg := range newerThanPythonRanges {
		if r < rg[0] {
			return false
		}
		if r <= rg[1] {
			return true
		}
	}
	return false
}
