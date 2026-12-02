// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

// World is what decorating needs from the world: blocks in world coordinates across the chunks around the one
// being populated (out of bounds reads are air, writes are dropped), and the containers dungeons leave
type World interface {
	Block(x, y, z int32) byte
	SetBlock(x, y, z int32, id, meta byte)
	// Height is Beta's height value of a column: one above the highest block that lets no light through
	Height(x, z int32) int32
	// Temperature of a column (the biome noise's, 0..1)
	Temperature(x, z int32) float64
	// Chest and Spawner record a dungeon's chest (its loot: id, count, damage per slot) and mob spawner
	Chest(x, y, z int32, slots map[int32][3]int16)
	Spawner(x, y, z int32, mob string)
}

// light approximations while generating: a block that sees the sky has full light, nothing else lights it yet
func seesSky(w World, x, y, z int32) bool { return y >= w.Height(x, z) }

func lightRaw(w World, x, y, z int32) int32 {
	if seesSky(w, x, y, z) {
		return 15
	}
	return 0
}

func opaque(id byte) bool { return blockOpacity[id] > 0 }

// ---------------------------------------------------------------- blobs: ores, dirt, gravel, clay

func blob(w World, r *Random, x, y, z, size int32, ok func(id byte) bool, id byte, round bool) {
	angle := r.NextFloat() * piF
	s := float32(size)
	xs := float64(float32(x+8) + mhSin(angle)*s/8)
	xe := float64(float32(x+8) - mhSin(angle)*s/8)
	zs := float64(float32(z+8) + mhCos(angle)*s/8)
	ze := float64(float32(z+8) - mhCos(angle)*s/8)
	ys := float64(y + r.NextIntN(3) + 2)
	ye := float64(y + r.NextIntN(3) + 2)
	for i := int32(0); i <= size; i++ {
		f := float64(i) / float64(size)
		xc, yc, zc := xs+(xe-xs)*f, ys+(ye-ys)*f, zs+(ze-zs)*f
		scale := r.NextDouble() * float64(size) / 16
		rad := float64(mhSin(float32(i)*piF/s)+1)*scale + 1
		x0, x1 := floorD(xc-rad/2), floorD(xc+rad/2)
		y0, y1 := floorD(yc-rad/2), floorD(yc+rad/2)
		z0, z1 := floorD(zc-rad/2), floorD(zc+rad/2)
		for bx := x0; bx <= x1; bx++ {
			dx := (float64(bx) + 0.5 - xc) / (rad / 2)
			if round && dx*dx >= 1 {
				continue
			}
			for by := y0; by <= y1; by++ {
				dy := (float64(by) + 0.5 - yc) / (rad / 2)
				if round && dx*dx+dy*dy >= 1 {
					continue
				}
				for bz := z0; bz <= z1; bz++ {
					dz := (float64(bz) + 0.5 - zc) / (rad / 2)
					if dx*dx+dy*dy+dz*dz < 1 && ok(w.Block(bx, by, bz)) {
						w.SetBlock(bx, by, bz, id, 0)
					}
				}
			}
		}
	}
}

func genOre(w World, r *Random, id byte, x, y, z, size int32) {
	blob(w, r, x, y, z, size, func(b byte) bool { return b == 1 }, id, true)
}

func genClay(w World, r *Random, x, y, z, size int32) {
	if b := w.Block(x, y, z); b != 9 && b != 8 {
		return
	}
	blob(w, r, x, y, z, size, func(b byte) bool { return b == 12 }, 82, false)
}

// genLiquid: a spring where a single block of air or rock in a wall would leak
func genLiquid(w World, id byte, x, y, z int32, nether bool) {
	rock := byte(1)
	if nether {
		rock = 87
	}
	if w.Block(x, y+1, z) != rock || w.Block(x, y-1, z) != rock {
		return
	}
	if b := w.Block(x, y, z); b != 0 && b != rock {
		return
	}
	solid, air := 0, 0
	for _, d := range [][2]int32{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
		switch w.Block(x+d[0], y, z+d[1]) {
		case rock:
			solid++
		case 0:
			air++
		}
	}
	if solid == 3 && air == 1 {
		w.SetBlock(x, y, z, id, 0)
	}
}

// ---------------------------------------------------------------- lakes

