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
	addFunc("with_data", func(v view, data any) view { v.Data = data; return v })
	// flag is the view with one of the order section's flags set, as a
	// Jinja {% with oob = true %} does.
	addFunc("flag", func(v view, name string) (view, error) {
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
	})
	// json is a value as JSON, for a data- attribute that a component reads.
	addFunc("json", func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	})
	addFunc("rules_json", menu.RulesJSON)
	addFunc("text_of", func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	})
	addFunc("number_word", sharing.NumberWord)
	// spaced is a code with a space between its letters, for screen readers.
	addFunc("spaced", func(s string) string { return strings.Join(strings.Split(s, ""), " ") })
	addFunc("plus", func(a, b int) int { return a + b })
	// percent is a share as a whole percentage, rounded as Jinja's round does
	// (half to even).
	addFunc("percent", func(share float64) int { return int(math.RoundToEven(share * 100)) })
	addFunc("times100", func(f float64) float64 { return f * 100 })
	addFunc("join", strings.Join)
}
