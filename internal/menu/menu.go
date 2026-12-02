// Package menu is the drink taxonomy: every drink on the menu, the options
// each one takes, the labels the pages show for those options, and the
// rules that turn a submitted form into a drink and a drink into its line at
// the till. It is a port of the Python app's app/menu.py and app/drinks.py,
// and keeps their behaviour exactly; the tests compare it with cases
// generated from the Python code by tools/parity/gen_menu_cases.py.
//
// The menu is fixed in code. Adding a drink is a code change, and saved
// drinks refer to a drink by its stable string id, so that old orders
// survive changes to the menu.
package menu

import "slices"

// Family groups drinks by what they are made from.
type Family string

// The families of drink.
const (
	FamilyEspresso Family = "espresso"
	FamilyBlack    Family = "black"
	FamilyMilk     Family = "milk"
	FamilyMilkChoc Family = "milk_choc"
	FamilyChoc     Family = "choc"
	FamilySpice    Family = "spice"
	FamilySpiceEsp Family = "spice_esp"
	FamilyTea      Family = "tea"
	// FamilyOther is a drink the person names in free text.
	FamilyOther Family = "other"
)

// MilkPolicy says whether, and how, a drink takes milk.
type MilkPolicy string

// The milk policies.
const (
	// MilkNone is a drink served black; the form hides milk and strength.
	MilkNone MilkPolicy = "none"
	// MilkDash is a drink with a dash of milk; the form hides milk and
	// strength.
	MilkDash MilkPolicy = "dash"
	// MilkRequired is a drink of which milk is a part.
	MilkRequired MilkPolicy = "required"
)

// The values of each drink option, as the database stores them. The option
// fields of a Choice hold these strings rather than a named type, because
// the database may hold any string.
const (
	SizeSmall   = "small"
	SizeRegular = "regular"
	SizeLarge   = "large"

	MilkFullCream   = "full_cream"
	MilkSkinny      = "skinny"
	MilkOat         = "oat"
	MilkSoy         = "soy"
	MilkAlmond      = "almond"
	MilkLactoseFree = "lactose_free"

	StrengthRegular   = "regular"
	StrengthWeak      = "weak"
	StrengthExtraShot = "extra_shot"
	StrengthDecaf     = "decaf"

	SweetenerNone     = "none"
	SweetenerOneSugar = "one_sugar"
	SweetenerTwoSugar = "two_sugar"
	SweetenerHoney    = "honey"

	TempHot      = "hot"
	TempExtraHot = "extra_hot"
	TempIced     = "iced"

	LengthShort = "short"
	LengthLong  = "long"
)

// The values of each option, in the order Python declares them.
var (
	Families     = []Family{FamilyEspresso, FamilyBlack, FamilyMilk, FamilyMilkChoc, FamilyChoc, FamilySpice, FamilySpiceEsp, FamilyTea, FamilyOther}
	MilkPolicies = []MilkPolicy{MilkNone, MilkDash, MilkRequired}
	Sizes        = []string{SizeSmall, SizeRegular, SizeLarge}
	Milks        = []string{MilkFullCream, MilkSkinny, MilkOat, MilkSoy, MilkAlmond, MilkLactoseFree}
	Strengths    = []string{StrengthRegular, StrengthWeak, StrengthExtraShot, StrengthDecaf}
	Sweeteners   = []string{SweetenerNone, SweetenerOneSugar, SweetenerTwoSugar, SweetenerHoney}
	Temps        = []string{TempHot, TempExtraHot, TempIced}
	Lengths      = []string{LengthShort, LengthLong}
)

// Option is one value of a drink option with the label the pages show for
// it.
type Option struct {
	Value string
	Label string
}

// Labels is a list of options in the order the pages show them.
type Labels []Option

// Label returns the label for value, and false if value is not one of the
// options.
func (l Labels) Label(value string) (string, bool) {
	for _, o := range l {
		if o.Value == value {
			return o.Label, true
		}
	}
	return "", false
}

// The labels of each option, in the order Python lists them.
var (
	MilkLabels = Labels{
		{MilkFullCream, "Full cream"},
		{MilkSkinny, "Skinny"},
		{MilkOat, "Oat"},
		{MilkSoy, "Soy"},
		{MilkAlmond, "Almond"},
		{MilkLactoseFree, "Lactose-free"},
	}
	StrengthLabels = Labels{
		{StrengthRegular, "Regular strength"},
		{StrengthWeak, "Weak"},
		{StrengthExtraShot, "Extra shot"},
		{StrengthDecaf, "Decaf"},
	}
	SweetenerLabels = Labels{
		{SweetenerNone, "No sugar"},
		{SweetenerOneSugar, "1 sugar"},
		{SweetenerTwoSugar, "2 sugars"},
		{SweetenerHoney, "Honey"},
	}
	TempLabels = Labels{
		{TempHot, "Hot"},
		{TempExtraHot, "Extra hot"},
		{TempIced, "Iced"},
	}
	SizeLabels = Labels{
		{SizeSmall, "Small"},
		{SizeRegular, "Regular"},
		{SizeLarge, "Large"},
	}
)

