package menu

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sync"
	"testing"
	"unicode/utf8"
)

// The cases come from the Python app through tools/parity/gen_menu_cases.py.

type pyChoice struct {
	BaseID    string  `json:"base_id"`
	Temp      string  `json:"temp"`
	Size      *string `json:"size"`
	Milk      *string `json:"milk"`
	Strength  string  `json:"strength"`
	Sweetener string  `json:"sweetener"`
	Length    *string `json:"length"`
	Shots     *int    `json:"shots"`
	OwnCup    bool    `json:"own_cup"`
	Notes     *string `json:"notes"`
	DrinkName *string `json:"drink_name"`
}

func (p pyChoice) choice() Choice {
	return Choice(p)
}

type pyDrink struct {
	ID              string  `json:"id"`
	Display         string  `json:"display"`
	Family          string  `json:"family"`
	MilkPolicy      string  `json:"milk_policy"`
	Sized           bool    `json:"sized"`
	HasLength       bool    `json:"has_length"`
	AllowsStrength  bool    `json:"allows_strength"`
	AllowsIced      bool    `json:"allows_iced"`
	AllowsExtraHot  bool    `json:"allows_extra_hot"`
	DefaultSize     *string `json:"default_size"`
	ShotChoices     []int   `json:"shot_choices"`
	ServedNote      *string `json:"served_note"`
	Named           bool    `json:"named"`
	AllowsSweetener bool    `json:"allows_sweetener"`
}

type cases struct {
	Python string                `json:"python"`
	Drinks []pyDrink             `json:"drinks"`
	Labels map[string][][]string `json:"labels"`
	Enums  map[string][]string   `json:"enums"`
	Fields map[string][]string   `json:"fields"`
	Consts struct {
		OtherID          string `json:"other_id"`
		DrinkNameMax     int    `json:"drink_name_max"`
		DrinkNameMissing string `json:"drink_name_missing"`
		MgPerShot        int    `json:"mg_per_shot"`
		MgPerShotSD      int    `json:"mg_per_shot_sd"`
		MgPerShotRange   []int  `json:"mg_per_shot_range"`
	} `json:"constants"`
	Rules struct {
		Ordered [][2]json.RawMessage `json:"ordered"`
		JSON    string               `json:"json"`
		ToJSON  string               `json:"tojson"`
	} `json:"rules"`
	Fallback  string `json:"fallback"`
	Normalize []struct {
		Form   Form      `json:"form"`
		Result *pyChoice `json:"result"`
		Error  string    `json:"error"`
		Line   *string   `json:"line"`
	} `json:"normalize"`
	Format []struct {
		Fields   pyChoice `json:"fields"`
		Line     *string  `json:"line"`
		KeyError *string  `json:"key_error"`
	} `json:"format"`
	Caffeine []struct {
		BaseID   string  `json:"base_id"`
		Size     *string `json:"size"`
		Strength string  `json:"strength"`
		Shots    *int    `json:"shots"`
		ShotsOut float64 `json:"shots_out"`
		Other    float64 `json:"other"`
		Mg       float64 `json:"mg"`
	} `json:"caffeine"`
	Unicode struct {
		Version       string    `json:"unidata_version"`
		Space         [][2]rune `json:"space"`
		Lower         [][2]any  `json:"lower"`
		Decimal       [][2]int  `json:"decimal"`
		CaseIgnorable [][2]rune `json:"case_ignorable"`
		CasedOnly     [][2]rune `json:"cased_not_ignorable"`
	} `json:"unicode"`
}

var loadCases = sync.OnceValues(func() (*cases, error) {
	b, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		return nil, err
	}
	var c cases
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
})

func mustCases(t *testing.T) *cases {
	t.Helper()
	c, err := loadCases()
	if err != nil {
		t.Fatalf("loading the parity cases: %v", err)
	}
	return c
}

func show(c Choice) string {
	b, _ := json.Marshal(pyChoice(c))
	return string(b)
}

