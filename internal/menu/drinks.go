package menu

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Choice is a drink with its options, as a person's usual drink (the
// saveddrink table) or a one-off drink on an order line stores it. The
// pointer fields are nullable columns: nil is NULL, which the database keeps
// apart from an empty string.
type Choice struct {
	BaseID    string
	Temp      string
	Size      *string
	Milk      *string
	Strength  string
	Sweetener string
	Length    *string
	Shots     *int
	OwnCup    bool
	Notes     *string
	DrinkName *string
}

// The column names of a Choice, in the orders the Python app lists them.
var (
	// LineFields is the order of the columns that FormatLine reads, shared
	// with the column-only roster queries so that a row can be formatted
	// without loading a whole saved drink.
	LineFields = []string{
		"base_id", "length", "size", "temp", "strength", "milk", "sweetener", "notes",
		"shots", "own_cup", "drink_name",
	}
	// HistoryFields are the options a drink change records: everything
	// ordered, apart from the notes.
	HistoryFields = []string{
		"base_id", "temp", "size", "milk", "strength", "sweetener", "length", "shots", "own_cup",
		"drink_name",
	}
	// DrinkOptionFields are the options an order line can carry as a
	// one-off drink.
	DrinkOptionFields = []string{
		"base_id", "temp", "size", "milk", "strength", "sweetener", "length", "shots",
		"own_cup", "notes", "drink_name",
	}
)

// Form is a submitted form, one value for each field. A field that was not
// sent is absent; every rule here treats an absent field as empty.
type Form map[string]string

// FormFromValues returns the form for the given values. Where a field was
// sent more than once, the last value counts, as it does in Starlette's
// forms, which the Python app reads.
func FormFromValues(v url.Values) Form {
	f := make(Form, len(v))
	for k, vs := range v {
		if len(vs) > 0 {
			f[k] = vs[len(vs)-1]
		}
	}
	return f
}

// The limits and messages for free text in the drink form.
const (
	// NotesMax is the most characters (code points) a note keeps.
	NotesMax = 80
	// DrinkNameMax is the most characters (code points) the name of a
	// "Something else" drink keeps.
	DrinkNameMax = 40
	// DrinkNameMissing is the message for a "Something else" drink saved
	// without a name.
	DrinkNameMissing = "Enter the name of the drink."
)

// Normalize turns the fields of a drink form into a drink to store,
// following the drink's rules: an option the drink does not take is
// dropped, and a value that is not one of the option's values is replaced by
// the default. It returns false if baseID is not on the menu, or if the
// drink is one the person names and the name is blank; DrinkError gives the
// message for the form.
func Normalize(baseID string, form Form) (Choice, bool) {
	drink, ok := Get(baseID)
	if !ok {
		return Choice{}, false
	}
	pick := func(key string, valid []string, fallback string) string {
		if v, ok := form[key]; ok && slices.Contains(valid, v) {
			return v
		}
		return fallback
	}
	c := Choice{BaseID: drink.ID}
	temps := []string{TempHot}
	if drink.AllowsExtraHot() {
		temps = append(temps, TempExtraHot)
	}
	if drink.AllowsIced {
		temps = append(temps, TempIced)
	}
	c.Temp = pick("temp", temps, TempHot)
	if drink.Sized {
		fallback := drink.DefaultSize
		if fallback == "" {
			fallback = SizeRegular
		}
		c.Size = ptr(pick("size", Sizes, fallback))
	}
	if drink.MilkPolicy == MilkRequired {
		c.Milk = ptr(pick("milk", Milks, MilkFullCream))
	}
	c.Strength = StrengthRegular
	if drink.AllowsStrength {
		c.Strength = pick("strength", Strengths, StrengthRegular)
	}
	c.Sweetener = SweetenerNone
	if drink.AllowsSweetener {
		c.Sweetener = pick("sweetener", Sweeteners, SweetenerNone)
	}
	if drink.HasLength {
		c.Length = ptr(pick("length", Lengths, LengthShort))
	}
	if len(drink.ShotChoices) > 0 {
		shots := drink.ShotChoices[0]
		if n, ok := pyInt(form["shots"]); ok && slices.Contains(drink.ShotChoices, n) {
			shots = n
		}
		c.Shots = &shots
	}
	switch form["own_cup"] {
	case "1", "on", "true":
		c.OwnCup = true
	}
	if notes := pyPrefix(pyStrip(form["notes"]), NotesMax); notes != "" {
		c.Notes = &notes
	}
	if drink.Named {
		name := pyPrefix(pyJoinWords(form["drink_name"]), DrinkNameMax)
		if name == "" {
			return Choice{}, false
		}
		c.DrinkName = &name
	}
	return c, true
}

