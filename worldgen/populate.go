// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

// popRand seeds the random for populating chunk (cx, cz), the way Beta does
func popRand(r *Random, seed int64, cx, cz int32) {
	r.SetSeed(seed)
	xs := uint64(r.NextLong()/2*2 + 1)
	zs := uint64(r.NextLong()/2*2 + 1)
	r.SetSeed(int64((uint64(int64(cx))*xs + uint64(int64(cz))*zs) ^ uint64(seed)))
}

// Populate decorates chunk (cx, cz): lakes, dungeons, ores, trees, flowers, springs and snow. Like Beta it works on
// the 16x16 columns from (cx*16+8, cz*16+8), so the chunks east, south and south-east must be generated already.
func (g *Overworld) Populate(w World, cx, cz int32) {
	bx, bz := cx*ChunkW, cz*ChunkW
	biome := g.biomes.At(bx+ChunkW, bz+ChunkW)
	r := g.rand
	popRand(r, g.seed, cx, cz)
	n := func(k int32) int32 { return r.NextIntN(k) }
	at8 := func() (int32, int32) { return bx + n(ChunkW) + 8, bz + n(ChunkW) + 8 }
	if n(4) == 0 {
		x := bx + n(ChunkW) + 8
		y := n(ChunkH)
		z := bz + n(ChunkW) + 8
		genLake(w, r, 9, x, y, z)
	}
	if n(8) == 0 {
		x := bx + n(ChunkW) + 8
		y := n(n(120) + 8)
		z := bz + n(ChunkW) + 8
		if y < WaterLevel || n(10) == 0 {
			genLake(w, r, 11, x, y, z)
		}
	}
	for i := 0; i < 8; i++ {
		x := bx + n(ChunkW) + 8
		y := n(ChunkH)
		z := bz + n(ChunkW) + 8
		genDungeon(w, r, x, y, z)
	}
	for i := 0; i < 10; i++ {
		x, y, z := bx+n(ChunkW), n(ChunkH), bz+n(ChunkW)
		genClay(w, r, x, y, z, 32)
	}
	ore := func(times int, id byte, height func() int32, size int32) {
		for i := 0; i < times; i++ {
			x := bx + n(ChunkW)
			y := height()
			z := bz + n(ChunkW)
			genOre(w, r, id, x, y, z, size)
		}
	}
	ore(20, 3, func() int32 { return n(ChunkH) }, 32)
	ore(10, 13, func() int32 { return n(ChunkH) }, 32)
	ore(20, 16, func() int32 { return n(ChunkH) }, 16)
	ore(20, 15, func() int32 { return n(ChunkH / 2) }, 8)
	ore(2, 14, func() int32 { return n(ChunkH / 4) }, 8)
	ore(8, 73, func() int32 { return n(ChunkH / 8) }, 7)
	ore(1, 56, func() int32 { return n(ChunkH / 8) }, 7)
	ore(1, 21, func() int32 { return n(ChunkH/8) + n(ChunkH/8) }, 6)

	noise := g.tree.At2(float64(bx)*0.5, float64(bz)*0.5)
	base := d2i((noise/8 + r.NextDouble()*4 + 4) / 3)
	trees := int32(0)
	if n(10) == 0 {
		trees++
	}
	switch biome {
	case BiomeForest, BiomeRainforest, BiomeTaiga:
		trees += base + 5
	case BiomeSeasonalForest:
		trees += base + 2
	case BiomeDesert, BiomeTundra, BiomePlains:
		trees -= 20
	}
	for i := int32(0); i < trees; i++ {
		x, z := at8()
		g.tree4biome(w, r, x, w.Height(x, z), z, biome)
	}
	patch := func(count int, f func(x, y, z int32)) {
		for i := 0; i < count; i++ {
			x := bx + n(ChunkW) + 8
			y := n(ChunkH)
			z := bz + n(ChunkW) + 8
			f(x, y, z)
		}
	}
	dandelions := map[Biome]int{BiomeForest: 2, BiomeSeasonalForest: 4, BiomeTaiga: 2, BiomePlains: 3}[biome]
	patch(dandelions, func(x, y, z int32) { genFlowers(w, r, 37, x, y, z) })
	grass := map[Biome]int{BiomeForest: 2, BiomeRainforest: 10, BiomeSeasonalForest: 2, BiomeTaiga: 1, BiomePlains: 10}[biome]
	for i := 0; i < grass; i++ {
		meta := byte(1)
		if biome == BiomeRainforest && n(3) != 0 {
			meta = 2 // fern
		}
		x := bx + n(ChunkW) + 8
		y := n(ChunkH)
		z := bz + n(ChunkW) + 8
		genTallgrass(w, r, meta, x, y, z)
	}
	if biome == BiomeDesert {
		patch(2, func(x, y, z int32) { genDeadbush(w, r, x, y, z) })
	}
	if n(2) == 0 {
		patch(1, func(x, y, z int32) { genFlowers(w, r, 38, x, y, z) })
	}
	if n(4) == 0 {
		patch(1, func(x, y, z int32) { genFlowers(w, r, 39, x, y, z) })
	}
	if n(8) == 0 {
		patch(1, func(x, y, z int32) { genFlowers(w, r, 40, x, y, z) })
	}
	patch(10, func(x, y, z int32) { genCane(w, r, x, y, z) })
	if n(32) == 0 {
		patch(1, func(x, y, z int32) { genPumpkins(w, r, x, y, z) })
	}
	if biome == BiomeDesert {
		patch(10, func(x, y, z int32) { genCacti(w, r, x, y, z) })
	}
	for i := 0; i < 50; i++ {
		x := bx + n(ChunkW) + 8
		y := n(n(120) + 8)
		z := bz + n(ChunkW) + 8
		genLiquid(w, 8, x, y, z, false)
	}
	for i := 0; i < 20; i++ {
		x := bx + n(ChunkW) + 8
		y := n(n(n(112)+8) + 8)
		z := bz + n(ChunkW) + 8
		genLiquid(w, 10, x, y, z, false)
	}
	// snow where it's cold
	for x := bx + 8; x < bx+8+ChunkW; x++ {
		for z := bz + 8; z < bz+8+ChunkW; z++ {
			top := topSolid(w, x, z)
			temp := w.Temperature(x, z) - float64(top-64)/64*0.3
			if temp < 0.5 && top > 0 && top < ChunkH && w.Block(x, top, z) == 0 {
				if below := w.Block(x, top-1, z); below != 79 && isSolid(below) {
					w.SetBlock(x, top, z, 78, 0)
				}
			}
		}
	}
}

