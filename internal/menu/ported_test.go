package menu

import "testing"

// These tests are ported from the Python app's tests/test_drinks.py and
// tests/test_till_summary.py, keeping the ones about the menu and the till
// line. The tests of the pages, the database and the till summary itself
// belong with the code that ports them.

func str(s string) *string { return &s }

func num(n int) *int { return &n }

// saved returns a saved drink with the defaults the Python tests use.
func saved(edit func(*Choice)) Choice {
	c := Choice{
		BaseID: "latte", Temp: TempHot, Size: str(SizeSmall), Milk: str(MilkFullCream),
		Strength: StrengthRegular, Sweetener: SweetenerNone,
	}
	if edit != nil {
		edit(&c)
	}
	return c
}

func formatSaved(t *testing.T, c Choice) string {
	t.Helper()
	d, ok := Get(c.BaseID)
	if !ok {
		t.Fatalf("no drink %q", c.BaseID)
	}
	return FormatDrink(d, c)
}

func mustNormalize(t *testing.T, base string, form Form) Choice {
	t.Helper()
	c, ok := Normalize(base, form)
	if !ok {
		t.Fatalf("Normalize(%q, %v) refused the drink", base, form)
	}
	return c
}

func TestFormatDefaultLatteOmitsDefaults(t *testing.T) {
	// Small is the default size, so it is not spelled out.
	if got := formatSaved(t, saved(nil)); got != "latte" {
		t.Errorf("got %q", got)
	}
}

func TestFormatRegularSizeIsSpelledOut(t *testing.T) {
	got := formatSaved(t, saved(func(c *Choice) { c.Size = str(SizeRegular) }))
	if got != "regular latte" {
		t.Errorf("got %q", got)
	}
}

func TestFormatLargeOatFlatWhite(t *testing.T) {
	got := formatSaved(t, saved(func(c *Choice) {
		c.BaseID, c.Size, c.Milk = "flat_white", str(SizeLarge), str(MilkOat)
	}))
	if got != "large oat flat white" {
		t.Errorf("got %q", got)
	}
}

func TestFormatEspresso(t *testing.T) {
	got := formatSaved(t, saved(func(c *Choice) { c.BaseID, c.Size, c.Milk = "espresso", nil, nil }))
	if got != "espresso" {
		t.Errorf("got %q", got)
	}
}