// DrinkError returns the message for a drink form that Normalize refused:
// DrinkNameMissing when the drink is one the person names, and otherwise
// the page's own fallback message.
func DrinkError(form Form, fallback string) string {
	if d, ok := Get(form["base_id"]); ok && d.Named {
		return DrinkNameMissing
	}
	return fallback
}

// FormatDrink returns the till line for a saved drink of the given menu
// drink, using the drink's id rather than the stored one.
func FormatDrink(drink Drink, c Choice) string {
	c.BaseID = drink.ID
	return FormatLine(c)
}

// FormatLine returns the till line for a drink, lowercase and ordered as a
// barista calls it, such as "large oat flat white (1 sugar, own cup)".
//
// A drink no longer on the menu is shown as its raw id. A drink the person
// named ("Something else") is its name as typed, or "something else" when
// there is no name (the statistics keep none). An option value that is not
// on the menu where the line needs its label, such as a strength of
// "half_caf", makes FormatLine panic, as the Python code fails with a
// KeyError; normalised drinks never hold one.
func FormatLine(c Choice) string {
	drink, ok := Get(c.BaseID)
	if !ok {
		return c.BaseID
	}
	var parts []string
	// The macchiato's length comes before the drink's name: "short
	// macchiato".
	if drink.HasLength && c.Length != nil && *c.Length != "" {
		parts = append(parts, *c.Length)
	}
	// The size, only when it is not the default.
	if drink.Sized && c.Size != nil && *c.Size != "" && (drink.DefaultSize == "" || *c.Size != drink.DefaultSize) {
		parts = append(parts, *c.Size)
	}
	if drink.AllowsIced && c.Temp == TempIced {
		parts = append(parts, "iced")
	} else if drink.AllowsExtraHot() && c.Temp == TempExtraHot {
		parts = append(parts, "extra hot")
	}
	if drink.AllowsStrength && c.Strength != StrengthRegular {
		parts = append(parts, pyLower(mustLabel(StrengthLabels, c.Strength)))
	}
	if drink.MilkPolicy == MilkRequired && c.Milk != nil && *c.Milk != "" && *c.Milk != MilkFullCream {
		parts = append(parts, pyLower(mustLabel(MilkLabels, *c.Milk)))
	}
	// "double espresso": the number of shots is part of the drink's name.
	if len(drink.ShotChoices) > 0 && c.Shots != nil && *c.Shots == 2 {
		parts = append(parts, "double")
	}
	if drink.Named && c.DrinkName != nil && *c.DrinkName != "" {
		parts = append(parts, *c.DrinkName)
	} else {
		parts = append(parts, pyLower(drink.Display))
	}
	line := strings.Join(parts, " ")

	var extras []string
	if c.Sweetener != "" && c.Sweetener != SweetenerNone {
		extras = append(extras, pyLower(mustLabel(SweetenerLabels, c.Sweetener)))
	}
	if c.OwnCup {
		extras = append(extras, "own cup")
	}
	if c.Notes != nil && *c.Notes != "" {
		// Notes are free text, lowercased here so that the till line stays
		// lowercase; the stored note keeps the person's typing.
		extras = append(extras, pyLower(*c.Notes))
	}
	if len(extras) > 0 {
		line += " (" + strings.Join(extras, ", ") + ")"
	}
	return line
}

// mustLabel returns the label for value, panicking as Python's KeyError
// does when value is not one of the options.
func mustLabel(labels Labels, value string) string {
	label, ok := labels.Label(value)
	if !ok {
		panic(fmt.Sprintf("menu: no label for option value %q", value))
	}
	return label
}

func ptr[T any](v T) *T {
	return &v
}