func TestNormalizeMatchesPython(t *testing.T) {
	c := mustCases(t)
	if len(c.Normalize) < 1000 {
		t.Fatalf("only %d normalize cases", len(c.Normalize))
	}
	failures := 0
	for i, tc := range c.Normalize {
		got, ok := Normalize(tc.Form["base_id"], tc.Form)
		var problem string
		switch {
		case tc.Result == nil && ok:
			problem = fmt.Sprintf("got %s, want nothing", show(got))
		case tc.Result != nil && !ok:
			problem = fmt.Sprintf("got nothing, want %s", show(tc.Result.choice()))
		case tc.Result != nil && !reflect.DeepEqual(got, tc.Result.choice()):
			problem = fmt.Sprintf("got %s, want %s", show(got), show(tc.Result.choice()))
		case tc.Line != nil && FormatLine(got) != *tc.Line:
			problem = fmt.Sprintf("line %q, want %q", FormatLine(got), *tc.Line)
		}
		if msg := DrinkError(tc.Form, c.Fallback); msg != tc.Error {
			problem += fmt.Sprintf(" error %q, want %q", msg, tc.Error)
		}
		if problem != "" {
			failures++
			if failures <= 20 {
				form, _ := json.Marshal(tc.Form)
				t.Errorf("case %d, form %.300s: %s", i, form, problem)
			}
		}
	}
	if failures > 0 {
		t.Errorf("%d of %d normalize cases differ from Python", failures, len(c.Normalize))
	}
}

func TestFormatLineMatchesPython(t *testing.T) {
	c := mustCases(t)
	for i, tc := range c.Format {
		choice := tc.Fields.choice()
		if tc.KeyError != nil {
			func() {
				defer func() {
					if recover() == nil {
						t.Errorf("case %d %s: no panic, want Python's KeyError on %q", i, show(choice), *tc.KeyError)
					}
				}()
				FormatLine(choice)
			}()
			continue
		}
		if got := FormatLine(choice); got != *tc.Line {
			t.Errorf("case %d %s: got %q, want %q", i, show(choice), got, *tc.Line)
		}
	}
}

func TestCaffeineMatchesPython(t *testing.T) {
	c := mustCases(t)
	for _, tc := range c.Caffeine {
		n, other := CaffeineParts(tc.BaseID, tc.Size, tc.Strength, tc.Shots)
		mg := EstimatedCaffeineMg(tc.BaseID, tc.Size, tc.Strength, tc.Shots)
		if n != tc.ShotsOut || other != tc.Other || mg != tc.Mg {
			t.Errorf("%+v: got (%v, %v) %v mg", tc, n, other, mg)
		}
	}
}

func TestDrinksMatchPython(t *testing.T) {
	c := mustCases(t)
	ds := Drinks()
	if len(ds) != len(c.Drinks) {
		t.Fatalf("%d drinks, want %d", len(ds), len(c.Drinks))
	}
	for i, d := range ds {
		r := d.Rules()
		got := pyDrink{
			ID: d.ID, Display: d.Display, Family: string(d.Family), MilkPolicy: string(d.MilkPolicy),
			Sized: d.Sized, HasLength: d.HasLength, AllowsStrength: d.AllowsStrength,
			AllowsIced: d.AllowsIced, AllowsExtraHot: d.AllowsExtraHot(), DefaultSize: r.DefaultSize,
			ShotChoices: d.ShotChoices, ServedNote: r.ServedNote, Named: d.Named,
			AllowsSweetener: d.AllowsSweetener,
		}
		if got.ShotChoices == nil {
			got.ShotChoices = []int{}
		}
		if !reflect.DeepEqual(got, c.Drinks[i]) {
			t.Errorf("drink %d:\n got %+v\nwant %+v", i, got, c.Drinks[i])
		}
		if g, ok := Get(d.ID); !ok || g.ID != d.ID {
			t.Errorf("Get(%q) did not find the drink", d.ID)
		}
	}
	if _, ok := Get("frappe"); ok {
		t.Error("Get found a drink that is not on the menu")
	}
	if c.Consts.OtherID != OtherID || c.Consts.DrinkNameMax != DrinkNameMax ||
		c.Consts.DrinkNameMissing != DrinkNameMissing || c.Consts.MgPerShot != MgPerShot ||
		c.Consts.MgPerShotSD != MgPerShotSD ||
		!slices.Equal(c.Consts.MgPerShotRange, []int{MgPerShotMin, MgPerShotMax}) {
		t.Errorf("constants differ from Python: %+v", c.Consts)
	}
}

