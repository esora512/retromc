// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

// ---------------------------------------------------------------- Perlin noise (Beta's "improved" Perlin)

type perlin struct {
	perm       [512]int32
	cx, cy, cz float64
}

func newPerlin(r *Random) *perlin {
	p := &perlin{}
	p.cx, p.cy, p.cz = r.NextDouble()*256, r.NextDouble()*256, r.NextDouble()*256
	for i := int32(0); i < 256; i++ {
		p.perm[i] = i
	}
	for i := int32(0); i < 256; i++ {
		j := r.NextIntN(256-i) + i
		p.perm[i], p.perm[j] = p.perm[j], p.perm[i]
		p.perm[i+256] = p.perm[i]
	}
	return p
}

var (
	grad3U = [16]int8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1}
	grad3V = [16]int8{1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2, 0, 2, 0, 2}
	grad2U = [16]int8{0, 0, 0, 0, 0, 0, 0, 0, 2, 2, 2, 2, 2, 2, 2, 2}
	grad2V = [16]int8{2, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1, 0, 1, 0, 1}
	sign0  = [16]float64{1, -1, 1, -1, 1, -1, 1, -1, 1, -1, 1, -1, 1, -1, 1, -1}
	sign1  = [16]float64{1, 1, -1, -1, 1, 1, -1, -1, 1, 1, -1, -1, 1, 1, -1, -1}
)

func grad3(hash int32, x, y, z float64) float64 {
	h := uint32(hash) & 15
	c := [3]float64{x, y, z}
	return c[grad3U[h]]*sign0[h] + c[grad3V[h]]*sign1[h]
}

func grad2(hash int32, x, y float64) float64 {
	h := uint32(hash) & 15
	c := [3]float64{x, y, 0}
	return c[grad2U[h]]*sign0[h] + c[grad2V[h]]*sign1[h]
}

func fade(v float64) float64 { return v * v * v * (v*(v*6-15) + 10) }

// at: one sample (used by the nether and old infdev code)
func (p *perlin) at(x, y, z float64) float64 {
	x += p.cx
	y += p.cy
	z += p.cz
	xi, yi, zi := d2i(x), d2i(y), d2i(z)
	if x < float64(xi) {
		xi--
	}
	if y < float64(yi) {
		yi--
	}
	if z < float64(zi) {
		zi--
	}
	X, Y, Z := xi&255, yi&255, zi&255
	x -= float64(xi)
	y -= float64(yi)
	z -= float64(zi)
	w, v, u := fade(x), fade(y), fade(z)
	pm := &p.perm
	pXY := pm[X] + Y
	pXYZ := pm[pXY] + Z
	pXY = pm[pXY+1] + Z
	X = pm[X+1] + Y
	Y = pm[X] + Z
	X = pm[X+1] + Z
	return lerp(u,
		lerp(v,
			lerp(w, grad3(pm[pXYZ], x, y, z), grad3(pm[Y], x-1, y, z)),
			lerp(w, grad3(pm[pXY], x, y-1, z), grad3(pm[X], x-1, y-1, z))),
		lerp(v,
			lerp(w, grad3(pm[pXYZ+1], x, y, z-1), grad3(pm[Y+1], x-1, y, z-1)),
			lerp(w, grad3(pm[pXY+1], x, y-1, z-1), grad3(pm[X+1], x-1, y-1, z-1))))
}

