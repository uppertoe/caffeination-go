package stats

import "math/bits"

// pyRandom is Python's random.Random: the Mersenne Twister MT19937, seeded
// from an integer exactly as CPython seeds it, with Python's shuffle and
// randrange on top. Every draw on the statistics page (the permutation
// tests, the random allocations and the bootstraps) is made with it, so the
// Go app draws the very numbers the Python app drew from the same seed.
type pyRandom struct {
	mt  [mtN]uint32
	mti int
}

const (
	mtN = 624
	mtM = 397
)

// newPyRandom is random.Random(seed) for an integer seed. CPython splits the
// seed's absolute value into 32-bit words, least significant first, and
// feeds them to init_by_array; zero is the single word 0.
func newPyRandom(seed int64) *pyRandom {
	u := uint64(seed)
	if seed < 0 {
		u = uint64(-seed)
	}
	key := []uint32{}
	for u > 0 {
		key = append(key, uint32(u))
		u >>= 32
	}
	if len(key) == 0 {
		key = []uint32{0}
	}
	r := &pyRandom{}
	r.initByArray(key)
	return r
}

func (r *pyRandom) initGenrand(s uint32) {
	r.mt[0] = s
	for i := 1; i < mtN; i++ {
		r.mt[i] = 1812433253*(r.mt[i-1]^(r.mt[i-1]>>30)) + uint32(i)
	}
	r.mti = mtN
}

func (r *pyRandom) initByArray(key []uint32) {
	r.initGenrand(19650218)
	i, j := 1, 0
	k := max(mtN, len(key))
	for ; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1664525)) + key[j] + uint32(j)
		i++
		j++
		if i >= mtN {
			r.mt[0] = r.mt[mtN-1]
			i = 1
		}
		if j >= len(key) {
			j = 0
		}
	}
	for k = mtN - 1; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1566083941)) - uint32(i)
		i++
		if i >= mtN {
			r.mt[0] = r.mt[mtN-1]
			i = 1
		}
	}
	r.mt[0] = 0x80000000
}

// uint32 is genrand_uint32: the next 32 random bits.
func (r *pyRandom) uint32() uint32 {
	if r.mti >= mtN {
		for kk := 0; kk < mtN; kk++ {
			y := (r.mt[kk] & 0x80000000) | (r.mt[(kk+1)%mtN] & 0x7fffffff)
			v := r.mt[(kk+mtM)%mtN] ^ (y >> 1)
			if y&1 != 0 {
				v ^= 0x9908b0df
			}
			r.mt[kk] = v
		}
		r.mti = 0
	}
	y := r.mt[r.mti]
	r.mti++
	y ^= y >> 11
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	y ^= y >> 18
	return y
}

// randbelow is Random._randbelow_with_getrandbits: a uniform integer in
// [0, n) by rejection, drawing n.bit_length() bits at a time. n is at most
// 2³².
func (r *pyRandom) randbelow(n int) int {
	k := bits.Len(uint(n))
	for {
		v := int(r.uint32() >> (32 - k))
		if v < n {
			return v
		}
	}
}

// randrange is random.randrange(n) for n > 0.
func (r *pyRandom) randrange(n int) int { return r.randbelow(n) }

// shuffle is random.shuffle, in place.
func shuffle[T any](r *pyRandom, x []T) {
	for i := len(x) - 1; i >= 1; i-- {
		j := r.randbelow(i + 1)
		x[i], x[j] = x[j], x[i]
	}
}
