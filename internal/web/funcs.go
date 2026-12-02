package web

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/uppertoe/caffeination-go/internal/menu"
	"github.com/uppertoe/caffeination-go/internal/sharing"
)

// The template functions of the home page and the order section.
func init() {
	// with_data is the view with other data, for including a partial whose data
	// is part of this page's: {{template "_x.html" (with_data . .Data.Part)}}.
	templateFuncs["with_data"] = func(v view, data any) view { v.Data = data; return v }
	// flag is the view with one of the order section's flags set, as a
	// Jinja {% with oob = true %} does.
	templateFuncs["flag"] = func(v view, name string) (view, error) {
		d, ok := v.Data.(*orderPage)
		if !ok {
			return v, fmt.Errorf("flag %s: the data is %T, not the order section", name, v.Data)
		}
		c := *d
		switch name {
		case "OOB":
			c.OOB = true
		case "SideOOB":
			c.SideOOB = true
		case "Frozen":
			c.Frozen = true
		default:
			return v, fmt.Errorf("flag %s: no such flag", name)
		}
		v.Data = &c
		return v, nil
	}
	// json is a value as JSON, for a data- attribute that a component reads.
	templateFuncs["json"] = func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	}
	templateFuncs["rules_json"] = menu.RulesJSON
	templateFuncs["text_of"] = func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	templateFuncs["number_word"] = sharing.NumberWord
	// spaced is a code with a space between its letters, for screen readers.
	templateFuncs["spaced"] = func(s string) string { return strings.Join(strings.Split(s, ""), " ") }
	templateFuncs["plus"] = func(a, b int) int { return a + b }
	// percent is a share as a whole percentage, rounded as Jinja's round does
	// (half to even).
	templateFuncs["percent"] = func(share float64) int { return int(math.RoundToEven(share * 100)) }
	templateFuncs["times100"] = func(f float64) float64 { return f * 100 }
	templateFuncs["join"] = strings.Join
}