// field adds a box of noise to out (x, then z, then y innermost), scaled down by amplitude
func (p *perlin) field(out []float64, ox, oy, oz float64, sx, sy, sz int, scx, scy, scz, amplitude float64) {
	inv := 1 / amplitude
	pm := &p.perm
	n := 0
	if sy == 1 {
		for x := 0; x < sx; x++ {
			fx := (ox+float64(x))*scx + p.cx
			ix := d2i(fx)
			if fx < float64(ix) {
				ix--
			}
			px := ix & 255
			fx -= float64(ix)
			u := fade(fx)
			for z := 0; z < sz; z++ {
				fz := (oz+float64(z))*scz + p.cz
				iz := d2i(fz)
				if fz < float64(iz) {
					iz--
				}
				pz := iz & 255
				fz -= float64(iz)
				w := fade(fz)
				a := pm[px]
				aa := pm[a] + pz
				b := pm[px+1]
				ba := pm[b] + pz
				x1 := lerp(u, grad2(pm[aa], fx, fz), grad3(pm[ba], fx-1, 0, fz))
				x2 := lerp(u, grad3(pm[aa+1], fx, 0, fz-1), grad3(pm[ba+1], fx-1, 0, fz-1))
				out[n] += lerp(w, x1, x2) * inv
				n++
			}
		}
		return
	}
	lastY := int32(-1)
	var ax, bx, ay, by float64
	for x := 0; x < sx; x++ {
		fx := (ox+float64(x))*scx + p.cx
		ix := d2i(fx)
		if fx < float64(ix) {
			ix--
		}
		px := ix & 255
		fx -= float64(ix)
		u := fade(fx)
		for z := 0; z < sz; z++ {
			fz := (oz+float64(z))*scz + p.cz
			iz := d2i(fz)
			if fz < float64(iz) {
				iz--
			}
			pz := iz & 255
			fz -= float64(iz)
			w := fade(fz)
			for y := 0; y < sy; y++ {
				fy := (oy+float64(y))*scy + p.cy
				iy := d2i(fy)
				if fy < float64(iy) {
					iy--
				}
				py := iy & 255
				fy -= float64(iy)
				v := fade(fy)
				// Beta reuses the corner gradients while the lattice Y stays the same (with its fy then)
				if y == 0 || py != lastY {
					lastY = py
					a := pm[px] + py
					aa := pm[a] + pz
					ab := pm[a+1] + pz
					b := pm[px+1] + py
					ba := pm[b] + pz
					bb := pm[b+1] + pz
					ax = lerp(u, grad3(pm[aa], fx, fy, fz), grad3(pm[ba], fx-1, fy, fz))
					bx = lerp(u, grad3(pm[ab], fx, fy-1, fz), grad3(pm[bb], fx-1, fy-1, fz))
					ay = lerp(u, grad3(pm[aa+1], fx, fy, fz-1), grad3(pm[ba+1], fx-1, fy, fz-1))
					by = lerp(u, grad3(pm[ab+1], fx, fy-1, fz-1), grad3(pm[bb+1], fx-1, fy-1, fz-1))
				}
				out[n] += lerp(w, lerp(v, ax, bx), lerp(v, ay, by)) * inv
				n++
			}
		}
	}
}

// Octaves of Perlin noise ("NoiseGeneratorOctaves")
type Octaves struct{ gens []*perlin }

func NewOctaves(r *Random, n int) *Octaves {
	o := &Octaves{gens: make([]*perlin, n)}
	for i := range o.gens {
		o.gens[i] = newPerlin(r)
	}
	return o
}

// At2 is func_647_a: one 2D sample of all octaves
func (o *Octaves) At2(x, z float64) float64 {
	v, s := 0.0, 1.0
	for _, g := range o.gens {
		v += g.at(x*s, z*s, 0) / s
		s /= 2
	}
	return v
}

// Field is generateNoiseOctaves: out gets sx*sy*sz samples
func (o *Octaves) Field(out []float64, x, y, z float64, sx, sy, sz int, scx, scy, scz float64) []float64 {
	n := sx * sy * sz
	if cap(out) < n {
		out = make([]float64, n)
	}
	out = out[:n]
	for i := range out {
		out[i] = 0
	}
	m := 1.0
	for _, g := range o.gens {
		g.field(out, x, y, z, sx, sy, sz, scx*m, scy*m, scz*m, m)
		m /= 2
	}
	return out
}