func genLake(w World, r *Random, id byte, x, y, z int32) {
	x -= 8
	z -= 8
	for y > 0 && w.Block(x, y, z) == 0 {
		y--
	}
	y -= 4
	var shape [2048]bool
	at := func(a, b, c int32) bool { return shape[(a*16+b)*8+c] }
	blobs := r.NextIntN(4) + 4
	for i := int32(0); i < blobs; i++ {
		rx, ry, rz := r.NextDouble()*6+3, r.NextDouble()*4+2, r.NextDouble()*6+3
		cx := r.NextDouble()*(16-rx-2) + 1 + rx/2
		cy := r.NextDouble()*(8-ry-4) + 2 + ry/2
		cz := r.NextDouble()*(16-rz-2) + 1 + rz/2
		for a := int32(1); a < 15; a++ {
			for b := int32(1); b < 15; b++ {
				for c := int32(1); c < 7; c++ {
					dx, dy, dz := (float64(a)-cx)/(rx/2), (float64(c)-cy)/(ry/2), (float64(b)-cz)/(rz/2)
					if dx*dx+dy*dy+dz*dz < 1 {
						shape[(a*16+b)*8+c] = true
					}
				}
			}
		}
	}
	edge := func(a, b, c int32) bool {
		return !at(a, b, c) && (a < 15 && at(a+1, b, c) || a > 0 && at(a-1, b, c) || b < 15 && at(a, b+1, c) ||
			b > 0 && at(a, b-1, c) || c < 7 && at(a, b, c+1) || c > 0 && at(a, b, c-1))
	}
	for a := int32(0); a < 16; a++ {
		for b := int32(0); b < 16; b++ {
			for c := int32(0); c < 8; c++ {
				if !edge(a, b, c) {
					continue
				}
				bt := w.Block(x+a, y+c, z+b)
				if c >= 4 && isLiquid(bt) {
					return
				}
				if c < 4 && !isSolid(bt) && bt != id {
					return
				}
			}
		}
	}
	for a := int32(0); a < 16; a++ {
		for b := int32(0); b < 16; b++ {
			for c := int32(0); c < 8; c++ {
				if at(a, b, c) {
					if c >= 4 {
						w.SetBlock(x+a, y+c, z+b, 0, 0)
					} else {
						w.SetBlock(x+a, y+c, z+b, id, 0)
					}
				}
			}
		}
	}
	for a := int32(0); a < 16; a++ {
		for b := int32(0); b < 16; b++ {
			for c := int32(4); c < 8; c++ {
				if at(a, b, c) && w.Block(x+a, y+c-1, z+b) == 3 && seesSky(w, x+a, y+c, z+b) {
					w.SetBlock(x+a, y+c-1, z+b, 2, 0)
				}
			}
		}
	}
	if id == 10 || id == 11 {
		for a := int32(0); a < 16; a++ {
			for b := int32(0); b < 16; b++ {
				for c := int32(0); c < 8; c++ {
					if edge(a, b, c) && (c < 4 || r.NextIntN(2) != 0) && isSolid(w.Block(x+a, y+c, z+b)) {
						w.SetBlock(x+a, y+c, z+b, 1, 0)
					}
				}
			}
		}
	}
}

// ---------------------------------------------------------------- dungeons

func genDungeon(w World, r *Random, x, y, z int32) {
	const h = 3
	wx, wz := r.NextIntN(2)+2, r.NextIntN(2)+2
	entries := 0
	for a := x - wx - 1; a <= x+wx+1; a++ {
		for b := y - 1; b <= y+h+1; b++ {
			for c := z - wz - 1; c <= z+wz+1; c++ {
				bt := w.Block(a, b, c)
				if (b == y-1 || b == y+h+1) && !isSolid(bt) {
					return
				}
				wall := a == x-wx-1 || a == x+wx+1 || c == z-wz-1 || c == z+wz+1
				if wall && b == y && bt == 0 && w.Block(a, b+1, c) == 0 {
					entries++
				}
			}
		}
	}
	if entries < 1 || entries > 5 {
		return
	}
	for a := x - wx - 1; a <= x+wx+1; a++ {
		for b := y + h; b >= y-1; b-- {
			for c := z - wz - 1; c <= z+wz+1; c++ {
				inside := a != x-wx-1 && a != x+wx+1 && b != y-1 && b != y+h+1 && c != z-wz-1 && c != z+wz+1
				switch {
				case inside:
					w.SetBlock(a, b, c, 0, 0)
				case b >= 0 && !isSolid(w.Block(a, b-1, c)):
					w.SetBlock(a, b, c, 0, 0)
				case isSolid(w.Block(a, b, c)):
					if b == y-1 && r.NextIntN(4) != 0 {
						w.SetBlock(a, b, c, 48, 0)
					} else {
						w.SetBlock(a, b, c, 4, 0)
					}
				}
			}
		}
	}
	for chest := 0; chest < 2; chest++ {
		for try := 0; try < 3; try++ {
			cx, cz := x+r.NextIntN(wx*2+1)-wx, z+r.NextIntN(wz*2+1)-wz
			if w.Block(cx, y, cz) != 0 {
				continue
			}
			adj := 0
			for _, d := range [][2]int32{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				if isSolid(w.Block(cx+d[0], y, cz+d[1])) {
					adj++
				}
			}
			if adj != 1 {
				continue
			}
			w.SetBlock(cx, y, cz, 54, 0)
			slots := map[int32][3]int16{}
			for i := 0; i < 8; i++ {
				if it := dungeonLoot(r); it[0] != 0 {
					slots[r.NextIntN(27)] = it
				}
			}
			w.Chest(cx, y, cz, slots)
			break
		}
	}
	w.SetBlock(x, y, z, 52, 0)
	w.Spawner(x, y, z, dungeonMob(r))
}