// Drink is one entry on the menu and the rules for the options it takes.
type Drink struct {
	// ID is the stable id that saved drinks and orders store.
	ID string
	// Display is the name the pages show, such as "Flat white".
	Display    string
	Family     Family
	MilkPolicy MilkPolicy
	// Sized is true when the drink comes in a size.
	Sized bool
	// HasLength is true when the drink is short or long (the macchiato).
	HasLength      bool
	AllowsStrength bool
	AllowsIced     bool
	// DefaultSize is the size the form starts on, or "" for a drink without
	// one.
	DefaultSize string
	// ShotChoices are the shot counts the person can choose between; the
	// first is the default. An empty list means the shots are fixed.
	ShotChoices []int
	// ServedNote is the note shown under the form when an option is hidden
	// by rule, or "" for none.
	ServedNote string
	// Named is true for the drink the person names in free text
	// ("Something else"): the name is the till line, and no other option
	// applies.
	Named           bool
	AllowsSweetener bool
}

// AllowsExtraHot reports whether the drink may be ordered extra hot. Extra
// hot is a request about steaming the milk, so it applies to exactly the
// drinks made with milk.
func (d Drink) AllowsExtraHot() bool {
	return d.MilkPolicy == MilkRequired
}

// OtherID is the id of the drink the person names in free text.
const OtherID = "other"

// drinks is the menu, in the order the form shows it.
var drinks = []Drink{
	{ID: "latte", Display: "Latte", Family: FamilyMilk, MilkPolicy: MilkRequired, Sized: true, AllowsStrength: true, AllowsIced: true, DefaultSize: SizeSmall, AllowsSweetener: true},
	{ID: "flat_white", Display: "Flat white", Family: FamilyMilk, MilkPolicy: MilkRequired, Sized: true, AllowsStrength: true, DefaultSize: SizeSmall, AllowsSweetener: true},
	{ID: "cappuccino", Display: "Cappuccino", Family: FamilyMilk, MilkPolicy: MilkRequired, Sized: true, AllowsStrength: true, DefaultSize: SizeSmall, AllowsSweetener: true},
	{ID: "magic", Display: "Magic", Family: FamilyMilk, MilkPolicy: MilkRequired, ServedNote: "Served as a 150 ml double ristretto + steamed milk. Fixed size.", AllowsSweetener: true},
	{ID: "piccolo", Display: "Piccolo", Family: FamilyEspresso, MilkPolicy: MilkRequired, ServedNote: "A double ristretto with steamed milk in a 90 ml glass.", AllowsSweetener: true},
	{ID: "espresso", Display: "Espresso", Family: FamilyEspresso, MilkPolicy: MilkNone, ShotChoices: []int{1, 2}, ServedNote: "Served black, no size.", AllowsSweetener: true},
	{ID: "macchiato", Display: "Macchiato", Family: FamilyEspresso, MilkPolicy: MilkDash, HasLength: true, ServedNote: "Long has more milk than short.", AllowsSweetener: true},
	{ID: "long_black", Display: "Long black", Family: FamilyBlack, MilkPolicy: MilkNone, Sized: true, AllowsStrength: true, AllowsIced: true, DefaultSize: SizeSmall, ServedNote: "Served black.", AllowsSweetener: true},
	{ID: "filter", Display: "Filter", Family: FamilyBlack, MilkPolicy: MilkNone, Sized: true, DefaultSize: SizeSmall, ServedNote: "Batch-brewed filter coffee, served black.", AllowsSweetener: true},
	{ID: "cold_brew", Display: "Cold brew", Family: FamilyBlack, MilkPolicy: MilkNone, ServedNote: "Served cold and black.", AllowsSweetener: true},
	{ID: "mocha", Display: "Mocha", Family: FamilyMilkChoc, MilkPolicy: MilkRequired, Sized: true, AllowsStrength: true, AllowsIced: true, DefaultSize: SizeSmall, AllowsSweetener: true},
	{ID: "hot_chocolate", Display: "Hot chocolate", Family: FamilyChoc, MilkPolicy: MilkRequired, Sized: true, AllowsIced: true, DefaultSize: SizeSmall, AllowsSweetener: true},
	{ID: "chai_latte", Display: "Chai latte", Family: FamilySpice, MilkPolicy: MilkRequired, Sized: true, AllowsIced: true, DefaultSize: SizeSmall, AllowsSweetener: true},
	{ID: "dirty_chai", Display: "Dirty chai", Family: FamilySpiceEsp, MilkPolicy: MilkRequired, Sized: true, AllowsStrength: true, AllowsIced: true, DefaultSize: SizeSmall, AllowsSweetener: true},
	{ID: "matcha_latte", Display: "Matcha latte", Family: FamilyTea, MilkPolicy: MilkRequired, Sized: true, AllowsIced: true, DefaultSize: SizeSmall, AllowsSweetener: true},
	// Last, so that the menu's own drinks are found first. What people name
	// here shows which drinks to add to the menu properly.
	{ID: OtherID, Display: "Something else", Family: FamilyOther, MilkPolicy: MilkNone, Named: true},
}

// Drinks returns the menu in the order the form shows it. The slice is a
// copy, so changing it does not change the menu.
func Drinks() []Drink {
	out := slices.Clone(drinks)
	for i := range out {
		out[i].ShotChoices = slices.Clone(out[i].ShotChoices)
	}
	return out
}

// Get returns the drink with the given id, and false if no drink on the
// menu has it.
func Get(id string) (Drink, bool) {
	for _, d := range drinks {
		if d.ID == id {
			return d, true
		}
	}
	return Drink{}, false
}