func TestLabelsEnumsAndFieldsMatchPython(t *testing.T) {
	c := mustCases(t)
	labels := map[string]Labels{
		"milk": MilkLabels, "strength": StrengthLabels, "sweetener": SweetenerLabels,
		"temp": TempLabels, "size": SizeLabels,
	}
	if len(labels) != len(c.Labels) {
		t.Errorf("%d label maps, Python has %d", len(labels), len(c.Labels))
	}
	for name, want := range c.Labels {
		var got [][]string
		for _, o := range labels[name] {
			got = append(got, []string{o.Value, o.Label})
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s labels: got %q, want %q", name, got, want)
		}
	}
	strs := func(xs any) []string {
		var out []string
		v := reflect.ValueOf(xs)
		for i := range v.Len() {
			out = append(out, v.Index(i).String())
		}
		return out
	}
	enums := map[string][]string{
		"family": strs(Families), "milk_policy": strs(MilkPolicies), "size": Sizes, "milk": Milks,
		"strength": Strengths, "sweetener": Sweeteners, "temp": Temps, "length": Lengths,
	}
	if len(enums) != len(c.Enums) {
		t.Errorf("%d enums, Python has %d", len(enums), len(c.Enums))
	}
	for name, want := range c.Enums {
		if !slices.Equal(enums[name], want) {
			t.Errorf("%s values: got %q, want %q", name, enums[name], want)
		}
	}
	fields := map[string][]string{"line": LineFields, "history": HistoryFields, "drink_option": DrinkOptionFields}
	for name, want := range c.Fields {
		if !slices.Equal(fields[name], want) {
			t.Errorf("%s fields: got %q, want %q", name, fields[name], want)
		}
	}
}

func TestRulesMatchPython(t *testing.T) {
	c := mustCases(t)
	if got := RulesJSON(); got != c.Rules.ToJSON {
		t.Errorf("RulesJSON:\n got %s\nwant %s", got, c.Rules.ToJSON)
	}
	if got := encodeRules(false, false); got != c.Rules.JSON {
		t.Errorf("json.dumps order:\n got %s\nwant %s", got, c.Rules.JSON)
	}
	all := RulesForTemplate()
	if len(all) != len(c.Rules.Ordered) {
		t.Fatalf("%d rules, want %d", len(all), len(c.Rules.Ordered))
	}
	for i, pair := range c.Rules.Ordered {
		var id string
		var want Rules
		if err := json.Unmarshal(pair[0], &id); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(pair[1], &want); err != nil {
			t.Fatal(err)
		}
		if all[i].ID != id || !reflect.DeepEqual(all[i].Rules, want) {
			t.Errorf("rules %d: got %s %+v, want %s %+v", i, all[i].ID, all[i].Rules, id, want)
		}
	}
}

// inRanges reports whether r falls in one of the [first, last] ranges.
func inRanges(ranges [][2]rune, r rune) bool {
	i, found := slices.BinarySearchFunc(ranges, r, func(rg [2]rune, r rune) int {
		switch {
		case rg[1] < r:
			return -1
		case rg[0] > r:
			return 1
		}
		return 0
	})
	return found && i >= 0
}

// TestUnicodeMatchesPython checks the Python string helpers against
// Python's own answers for every code point.
func TestUnicodeMatchesPython(t *testing.T) {
	c := mustCases(t)
	u := c.Unicode
	lower := map[rune]string{}
	for _, pair := range u.Lower {
		lower[rune(pair[0].(float64))] = pair[1].(string)
	}
	decimal := map[rune]int{}
	for _, pair := range u.Decimal {
		decimal[rune(pair[0])] = pair[1]
	}
	var bad []string
	report := func(format string, args ...any) {
		if len(bad) < 40 {
			bad = append(bad, fmt.Sprintf(format, args...))
		}
	}
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if 0xd800 <= r && r <= 0xdfff {
			continue
		}
		if got, want := pyIsSpace(r), inRanges(u.Space, r); got != want {
			report("isspace(%U) = %v, Python %v", r, got, want)
		}
		want, ok := lower[r]
		if !ok {
			want = string(r)
		}
		if got := pyLower(string(r)); got != want {
			report("lower(%U) = %q, Python %q", r, got, want)
		}
		wantIgn := inRanges(u.CaseIgnorable, r)
		if got := isCaseIgnorable(r); got != wantIgn {
			report("case-ignorable(%U) = %v, Python %v", r, got, wantIgn)
		}
		if !wantIgn {
			if got, want := isCased(r), inRanges(u.CasedOnly, r); got != want {
				report("cased(%U) = %v, Python %v", r, got, want)
			}
		}
		wantD, isD := decimal[r]
		if gotD, ok := pyDecimal(r); ok != isD || gotD != wantD {
			report("decimal(%U) = %d %v, Python %d %v", r, gotD, ok, wantD, isD)
		}
	}
	for _, line := range bad {
		t.Error(line)
	}
	if len(bad) > 0 {
		t.Logf("Python %s uses Unicode %s", c.Python, u.Version)
	}
}
