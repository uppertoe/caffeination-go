package stats

import (
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// Python's arithmetic where it differs from the obvious Go, so that every
// figure the page prints is Python's to the last digit:
//
//   - sum() of floats uses Neumaier's compensated summation (pySum), and
//     statistics.fmean uses math.fsum, which is exact (fsum);
//   - statistics.variance, stdev and pstdev work in exact fractions and
//     round once at the end (variance, stdev, pstdev);
//   - round() rounds halves to even (math.RoundToEven), and % formatting
//     rounds the exact binary value (strconv does the same).
//
// Go may also fuse a multiplication and an addition into one instruction,
// which rounds once where Python rounds twice. Products that feed a sum are
// therefore wrapped in float64(...), which the language defines as a
// rounding that prevents the fusion.

// pySum is Python's built-in sum() over floats.
func pySum(xs []float64) float64 {
	f, c := 0.0, 0.0
	for _, x := range xs {
		t := f + x
		if math.Abs(f) >= math.Abs(x) {
			c += (f - t) + x
		} else {
			c += (x - t) + f
		}
		f = t
	}
	if c != 0 && !math.IsInf(c, 0) && !math.IsNaN(c) {
		f += c
	}
	return f
}

// fsum is Python's math.fsum: the correctly rounded sum (Shewchuk's
// algorithm, as CPython's mathmodule.c has it), for finite values.
func fsum(xs []float64) float64 {
	var p []float64
	for _, x := range xs {
		i := 0
		for _, y := range p {
			if math.Abs(x) < math.Abs(y) {
				x, y = y, x
			}
			hi := x + y
			yr := hi - x
			lo := y - yr
			if lo != 0 {
				p[i] = lo
				i++
			}
			x = hi
		}
		p = p[:i]
		if x != 0 {
			p = append(p, x)
		}
	}
	n := len(p)
	hi, lo := 0.0, 0.0
	if n > 0 {
		n--
		hi = p[n]
		for n > 0 {
			x := hi
			n--
			y := p[n]
			hi = x + y
			yr := hi - x
			lo = y - yr
			if lo != 0 {
				break
			}
		}
		if n > 0 && ((lo < 0 && p[n-1] < 0) || (lo > 0 && p[n-1] > 0)) {
			y := lo * 2
			x := hi + y
			yr := x - hi
			if y == yr {
				hi = x
			}
		}
	}
	return hi
}

// fmean is statistics.fmean.
func fmean(xs []float64) float64 { return fsum(xs) / float64(len(xs)) }

// sumSquares is statistics._ss: the exact sum of squared deviations from
// the exact mean.
func sumSquares(xs []float64) *big.Rat {
	sx, sxx := new(big.Rat), new(big.Rat)
	for _, x := range xs {
		r := new(big.Rat).SetFloat64(x)
		sx.Add(sx, r)
		sxx.Add(sxx, new(big.Rat).Mul(r, r))
	}
	n := new(big.Rat).SetInt64(int64(len(xs)))
	ss := new(big.Rat).Mul(n, sxx)
	ss.Sub(ss, new(big.Rat).Mul(sx, sx))
	return ss.Quo(ss, n)
}

func ratFloat(r *big.Rat) float64 {
	f, _ := r.Float64()
	return f
}

// variance is statistics.variance, for at least two values.
func variance(xs []float64) float64 {
	ss := sumSquares(xs)
	return ratFloat(ss.Quo(ss, new(big.Rat).SetInt64(int64(len(xs)-1))))
}

// stdev is statistics.stdev, for at least two values.
func stdev(xs []float64) float64 {
	ss := sumSquares(xs)
	ss.Quo(ss, new(big.Rat).SetInt64(int64(len(xs)-1)))
	return floatSqrtOfFrac(ss.Num(), ss.Denom())
}

// pstdev is statistics.pstdev, for at least one value.
func pstdev(xs []float64) float64 {
	ss := sumSquares(xs)
	ss.Quo(ss, new(big.Rat).SetInt64(int64(len(xs))))
	return floatSqrtOfFrac(ss.Num(), ss.Denom())
}

// floatSqrtOfFrac is statistics._float_sqrt_of_frac: √(n/m), correctly
// rounded.
func floatSqrtOfFrac(n, m *big.Int) float64 {
	const sqrtBitWidth = 2*53 + 3
	q := floorDiv(n.BitLen()-m.BitLen()-sqrtBitWidth, 2)
	var num, den *big.Int
	if q >= 0 {
		num = isqrtOfFracRTO(n, new(big.Int).Lsh(m, uint(2*q)))
		num.Lsh(num, uint(q))
		den = big.NewInt(1)
	} else {
		num = isqrtOfFracRTO(new(big.Int).Lsh(n, uint(-2*q)), m)
		den = new(big.Int).Lsh(big.NewInt(1), uint(-q))
	}
	return ratFloat(new(big.Rat).SetFrac(num, den))
}

// isqrtOfFracRTO is statistics._integer_sqrt_of_frac_rto: √(n/m) rounded
// to an integer with round-to-odd.
func isqrtOfFracRTO(n, m *big.Int) *big.Int {
	a := new(big.Int).Sqrt(new(big.Int).Quo(n, m))
	check := new(big.Int).Mul(a, a)
	check.Mul(check, m)
	if check.Cmp(n) != 0 {
		a.SetBit(a, 0, 1)
	}
	return a
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// pyMod is Python's % for integers: the result takes the divisor's sign.
func pyMod(a, b int) int {
	m := a % b
	if m != 0 && (m < 0) != (b < 0) {
		m += b
	}
	return m
}

// median is statistics.median.
func median(xs []float64) float64 {
	d := sortedCopy(xs)
	n := len(d)
	if n%2 == 1 {
		return d[n/2]
	}
	return (d[n/2-1] + d[n/2]) / 2
}

func sortedCopy(xs []float64) []float64 {
	d := append([]float64(nil), xs...)
	sort.Float64s(d)
	return d
}

// quantilesInclusive is statistics.quantiles(data, n=n, method="inclusive").
func quantilesInclusive(xs []float64, n int) []float64 {
	d := sortedCopy(xs)
	ld := len(d)
	if ld == 1 {
		out := make([]float64, n-1)
		for i := range out {
			out[i] = d[0]
		}
		return out
	}
	m := ld - 1
	var out []float64
	for i := 1; i < n; i++ {
		j, delta := i*m/n, i*m%n
		out = append(out, (float64(d[j]*float64(n-delta))+float64(d[j+1]*float64(delta)))/float64(n))
	}
	return out
}

// quantilesExclusive is statistics.quantiles(data, n=n), whose method is
// "exclusive", for at least two values.
func quantilesExclusive(xs []float64, n int) []float64 {
	d := sortedCopy(xs)
	ld := len(d)
	m := ld + 1
	var out []float64
	for i := 1; i < n; i++ {
		j := i * m / n
		j = min(max(j, 1), ld-1)
		delta := i*m - j*n
		out = append(out, (float64(d[j-1]*float64(n-delta))+float64(d[j]*float64(delta)))/float64(n))
	}
	return out
}

// pyRound is round(x) for a float: the nearest integer, halves to even.
func pyRound(x float64) int { return int(math.RoundToEven(x)) }

// ff is Python's "%.<places>f" % x.
func ff(x float64, places int) string { return strconv.FormatFloat(x, 'f', places, 64) }

// fg is Python's f"{x:g}".
func fg(x float64) string { return strconv.FormatFloat(x, 'g', 6, 64) }

// fsigned is Python's "%+.<places>f" % x.
func fsigned(x float64, places int) string {
	s := ff(x, places)
	if !strings.HasPrefix(s, "-") {
		s = "+" + s
	}
	return s
}

// thousands is Python's f"{n:,}" for an integer.
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}
