// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

import "math"

const (
	woodOak    = 0
	woodSpruce = 1
	woodBirch  = 2
)

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// clearForTree: the space a tree needs is air or leaves
func clearForTree(w World, x, y, z, rad int32) bool {
	for a := x - rad; a <= x+rad; a++ {
		for c := z - rad; c <= z+rad; c++ {
			if y < 0 || y >= ChunkH {
				return false
			}
			if b := w.Block(a, y, c); b != 0 && b != 18 {
				return false
			}
		}
	}
	return true
}

func soilForTree(w World, x, y, z, height int32) bool {
	s := w.Block(x, y-1, z)
	return (s == 2 || s == 3) && y < ChunkH-height-1
}

// genTree is WorldGenTrees (and WorldGenForest for birch)
func genTree(w World, r *Random, x, y, z int32, birch bool) bool {
	h := r.NextIntN(3) + 4
	wood := byte(woodOak)
	if birch {
		h++
		wood = woodBirch
	}
	if y < 1 || y+h+1 > ChunkH {
		return false
	}
	for cy := y; cy <= y+1+h; cy++ {
		rad := int32(1)
		if cy == y {
			rad = 0
		}
		if cy >= y+1+h-2 {
			rad = 2
		}
		if !clearForTree(w, x, cy, z, rad) {
			return false
		}
	}
	if !soilForTree(w, x, y, z, h) {
		return false
	}
	w.SetBlock(x, y-1, z, 3, 0)
	for ly := y - 3 + h; ly <= y+h; ly++ {
		base := ly - (y + h)
		width := 1 - base/2
		for lx := x - width; lx <= x+width; lx++ {
			for lz := z - width; lz <= z+width; lz++ {
				if (abs32(lx-x) != width || abs32(lz-z) != width || r.NextIntN(2) != 0 && base != 0) && !opaque(w.Block(lx, ly, lz)) {
					w.SetBlock(lx, ly, lz, 18, wood)
				}
			}
		}
	}
	for k := int32(0); k < h; k++ {
		if b := w.Block(x, y+k, z); b == 0 || b == 18 {
			w.SetBlock(x, y+k, z, 17, wood)
		}
	}
	return true
}

// genTaiga is WorldGenTaiga2: the bushy spruce
func genTaiga(w World, r *Random, x, y, z int32) bool {
	h := r.NextIntN(5) + 7
	trunk := h - r.NextIntN(2) - 3
	leaves := h - trunk
	maxRad := 1 + r.NextIntN(leaves+1)
	if y < 1 || y+h+1 > ChunkH {
		return false
	}
	for cy := y; cy <= y+1+h; cy++ {
		rad := maxRad
		if cy-y < trunk {
			rad = 0
		}
		if !clearForTree(w, x, cy, z, rad) {
			return false
		}
	}
	if !soilForTree(w, x, y, z, h) {
		return false
	}
	w.SetBlock(x, y-1, z, 3, 0)
	rad := int32(0)
	for ly := y + h; ly >= y+trunk; ly-- {
		for lx := x - rad; lx <= x+rad; lx++ {
			for lz := z - rad; lz <= z+rad; lz++ {
				if (abs32(lx-x) != rad || abs32(lz-z) != rad || rad <= 0) && !opaque(w.Block(lx, ly, lz)) {
					w.SetBlock(lx, ly, lz, 18, woodSpruce)
				}
			}
		}
		if rad >= 1 && ly == y+trunk+1 {
			rad--
		} else if rad < maxRad {
			rad++
		}
	}
	for k := int32(0); k < h-1; k++ {
		if b := w.Block(x, y+k, z); b == 0 || b == 18 {
			w.SetBlock(x, y+k, z, 17, woodSpruce)
		}
	}
	return true
}