// topSolid is findTopSolidBlock: one above the highest solid or liquid block, -1 if none
func topSolid(w World, x, z int32) int32 {
	for y := int32(ChunkH - 1); y > 0; y-- {
		b := w.Block(x, y, z)
		if b == 0 {
			continue
		}
		if m := matOf(b); m.solid() || m.liquid() {
			return y + 1
		}
	}
	return -1
}

func (g *Overworld) tree4biome(w World, r *Random, x, y, z int32, biome Biome) {
	switch biome {
	case BiomeTaiga:
		if r.NextIntN(3) == 0 {
			genTaiga(w, r, x, y, z)
		} else {
			genAltTaiga(w, r, x, y, z)
		}
	case BiomeForest:
		if r.NextIntN(5) == 0 {
			genTree(w, r, x, y, z, true)
		} else if r.NextIntN(3) == 0 {
			genBigTree(w, r, x, y, z)
		} else {
			genTree(w, r, x, y, z, false)
		}
	case BiomeRainforest:
		if r.NextIntN(3) == 0 {
			genBigTree(w, r, x, y, z)
		} else {
			genTree(w, r, x, y, z, false)
		}
	default:
		if r.NextIntN(10) == 0 {
			genBigTree(w, r, x, y, z)
		} else {
			genTree(w, r, x, y, z, false)
		}
	}
}
