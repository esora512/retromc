// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only
// Based on Java's java.util.Random (OpenJDK).

// Package worldgen is Minecraft Beta 1.7.3's world generation, ported from BetrockPlusPlus
// (https://github.com/OfficialPixelBrush/BetrockPlusPlus). Same seed, same world.
package worldgen

import "math"

// Random is java.util.Random, bit for bit
type Random struct {
	seed          uint64
	nextGaussian  float64
	haveNextGauss bool
}

const (
	jMultiplier = 0x5DEECE66D
	jAddend     = 0xB
	jMask       = (1 << 48) - 1
)

func NewRandom(seed int64) *Random { r := &Random{}; r.SetSeed(seed); return r }

func (r *Random) SetSeed(s int64) {
	r.seed = (uint64(s) ^ jMultiplier) & jMask
	r.haveNextGauss = false
}

func (r *Random) next(bits uint) int32 {
	r.seed = (r.seed*jMultiplier + jAddend) & jMask
	return int32(int64(r.seed) >> (48 - bits))
}

func (r *Random) NextInt() int32 { return r.next(32) }

// NextIntN is nextInt(bound); bound must be > 0 (Java throws otherwise)
func (r *Random) NextIntN(bound int32) int32 {
	if bound <= 0 {
		panic("worldgen: bound must be positive")
	}
	if bound&-bound == bound { // a power of two
		return int32((int64(bound) * int64(r.next(31))) >> 31)
	}
	for {
		bits := r.next(31)
		val := bits % bound
		if int32(uint32(bits)-uint32(val)+uint32(bound-1)) >= 0 {
			return val
		}
	}
}

func (r *Random) NextLong() int64 { return int64(r.next(32))<<32 + int64(r.next(32)) }

func (r *Random) NextDouble() float64 {
	return float64(int64(r.next(26))<<27+int64(r.next(27))) / float64(int64(1)<<53)
}

func (r *Random) NextFloat() float32 { return float32(r.next(24)) / float32(1<<24) }

func (r *Random) NextBool() bool { return r.next(1) != 0 }

func (r *Random) NextGaussian() float64 {
	if r.haveNextGauss {
		r.haveNextGauss = false
		return r.nextGaussian
	}
	for {
		v1 := 2*r.NextDouble() - 1
		v2 := 2*r.NextDouble() - 1
		s := v1*v1 + v2*v2
		if s < 1 && s != 0 {
			m := math.Sqrt(-2 * math.Log(s) / s)
			r.nextGaussian, r.haveNextGauss = v2*m, true
			return v1 * m
		}
	}
}

// ---------------------------------------------------------------- Java's numeric casts and MathHelper

// d2i is Java's (int) cast of a double: saturating, NaN is 0
func d2i(v float64) int32 {
	switch {
	case v != v:
		return 0
	case v >= 1<<31:
		return math.MaxInt32
	case v <= -(1 << 31):
		return math.MinInt32
	}
	return int32(v)
}

// d2l is Java's (long) cast of a double
func d2l(v float64) int64 {
	switch {
	case v != v:
		return 0
	case v >= 1<<63:
		return math.MaxInt64
	case v <= -(1 << 63):
		return math.MinInt64
	}
	return int64(v)
}

// f2i is Java's (int) cast of a float
func f2i(v float32) int32 { return d2i(float64(v)) }

func lerp(t, a, b float64) float64 { return a + t*(b-a) }

// MathHelper's sine table: Beta uses it (in floats) for caves and trees, so the shapes match only with it
var sinTable = func() []float32 {
	t := make([]float32, 65536)
	for i := range t {
		t[i] = float32(math.Sin(float64(i) * math.Pi * 2 / 65536))
	}
	return t
}()

func mhSin(x float32) float32 { return sinTable[f2i(x*10430.378)&65535] }
func mhCos(x float32) float32 { return sinTable[f2i(x*10430.378+16384)&65535] }

func floorF(x float32) int32 {
	i := f2i(x)
	if x < float32(i) {
		return i - 1
	}
	return i
}

func floorD(x float64) int32 {
	i := d2i(x)
	if x < float64(i) {
		return i - 1
	}
	return i
}