func dungeonLoot(r *Random) [3]int16 {
	n := func() int16 { return int16(r.NextIntN(4) + 1) }
	switch r.NextIntN(11) {
	case 0:
		return [3]int16{329, 1, 0} // saddle
	case 1:
		return [3]int16{265, n(), 0} // iron
	case 2:
		return [3]int16{297, 1, 0} // bread
	case 3:
		return [3]int16{296, n(), 0} // wheat
	case 4:
		return [3]int16{289, n(), 0} // gunpowder
	case 5:
		return [3]int16{287, n(), 0} // string
	case 6:
		return [3]int16{325, 1, 0} // bucket
	case 7:
		if r.NextIntN(100) == 0 {
			return [3]int16{322, 1, 0} // golden apple
		}
	case 8:
		if r.NextIntN(2) == 0 {
			return [3]int16{331, n(), 0} // redstone
		}
	case 9:
		if r.NextIntN(10) == 0 {
			if r.NextIntN(2) == 0 {
				return [3]int16{2256, 1, 0}
			}
			return [3]int16{2257, 1, 0}
		}
	case 10:
		return [3]int16{351, 1, 3} // cocoa beans
	}
	return [3]int16{}
}

func dungeonMob(r *Random) string {
	switch r.NextIntN(4) {
	case 0:
		return "Skeleton"
	case 3:
		return "Spider"
	}
	return "Zombie"
}

// ---------------------------------------------------------------- plants

func plantSurvives(w World, x, y, z int32) bool {
	b := w.Block(x, y-1, z)
	return (lightRaw(w, x, y, z) >= 8 || seesSky(w, x, y, z)) && (b == 60 || b == 3 || b == 2)
}

func mushroomSurvives(w World, x, y, z int32) bool {
	if y < 0 || y >= ChunkH {
		return false
	}
	return lightRaw(w, x, y, z) < 13 && blockOpaqueCube[w.Block(x, y-1, z)]
}

func caneSurvives(w World, x, y, z int32) bool {
	b := w.Block(x, y-1, z)
	if b == 83 {
		return true
	}
	if b != 2 && b != 3 {
		return false
	}
	for _, d := range [][2]int32{{-1, 0}, {1, 0}, {0, 1}, {0, -1}} {
		if a := w.Block(x+d[0], y-1, z+d[1]); a == 8 || a == 9 {
			return true
		}
	}
	return false
}

func cactusSurvives(w World, x, y, z int32) bool {
	for _, d := range [][2]int32{{-1, 0}, {1, 0}, {0, 1}, {0, -1}} {
		if isSolid(w.Block(x+d[0], y, z+d[1])) {
			return false
		}
	}
	b := w.Block(x, y-1, z)
	return b == 81 || b == 12
}

func spread(r *Random, x, y, z, h, v int32) (int32, int32, int32) {
	return x + r.NextIntN(h) - r.NextIntN(h), y + r.NextIntN(v) - r.NextIntN(v), z + r.NextIntN(h) - r.NextIntN(h)
}

func genFlowers(w World, r *Random, id byte, x, y, z int32) {
	mush := id == 39 || id == 40
	for i := 0; i < 64; i++ {
		px, py, pz := spread(r, x, y, z, 8, 4)
		if py < 0 || py >= ChunkH || w.Block(px, py, pz) != 0 {
			continue
		}
		if mush && mushroomSurvives(w, px, py, pz) || !mush && plantSurvives(w, px, py, pz) {
			w.SetBlock(px, py, pz, id, 0)
		}
	}
}

