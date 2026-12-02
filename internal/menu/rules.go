package menu

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Rules are one drink's flags as the drink form reads them, so that the
// form can show and hide options as the person changes the drink. The JSON
// names are the ones the form's script uses.
type Rules struct {
	Sized           bool    `json:"sized"`
	MilkPolicy      string  `json:"milkPolicy"`
	HasLength       bool    `json:"hasLength"`
	AllowsStrength  bool    `json:"allowsStrength"`
	AllowsIced      bool    `json:"allowsIced"`
	AllowsExtraHot  bool    `json:"allowsExtraHot"`
	ShotChoices     []int   `json:"shotChoices"`
	DefaultSize     *string `json:"defaultSize"`
	ServedNote      *string `json:"servedNote"`
	Named           bool    `json:"named"`
	AllowsSweetener bool    `json:"allowsSweetener"`
}

// Rules returns the drink's flags for the drink form.
func (d Drink) Rules() Rules {
	r := Rules{
		Sized:           d.Sized,
		MilkPolicy:      string(d.MilkPolicy),
		HasLength:       d.HasLength,
		AllowsStrength:  d.AllowsStrength,
		AllowsIced:      d.AllowsIced,
		AllowsExtraHot:  d.AllowsExtraHot(),
		ShotChoices:     append([]int{}, d.ShotChoices...),
		Named:           d.Named,
		AllowsSweetener: d.AllowsSweetener,
	}
	if d.DefaultSize != "" {
		size := d.DefaultSize
		r.DefaultSize = &size
	}
	if d.ServedNote != "" {
		note := d.ServedNote
		r.ServedNote = &note
	}
	return r
}

// DrinkRules pairs a drink's id with its rules.
type DrinkRules struct {
	ID    string
	Rules Rules
}

// RulesForTemplate returns every drink's rules in menu order, as the Python
// app's rules_for_template does.
func RulesForTemplate() []DrinkRules {
	out := make([]DrinkRules, len(drinks))
	for i, d := range drinks {
		out[i] = DrinkRules{ID: d.ID, Rules: d.Rules()}
	}
	return out
}

var rulesJSON = sync.OnceValue(func() string { return encodeRules(true, true) })

// RulesJSON returns the rules of every drink as one JSON object keyed by
// drink id, byte for byte as the Python templates write it with Jinja's
// tojson filter: keys sorted, Python's separators, non-ASCII escaped, and
// the characters < > & ' escaped so that the text is safe inside HTML.
func RulesJSON() string {
	return rulesJSON()
}

// encodeRules writes the rules as Python's json.dumps does, with the keys
// sorted or in insertion order, and optionally with Jinja's HTML escaping.
func encodeRules(sortKeys, htmlSafe bool) string {
	type field struct {
		key   string
		value string
	}
	all := RulesForTemplate()
	outer := make([]field, len(all))
	for i, dr := range all {
		r := dr.Rules
		shots := make([]string, len(r.ShotChoices))
		for j, n := range r.ShotChoices {
			shots[j] = strconv.Itoa(n)
		}
		inner := []field{
			{"sized", pyBool(r.Sized)},
			{"milkPolicy", pyJSONString(r.MilkPolicy)},
			{"hasLength", pyBool(r.HasLength)},
			{"allowsStrength", pyBool(r.AllowsStrength)},
			{"allowsIced", pyBool(r.AllowsIced)},
			{"allowsExtraHot", pyBool(r.AllowsExtraHot)},
			{"shotChoices", "[" + strings.Join(shots, ", ") + "]"},
			{"defaultSize", pyNullableString(r.DefaultSize)},
			{"servedNote", pyNullableString(r.ServedNote)},
			{"named", pyBool(r.Named)},
			{"allowsSweetener", pyBool(r.AllowsSweetener)},
		}
		outer[i] = field{dr.ID, ""}
		if sortKeys {
			sort.SliceStable(inner, func(a, b int) bool { return inner[a].key < inner[b].key })
		}
		parts := make([]string, len(inner))
		for j, f := range inner {
			parts[j] = pyJSONString(f.key) + ": " + f.value
		}
		outer[i].value = "{" + strings.Join(parts, ", ") + "}"
	}
	if sortKeys {
		sort.SliceStable(outer, func(a, b int) bool { return outer[a].key < outer[b].key })
	}
	parts := make([]string, len(outer))
	for i, f := range outer {
		parts[i] = pyJSONString(f.key) + ": " + f.value
	}
	out := "{" + strings.Join(parts, ", ") + "}"
	if htmlSafe {
		out = strings.NewReplacer("<", `<`, ">", `>`, "&", `&`, "'", `'`).Replace(out)
	}
	return out
}

func pyBool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func pyNullableString(s *string) string {
	if s == nil {
		return "null"
	}
	return pyJSONString(*s)
}

// pyJSONString writes s as a JSON string the way Python's json.dumps does
// by default, escaping every character outside printable ASCII. Python
// compares keys by code point when it sorts them, which for these ASCII
// keys is the same as Go's byte order.
func pyJSONString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r < 0x20 || (r > 0x7e && r < 0x10000):
				fmt.Fprintf(&b, `\u%04x`, r)
			case r >= 0x10000:
				r -= 0x10000
				fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
