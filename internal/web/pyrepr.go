package web

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// The buyer's poll sends back a fingerprint of what the order section shows
// (order_routes.py _live_version): the first 12 hex digits of the SHA-1 of
// the Python repr() of a tuple of facts. The fingerprint is part of the
// poll's URL, so it is reproduced exactly; pyRepr writes the values it needs
// as Python's repr() does.

// pyNone is Python's None in a repr.
type pyNone struct{}

// pyTuple is a Python tuple, as opposed to a list.
type pyTuple []any

// pyDict is a Python dict, its keys in insertion order.
type pyDict []pyItem

// pyItem is one key and value of a pyDict.
type pyItem struct {
	Key   string
	Value any
}

func pyRepr(v any) string {
	var b strings.Builder
	writeRepr(&b, v)
	return b.String()
}

func writeRepr(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil, pyNone:
		b.WriteString("None")
	case bool:
		if x {
			b.WriteString("True")
		} else {
			b.WriteString("False")
		}
	case int:
		b.WriteString(strconv.Itoa(x))
	case string:
		b.WriteString(pyStrRepr(x))
	case *string:
		if x == nil {
			b.WriteString("None")
		} else {
			b.WriteString(pyStrRepr(*x))
		}
	case []string:
		items := make([]any, len(x))
		for i, s := range x {
			items[i] = s
		}
		writeSeq(b, items, "[", "]", false)
	case []any:
		writeSeq(b, x, "[", "]", false)
	case pyTuple:
		writeSeq(b, x, "(", ")", true)
	case pyDict:
		b.WriteString("{")
		for i, it := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(pyStrRepr(it.Key))
			b.WriteString(": ")
			writeRepr(b, it.Value)
		}
		b.WriteString("}")
	default:
		panic(fmt.Sprintf("pyRepr: %T", v))
	}
}

func writeSeq(b *strings.Builder, items []any, open, close string, tuple bool) {
	b.WriteString(open)
	for i, it := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		writeRepr(b, it)
	}
	if tuple && len(items) == 1 {
		b.WriteString(",")
	}
	b.WriteString(close)
}

// pyStrRepr is Python's repr() of a str: single quotes unless the text has
// a single quote and no double one, with backslash escapes for the quote,
// backslashes, the usual control characters and anything not printable.
func pyStrRepr(s string) string {
	quote := byte('\'')
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x7f || unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}
