package menu

// Caffeine estimates for the statistics page. Café coffee varies
// severalfold, so these are averages, not measurements of any one cup.
//
// Espresso: 106 ± 38 mg (mean ± SD) per café serve, ranging from 25 to
// 214 mg, measured in 97 Gold Coast café espressos by Desbrow et al., Food
// Chem Toxicol 2007;45:1588-92. (The often-quoted "107 (25-214)" pairs the
// 2012 follow-up's mean with this paper's range.) Filter, tea and hot
// chocolate come from the Australian Institute of Sport's caffeine table.
// Cold brew, chai and matcha have no Australian measurements, so these are
// overseas estimates.
const (
	// MgPerShot is the mean caffeine in one café espresso shot, in
	// milligrams.
	MgPerShot = 106
	// MgPerShotSD is the standard deviation of MgPerShot.
	MgPerShotSD = 38
	// MgPerShotMin and MgPerShotMax are the range of the measured shots.
	MgPerShotMin = 25
	MgPerShotMax = 214
)

// fixedShots are the shots in the espresso drinks that do not come in a
// size.
var fixedShots = map[string]float64{
	"macchiato": 1,
	"piccolo":   1,
	"magic":     2,
}

// shotsBySize are the shots in a milk drink of each size.
var shotsBySize = map[string]float64{SizeSmall: 1, SizeRegular: 1, SizeLarge: 2}

// nonEspressoMg is the caffeine of each drink made without espresso, in
// milligrams.
var nonEspressoMg = map[string]float64{
	"hot_chocolate": 5,
	"chai_latte":    35,
	"matcha_latte":  70,
	"filter":        80,
	"cold_brew":     150,
}

// CaffeineParts returns a drink's caffeine as espresso shots and other
// milligrams, so that the uncertainty in a café shot can be applied to the
// shots alone. A nil size or shots is a NULL column. A decaf shot counts as
// 3% of a shot. A drink named in free text counts as none, because the
// statistics leave those drinks out.
func CaffeineParts(baseID string, size *string, strength string, shots *int) (float64, float64) {
	if baseID == OtherID {
		return 0, 0
	}
	if mg, ok := nonEspressoMg[baseID]; ok {
		return 0, mg
	}
	var n float64
	switch {
	case baseID == "espresso":
		n = 1
		if shots != nil && *shots != 0 {
			n = float64(*shots)
		}
	case fixedShots[baseID] != 0:
		n = fixedShots[baseID]
	case baseID == "long_black":
		n = 2
		if size != nil && *size == SizeLarge {
			n = 3
		}
	default:
		key := SizeRegular
		if size != nil && *size != "" {
			key = *size
		}
		n = 1
		if v, ok := shotsBySize[key]; ok {
			n = v
		}
	}
	switch strength {
	case StrengthExtraShot:
		n++
	case StrengthWeak:
		n = max(n-0.5, 0.5)
	}
	if strength == StrengthDecaf {
		n *= 0.03
	}
	other := 0.0
	if baseID == "dirty_chai" {
		other = nonEspressoMg["chai_latte"]
	}
	return n, other
}

// EstimatedCaffeineMg returns the estimated caffeine in one drink, in
// milligrams.
func EstimatedCaffeineMg(baseID string, size *string, strength string, shots *int) float64 {
	n, other := CaffeineParts(baseID, size, strength, shots)
	return n*MgPerShot + other
}