// genAltTaiga is WorldGenTaiga1: the tall thin spruce
func genAltTaiga(w World, r *Random, x, y, z int32) bool {
	h := r.NextIntN(4) + 6
	trunk := 1 + r.NextIntN(2)
	leaves := h - trunk
	maxRad := 2 + r.NextIntN(2)
	if y < 1 || y+h+1 > ChunkH {
		return false
	}
	for cy := y; cy <= y+1+h; cy++ {
		rad := maxRad
		if cy-y < trunk {
			rad = 0
		}
		if !clearForTree(w, x, cy, z, rad) {
			return false
		}
	}
	if !soilForTree(w, x, y, z, h) {
		return false
	}
	w.SetBlock(x, y-1, z, 3, 0)
	rad := r.NextIntN(2)
	threshold, sw := int32(1), int32(0)
	for layer := int32(0); layer <= leaves; layer++ {
		ly := y + h - layer
		for lx := x - rad; lx <= x+rad; lx++ {
			for lz := z - rad; lz <= z+rad; lz++ {
				if (abs32(lx-x) != rad || abs32(lz-z) != rad || rad <= 0) && !opaque(w.Block(lx, ly, lz)) {
					w.SetBlock(lx, ly, lz, 18, woodSpruce)
				}
			}
		}
		if rad >= threshold {
			rad = sw
			sw = 1
			threshold++
			if threshold > maxRad {
				threshold = maxRad
			}
		} else {
			rad++
		}
	}
	off := r.NextIntN(3)
	for k := int32(0); k < h-off; k++ {
		if b := w.Block(x, y+k, z); b == 0 || b == 18 {
			w.SetBlock(x, y+k, z, 17, woodSpruce)
		}
	}
	return true
}

// ---------------------------------------------------------------- the big oak (WorldGenBigTree)

type bigBranch struct {
	pos    [3]int32
	trunkY int32
}

type bigTree struct {
	w                        World
	rand                     *Random
	base                     [3]int32
	totalHeight, height      int32
	maxHeight, thickness     int32
	branchLength, trunkShape float64
	branches                 []bigBranch
}

const (
	bigHeightFactor = 0.618
	bigTrunkSlope   = 0.381
	bigDensity      = 1
)

// the two other axes, for an axis (x, y, z)
var branchOrient = [6]int{2, 0, 0, 1, 2, 1}

func genBigTree(w World, r *Random, x, y, z int32) bool {
	t := &bigTree{w: w, rand: NewRandom(0), maxHeight: d2i(1.0 * 12), thickness: 5, branchLength: 1, trunkShape: 1}
	t.rand.SetSeed(r.NextLong())
	t.base = [3]int32{x, y, z}
	t.totalHeight = 5 + t.rand.NextIntN(t.maxHeight)
	if !t.valid() {
		return false
	}
	t.branchPositions()
	for _, b := range t.branches {
		t.leavesAround(b.pos)
	}
	t.line(t.base, [3]int32{t.base[0], t.base[1] + t.height, t.base[2]}, 17)
	for _, b := range t.branches {
		from := t.base
		from[1] = b.trunkY
		if float64(from[1]-t.base[1]) >= float64(t.totalHeight)*0.2 {
			t.line(from, b.pos, 17)
		}
	}
	return true
}

func (t *bigTree) branchPositions() {
	t.height = d2i(float64(t.totalHeight) * bigHeightFactor)
	if t.height >= t.totalHeight {
		t.height = t.totalHeight - 1
	}
	perLayer := d2i(1.382 + math.Pow(t.trunkShape*float64(t.totalHeight)/13, 2))
	if perLayer < 1 {
		perLayer = 1
	}
	cy := t.base[1] + t.totalHeight - t.thickness
	trunkTop := t.base[1] + t.height
	layer := cy - t.base[1]
	t.branches = append(t.branches[:0], bigBranch{[3]int32{t.base[0], cy, t.base[2]}, trunkTop})
	cy--
	for ; layer >= 0; layer-- {
		rad := t.canopyRadius(layer)
		if rad >= 0 {
			for i := int32(0); i < perLayer; i++ {
				dist := t.branchLength * float64(rad) * (float64(t.rand.NextFloat()) + 0.328)
				angle := float64(t.rand.NextFloat()) * 2 * 3.14159
				bx := floorD(dist*math.Sin(angle) + float64(t.base[0]) + 0.5)
				bz := floorD(dist*math.Cos(angle) + float64(t.base[2]) + 0.5)
				from := [3]int32{bx, cy, bz}
				if t.clearPath(from, [3]int32{bx, cy + t.thickness, bz}) != -1 {
					continue
				}
				conn := t.base
				hd := math.Sqrt(math.Pow(float64(abs32(t.base[0]-from[0])), 2) + math.Pow(float64(abs32(t.base[2]-from[2])), 2))
				drop := hd * bigTrunkSlope
				if float64(from[1])-drop > float64(trunkTop) {
					conn[1] = trunkTop
				} else {
					conn[1] = d2i(float64(from[1]) - drop)
				}
				if t.clearPath(conn, from) == -1 {
					t.branches = append(t.branches, bigBranch{from, conn[1]})
				}
			}
		}
		cy--
	}
}