func groundUnderLeaves(w World, x, y, z int32) int32 {
	for y > 0 {
		if b := w.Block(x, y, z); b != 0 && b != 18 {
			break
		}
		y--
	}
	return y
}

func genTallgrass(w World, r *Random, meta byte, x, y, z int32) {
	y = groundUnderLeaves(w, x, y, z)
	for i := 0; i < 128; i++ {
		px, py, pz := spread(r, x, y, z, 8, 4)
		if py >= 0 && py < ChunkH && w.Block(px, py, pz) == 0 && plantSurvives(w, px, py, pz) {
			w.SetBlock(px, py, pz, 31, meta)
		}
	}
}

func genDeadbush(w World, r *Random, x, y, z int32) {
	y = groundUnderLeaves(w, x, y, z)
	for i := 0; i < 4; i++ {
		px, py, pz := spread(r, x, y, z, 8, 4)
		if py < 0 || py >= ChunkH || w.Block(px, py, pz) != 0 || w.Block(px, py-1, pz) != 12 {
			continue
		}
		if seesSky(w, px, py, pz) || lightRaw(w, px, py, pz) >= 8 {
			w.SetBlock(px, py, pz, 32, 0)
		}
	}
}

func genCane(w World, r *Random, x, y, z int32) {
	for i := 0; i < 20; i++ {
		px, pz := x+r.NextIntN(4)-r.NextIntN(4), z+r.NextIntN(4)-r.NextIntN(4)
		if w.Block(px, y, pz) != 0 || !caneSurvives(w, px, y, pz) {
			continue
		}
		h := 2 + r.NextIntN(r.NextIntN(3)+1)
		for k := int32(0); k < h; k++ {
			if w.Block(px, y+k, pz) != 0 || !caneSurvives(w, px, y+k, pz) {
				break
			}
			w.SetBlock(px, y+k, pz, 83, 0)
		}
	}
}

func genPumpkins(w World, r *Random, x, y, z int32) {
	for i := 0; i < 64; i++ {
		px, py, pz := spread(r, x, y, z, 8, 4)
		if py < 0 || py >= ChunkH || w.Block(px, py, pz) != 0 || w.Block(px, py-1, pz) != 2 || caneSurvives(w, px, py, pz) {
			continue
		}
		w.SetBlock(px, py, pz, 86, byte(r.NextIntN(4)))
	}
}

func genCacti(w World, r *Random, x, y, z int32) {
	for i := 0; i < 10; i++ {
		px, py, pz := spread(r, x, y, z, 8, 4)
		if w.Block(px, py, pz) != 0 {
			continue
		}
		h := 1 + r.NextIntN(r.NextIntN(3)+1)
		for k := int32(0); k < h; k++ {
			if cactusSurvives(w, px, py+k, pz) {
				w.SetBlock(px, py+k, pz, 81, 0)
			}
		}
	}
}

// ---------------------------------------------------------------- the nether's fire and glowstone

func genFire(w World, r *Random, x, y, z int32) {
	for i := 0; i < 64; i++ {
		px, py, pz := spread(r, x, y, z, 8, 4)
		if w.Block(px, py, pz) == 0 && w.Block(px, py-1, pz) == 87 {
			w.SetBlock(px, py, pz, 51, 0)
		}
	}
}

func genGlowstone(w World, r *Random, x, y, z int32) {
	if w.Block(x, y, z) != 0 || w.Block(x, y+1, z) != 87 {
		return
	}
	w.SetBlock(x, y, z, 89, 0)
	for i := 0; i < 1500; i++ {
		px, py, pz := x+r.NextIntN(8)-r.NextIntN(8), y-r.NextIntN(12), z+r.NextIntN(8)-r.NextIntN(8)
		if w.Block(px, py, pz) != 0 {
			continue
		}
		n := 0
		for _, d := range [6][3]int32{{-1, 0, 0}, {1, 0, 0}, {0, -1, 0}, {0, 1, 0}, {0, 0, -1}, {0, 0, 1}} {
			if w.Block(px+d[0], py+d[1], pz+d[2]) == 89 {
				n++
			}
		}
		if n == 1 {
			w.SetBlock(px, py, pz, 89, 0)
		}
	}
}