// Field2 is func_4103_a: a 2D field (y fixed at 10)
func (o *Octaves) Field2(out []float64, x, z int32, sx, sz int, scx, scz float64) []float64 {
	return o.Field(out, float64(x), 10, float64(z), sx, 1, sz, scx, 1, scz)
}

// ---------------------------------------------------------------- simplex noise (used for biomes)

type simplex struct {
	perm, mod12 [512]int32
	cx, cy      float64
}

func newSimplex(r *Random) *simplex {
	p := newPerlin(r) // the same table setup
	s := &simplex{perm: p.perm, cx: p.cx, cy: p.cy}
	for i := range s.mod12 {
		s.mod12[i] = s.perm[i] % 12
	}
	return s
}

const (
	skewing   = 0.36602540378443860 // 0.5 * (sqrt(3) - 1)
	unskewing = 0.21132486540518713 // (3 - sqrt(3)) / 6
)

var (
	gradX = [12]float64{1, -1, 1, -1, 1, -1, 1, -1, 0, 0, 0, 0}
	gradY = [12]float64{1, 1, -1, -1, 0, 0, 0, 0, 1, -1, 1, -1}
)

func contribution(g int32, x, y float64) float64 {
	t := 0.5 - x*x - y*y
	if t < 0 {
		return 0
	}
	t *= t
	return t * t * (gradX[g]*x + gradY[g]*y)
}

func wrap(v float64) int32 {
	if v > 0 {
		return d2i(v)
	}
	return d2i(v) - 1
}

// field adds sx*sy samples (sy per x) to out
func (s *simplex) field(out []float64, ox, oy float64, sx, sy int, scx, scy, amplitude float64) {
	amp := amplitude * 70
	for x := 0; x < sx; x++ {
		xp := (ox+float64(x))*scx + s.cx
		for y := 0; y < sy; y++ {
			yp := (oy+float64(y))*scy + s.cy
			skew := (xp + yp) * skewing
			cx, cy := wrap(xp+skew), wrap(yp+skew)
			un := float64(cx+cy) * unskewing
			dx0, dy0 := xp-(float64(cx)-un), yp-(float64(cy)-un)
			stepX, stepY := int32(0), int32(1)
			if dx0 > dy0 {
				stepX, stepY = 1, 0
			}
			dx1, dy1 := dx0-float64(stepX)+unskewing, dy0-float64(stepY)+unskewing
			dx2, dy2 := dx0-1+2*unskewing, dy0-1+2*unskewing
			hx, hy := cx&255, cy&255
			g0 := s.mod12[hx+s.perm[hy]]
			g1 := s.mod12[hx+stepX+s.perm[hy+stepY]]
			g2 := s.mod12[hx+1+s.perm[hy+1]]
			out[x*sy+y] += (contribution(g0, dx0, dy0) + contribution(g1, dx1, dy1) + contribution(g2, dx2, dy2)) * amp
		}
	}
}

// SimplexOctaves is NoiseGeneratorOctaves2
type SimplexOctaves struct{ gens []*simplex }

func NewSimplexOctaves(r *Random, n int) *SimplexOctaves {
	o := &SimplexOctaves{gens: make([]*simplex, n)}
	for i := range o.gens {
		o.gens[i] = newSimplex(r)
	}
	return o
}

// Field is func_4111_a (persistence 0.5 for func_4112_a)
func (o *SimplexOctaves) Field(out []float64, x, y float64, sx, sy int, scx, scy, lacunarity, persistence float64) []float64 {
	scx /= 1.5
	scy /= 1.5
	n := sx * sy
	if cap(out) < n {
		out = make([]float64, n)
	}
	out = out[:n]
	for i := range out {
		out[i] = 0
	}
	freq, amp := 1.0, 1.0
	for _, g := range o.gens {
		g.field(out, x, y, sx, sy, scx*amp, scy*amp, 0.55/freq)
		amp *= lacunarity
		freq *= persistence
	}
	return out
}