func (t *bigTree) canopyRadius(y int32) float32 {
	if float64(y) < float64(float32(t.totalHeight)*0.3) {
		return -1.618
	}
	half := float32(t.totalHeight) / 2
	d := float32(t.totalHeight)/2 - float32(y)
	var r float32
	switch {
	case d == 0:
		r = half
	case float32(math.Abs(float64(d))) >= half:
		r = 0
	default:
		r = float32(math.Sqrt(math.Pow(math.Abs(float64(half)), 2) - math.Pow(math.Abs(float64(d)), 2)))
	}
	return r * 0.5
}

func (t *bigTree) layerRadius(i int32) float32 {
	if i < 0 || i >= t.thickness {
		return -1
	}
	if i == 0 || i == t.thickness-1 {
		return 2
	}
	return 3
}

func (t *bigTree) leavesAround(p [3]int32) {
	for y := p[1]; y < p[1]+t.thickness; y++ {
		t.circle([3]int32{p[0], y, p[2]}, t.layerRadius(y-p[1]), 1, 18)
	}
}

func (t *bigTree) circle(c [3]int32, radius float32, axis int, id byte) {
	ir := d2i(float64(radius) + 0.618)
	u, v := branchOrient[axis], branchOrient[axis+3]
	var p [3]int32
	p[axis] = c[axis]
	for du := -ir; du <= ir; du++ {
		p[u] = c[u] + du
		for dv := -ir; dv <= ir; dv++ {
			if math.Sqrt(math.Pow(float64(abs32(du))+0.5, 2)+math.Pow(float64(abs32(dv))+0.5, 2)) > float64(radius) {
				continue
			}
			p[v] = c[v] + dv
			if b := t.w.Block(p[0], p[1], p[2]); b == 0 || b == 18 {
				t.w.SetBlock(p[0], p[1], p[2], id, 0)
			}
		}
	}
}

func dominant(d [3]int32) int {
	a := 0
	for i := 1; i < 3; i++ {
		if abs32(d[i]) > abs32(d[a]) {
			a = i
		}
	}
	return a
}

func (t *bigTree) line(from, to [3]int32, id byte) {
	d := [3]int32{to[0] - from[0], to[1] - from[1], to[2] - from[2]}
	a := dominant(d)
	if d[a] == 0 {
		return
	}
	sa, sb := branchOrient[a], branchOrient[a+3]
	step := int32(-1)
	if d[a] > 0 {
		step = 1
	}
	ra, rb := float64(d[sa])/float64(d[a]), float64(d[sb])/float64(d[a])
	var p [3]int32
	for i := int32(0); i != d[a]+step; i += step {
		p[a] = floorD(float64(from[a]+i) + 0.5)
		p[sa] = floorD(float64(from[sa]) + float64(i)*ra + 0.5)
		p[sb] = floorD(float64(from[sb]) + float64(i)*rb + 0.5)
		t.w.SetBlock(p[0], p[1], p[2], id, 0)
	}
}

// clearPath: -1 if the line from..to is air and leaves, otherwise how far it gets
func (t *bigTree) clearPath(from, to [3]int32) int32 {
	d := [3]int32{to[0] - from[0], to[1] - from[1], to[2] - from[2]}
	a := dominant(d)
	if d[a] == 0 {
		return -1
	}
	sa, sb := branchOrient[a], branchOrient[a+3]
	step := int32(-1)
	if d[a] > 0 {
		step = 1
	}
	ra, rb := float64(d[sa])/float64(d[a]), float64(d[sb])/float64(d[a])
	var p [3]int32
	i, total := int32(0), d[a]+step
	for ; i != total; i += step {
		p[a] = from[a] + i
		p[sa] = floorD(float64(from[sa]) + float64(i)*ra)
		p[sb] = floorD(float64(from[sb]) + float64(i)*rb)
		if b := t.w.Block(p[0], p[1], p[2]); b != 0 && b != 18 {
			break
		}
	}
	if i == total {
		return -1
	}
	return abs32(i)
}

func (t *bigTree) valid() bool {
	if s := t.w.Block(t.base[0], t.base[1]-1, t.base[2]); s != 2 && s != 3 {
		return false
	}
	n := t.clearPath(t.base, [3]int32{t.base[0], t.base[1] + t.totalHeight - 1, t.base[2]})
	if n == -1 {
		return true
	}
	if n < 6 {
		return false
	}
	t.totalHeight = n
	return true
}
