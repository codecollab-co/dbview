package testdata

import (
	"math/bits"
	"strconv"
)

// Every value is a pure function of (seed, stream, row), so a run can start at any row and gives the same data
// each time. A stream is a column (or a foreign-key group), so adding or leaving out one column does not change
// the others. The mixing function is splitmix64.

const golden = 0x9e3779b97f4a7c15

func mix(x uint64) uint64 {
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// rng is a small generator seeded for one value.
type rng struct{ s uint64 }

func at(seed, stream uint64, row int64) *rng {
	return &rng{s: mix(mix(seed+golden*(stream+1)) + uint64(row)*golden)}
}

func (r *rng) u64() uint64 { r.s += golden; return mix(r.s) }

// intn returns a number in [0, n). n must be above 0.
func (r *rng) intn(n uint64) uint64 { return r.u64() % n }

// between returns a number in [lo, hi].
func (r *rng) between(lo, hi int64) int64 {
	if hi <= lo {
		return lo
	}
	return lo + int64(r.intn(uint64(hi-lo)+1)) //nolint:gosec // hi-lo+1 fits: both are int64 and hi > lo
}

func (r *rng) float() float64 { return float64(r.u64()>>11) / (1 << 53) }

func (r *rng) pick(list []string) string { return list[r.intn(uint64(len(list)))] }

// perm is a one-to-one walk over [0, m): apply(i) differs for every i below m. It is affine (a*i+b mod m) with a
// coprime to m, which is enough to look scattered and costs no memory.
type perm struct{ m, a, b uint64 }

func newPerm(m, seed, stream uint64) perm {
	if m <= 1 {
		return perm{m: 1}
	}
	r := at(seed, stream, -1)
	a := r.intn(m)
	for a == 0 || gcd(a, m) != 1 {
		a = a%(m-1) + 1
	}
	return perm{m: m, a: a, b: r.intn(m)}
}

func gcd(a, b uint64) uint64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func (p perm) apply(i uint64) uint64 {
	if p.m <= 1 {
		return 0
	}
	hi, lo := bits.Mul64(p.a, i%p.m)
	_, rem := bits.Div64(hi, lo, p.m) // hi < m because a and i%m are both below m
	return (rem + p.b) % p.m
}

const base36 = "0123456789abcdefghijklmnopqrstuvwxyz"

// suffixWidth is how many base-36 characters tell rows apart.
func suffixWidth(rows int64) int {
	w := 1
	for n := int64(36); n < rows; n *= 36 {
		w++
	}
	return w
}

// suffix is a fixed-width base-36 text that differs for every row below 36^width.
func suffix(p perm, row int64, width int) string {
	n := p.apply(uint64(row)) //nolint:gosec // row is never negative
	out := make([]byte, width)
	for i := width - 1; i >= 0; i-- {
		out[i] = base36[n%36]
		n /= 36
	}
	return string(out)
}

func pow36(width int) uint64 {
	m := uint64(1)
	for range width {
		m *= 36
	}
	return m
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