func TestFormatMacchiatoLongShort(t *testing.T) {
	for _, length := range []string{LengthShort, LengthLong} {
		got := formatSaved(t, saved(func(c *Choice) {
			c.BaseID, c.Size, c.Milk, c.Length = "macchiato", nil, nil, str(length)
		}))
		if want := length + " macchiato"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestFormatIcedSoyMochaWithExtras(t *testing.T) {
	got := formatSaved(t, saved(func(c *Choice) {
		c.BaseID, c.Temp, c.Milk, c.Sweetener, c.Notes = "mocha", TempIced, str(MilkSoy), SweetenerOneSugar, str("light ice")
	}))
	if got != "iced soy mocha (1 sugar, light ice)" {
		t.Errorf("got %q", got)
	}
}

func TestFormatLowercasesNotes(t *testing.T) {
	// Free-text notes join the line lowercased, so that the till summary
	// stays lowercase whatever the person typed.
	got := formatSaved(t, saved(func(c *Choice) { c.Notes = str("EXTRA Hot Please") }))
	if got != "latte (extra hot please)" {
		t.Errorf("got %q", got)
	}
}

func TestFormatMagicIsJustMagic(t *testing.T) {
	// Magic has a fixed size and fixed shots, so the line drops every option.
	got := formatSaved(t, saved(func(c *Choice) { c.BaseID, c.Size = "magic", nil }))
	if got != "magic" {
		t.Errorf("got %q", got)
	}
}

func TestNormalizeStripsSizeForEspresso(t *testing.T) {
	c := mustNormalize(t, "espresso", Form{"size": "large", "milk": "oat"})
	if c.Size != nil || c.Milk != nil {
		t.Errorf("size %v and milk %v kept on an espresso", c.Size, c.Milk)
	}
	// An espresso is a single unless the person asks for a double.
	if c.Shots == nil || *c.Shots != 1 {
		t.Errorf("shots %v, want 1", c.Shots)
	}
}

func TestEspressoTakesASingleOrDoubleAndNothingElseDoes(t *testing.T) {
	if c := mustNormalize(t, "espresso", Form{"shots": "2"}); *c.Shots != 2 {
		t.Errorf("shots %d, want 2", *c.Shots)
	}
	if c := mustNormalize(t, "espresso", Form{"shots": "3"}); *c.Shots != 1 {
		t.Errorf("shots %d, want 1", *c.Shots)
	}
	if c := mustNormalize(t, "latte", Form{"shots": "2"}); c.Shots != nil {
		t.Errorf("a latte kept shots %d", *c.Shots)
	}
	espresso := Choice{BaseID: "espresso", Temp: TempHot, Strength: StrengthRegular, Sweetener: SweetenerNone}
	espresso.Shots = num(2)
	if got := FormatLine(espresso); got != "double espresso" {
		t.Errorf("got %q", got)
	}
	espresso.Shots = num(1)
	if got := FormatLine(espresso); got != "espresso" {
		t.Errorf("got %q", got)
	}
}

func TestExtraHotAppliesOnlyToDrinksMadeWithMilk(t *testing.T) {
	if c := mustNormalize(t, "latte", Form{"temp": "extra_hot", "size": "small"}); c.Temp != TempExtraHot {
		t.Errorf("latte temp %q", c.Temp)
	}
	line := FormatLine(Choice{BaseID: "latte", Size: str(SizeSmall), Temp: TempExtraHot, Strength: StrengthRegular, Milk: str(MilkOat), Sweetener: SweetenerNone})
	if line != "extra hot oat latte" {
		t.Errorf("got %q", line)
	}
	if c := mustNormalize(t, "long_black", Form{"temp": "extra_hot"}); c.Temp != TempHot {
		t.Errorf("long black temp %q", c.Temp)
	}
	if c := mustNormalize(t, "hot_chocolate", Form{"temp": "extra_hot"}); c.Temp != TempExtraHot {
		t.Errorf("hot chocolate temp %q", c.Temp)
	}
}

func TestOwnCupIsNotedOnTheLine(t *testing.T) {
	if c := mustNormalize(t, "latte", Form{"own_cup": "1"}); !c.OwnCup {
		t.Error("own cup not kept")
	}
	if c := mustNormalize(t, "latte", Form{}); c.OwnCup {
		t.Error("own cup set without being asked for")
	}
	line := FormatLine(Choice{BaseID: "latte", Size: str(SizeSmall), Temp: TempHot, Strength: StrengthRegular, Milk: str(MilkFullCream), Sweetener: SweetenerOneSugar, OwnCup: true})
	if line != "latte (1 sugar, own cup)" {
		t.Errorf("got %q", line)
	}
}

func TestFilterAndColdBrewAreServedBlack(t *testing.T) {
	filter := mustNormalize(t, "filter", Form{"size": "large", "milk": "oat", "temp": "iced"})
	if filter.Size == nil || *filter.Size != SizeLarge || filter.Milk != nil || filter.Temp != TempHot {
		t.Errorf("filter %+v", filter)
	}
	if got := FormatLine(Choice{BaseID: "filter", Size: str(SizeLarge), Temp: TempHot, Strength: StrengthRegular, Sweetener: SweetenerNone}); got != "large filter" {
		t.Errorf("got %q", got)
	}
	cold := mustNormalize(t, "cold_brew", Form{"size": "large", "temp": "extra_hot"})
	if cold.Size != nil || cold.Temp != TempHot {
		t.Errorf("cold brew %+v", cold)
	}
	if got := FormatLine(Choice{BaseID: "cold_brew", Temp: TempHot, Strength: StrengthRegular, Sweetener: SweetenerNone}); got != "cold brew" {
		t.Errorf("got %q", got)
	}
}

func TestNormalizeMacchiatoHasLengthNoSize(t *testing.T) {
	c := mustNormalize(t, "macchiato", Form{"length": "long"})
	if c.Length == nil || *c.Length != LengthLong || c.Size != nil {
		t.Errorf("macchiato %+v", c)
	}
}

func TestNormalizeUnknownDrinkReturnsNothing(t *testing.T) {
	if _, ok := Normalize("frappe-mochiatto", Form{}); ok {
		t.Error("an unknown drink was accepted")
	}
}

func TestSomethingElseNeedsAName(t *testing.T) {
	if _, ok := Normalize(OtherID, Form{"drink_name": "   "}); ok {
		t.Error("a blank name was accepted")
	}
	if got := DrinkError(Form{"base_id": OtherID}, "Unknown drink."); got != DrinkNameMissing {
		t.Errorf("got %q", got)
	}
	if got := DrinkError(Form{"base_id": "frappe"}, "Unknown drink."); got != "Unknown drink." {
		t.Errorf("got %q", got)
	}
	c := mustNormalize(t, OtherID, Form{"drink_name": "  Diet   Coke ", "own_cup": "on"})
	if got := FormatLine(c); got != "Diet Coke (own cup)" {
		t.Errorf("got %q", got)
	}
}

// The till summary's tests depend on these lines; the summary itself is
// ported with the orders.
func TestTillSummaryLines(t *testing.T) {
	cases := []struct {
		edit func(*Choice)
		want string
	}{
		{nil, "latte"},
		{func(c *Choice) { c.Size = str(SizeLarge) }, "large latte"},
		{func(c *Choice) { c.Milk = str(MilkOat) }, "oat latte"},
		{func(c *Choice) { c.Notes = str("extra hot") }, "latte (extra hot)"},
		{func(c *Choice) { c.BaseID, c.Size, c.Milk = "espresso", nil, nil }, "espresso"},
	}
	for _, tc := range cases {
		if got := formatSaved(t, saved(tc.edit)); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestFormFromValuesKeepsTheLastValue(t *testing.T) {
	f := FormFromValues(map[string][]string{"milk": {"oat", "soy"}, "empty": {}})
	if f["milk"] != "soy" {
		t.Errorf("milk %q, want the last value", f["milk"])
	}
	if _, ok := f["empty"]; ok {
		t.Error("a field with no values was kept")
	}
}
