// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

import "math"

const (
	netherLava      = 32
	netherBiomeLava = 64 // (a copy-paste slip in Beta: the soul sand and gravel band is around y 64)
)

// Nether is ChunkProviderHell
type Nether struct {
	seed                                                int64
	rand                                                *Random
	low, high, selector, sandGravel, stone, cont, depth *Octaves
	caves                                               *caveGen

	terrain, lowF, highF, selF, contF, depthF, sand, gravel, stoneF []float64
}

func NewNether(seed int64) *Nether {
	r := NewRandom(seed)
	g := &Nether{seed: seed, rand: r}
	g.low = NewOctaves(r, 16)
	g.high = NewOctaves(r, 16)
	g.selector = NewOctaves(r, 8)
	g.sandGravel = NewOctaves(r, 4)
	g.stone = NewOctaves(r, 4)
	g.cont = NewOctaves(r, 10)
	g.depth = NewOctaves(r, 16)
	g.caves = &caveGen{rand: NewRandom(0), nether: true}
	return g
}

func (g *Nether) Generate(cx, cz int32) *Chunk {
	c := &Chunk{X: cx, Z: cz}
	for i := range c.Biomes {
		c.Biomes[i], c.Temperature[i], c.Humidity[i] = BiomeHell, 1, 0
	}
	g.rand.SetSeed(int64(cx)*341873128712 + int64(cz)*132897987541)
	g.generateTerrain(c)
	g.replace(c)
	g.caves.generate(c, g.seed)
	return c
}

func (g *Nether) generateTerrain(c *Chunk) {
	g.terrainNoise(c.X*4, 0, c.Z*4)
	f := g.terrain
	at := func(x, z, y int32) float64 { return f[(x*noiseZ+z)*noiseY+y] }
	for sx := int32(0); sx < 4; sx++ {
		for sz := int32(0); sz < 4; sz++ {
			for sy := int32(0); sy < 16; sy++ {
				const vStep = 0.125
				c000, c010, c100, c110 := at(sx, sz, sy), at(sx, sz+1, sy), at(sx+1, sz, sy), at(sx+1, sz+1, sy)
				c001 := (at(sx, sz, sy+1) - c000) * vStep
				c011 := (at(sx, sz+1, sy+1) - c010) * vStep
				c101 := (at(sx+1, sz, sy+1) - c100) * vStep
				c111 := (at(sx+1, sz+1, sy+1) - c110) * vStep
				for subY := int32(0); subY < 8; subY++ {
					const hStep = 0.25
					x0, x1 := c000, c010
					stepX0, stepX1 := (c100-c000)*hStep, (c110-c010)*hStep
					for subX := int32(0); subX < 4; subX++ {
						bx, by, bz := subX+sx*4, sy*8+subY, sz*4
						d := x0
						stepZ := (x1 - x0) * hStep
						for subZ := int32(0); subZ < 4; subZ++ {
							id := byte(0)
							if by < netherLava {
								id = 11
							}
							if d > 0 {
								id = 87
							}
							c.SetBlock(bx, by, bz, id)
							bz++
							d += stepZ
						}
						x0 += stepX0
						x1 += stepX1
					}
					c000 += c001
					c010 += c011
					c100 += c101
					c110 += c111
				}
			}
		}
	}
}

func (g *Nether) terrainNoise(px, py, pz int32) {
	const hori, vert = 684.412, 2053.236
	x, y, z := float64(px), float64(py), float64(pz)
	g.contF = g.cont.Field(g.contF, x, y, z, noiseX, 1, noiseZ, 1, 0, 1)
	g.depthF = g.depth.Field(g.depthF, x, y, z, noiseX, 1, noiseZ, 100, 0, 100)
	g.selF = g.selector.Field(g.selF, x, y, z, noiseX, noiseY, noiseZ, hori/80, vert/60, hori/80)
	g.lowF = g.low.Field(g.lowF, x, y, z, noiseX, noiseY, noiseZ, hori, vert, hori)
	g.highF = g.high.Field(g.highF, x, y, z, noiseX, noiseY, noiseZ, hori, vert, hori)
	if cap(g.terrain) < noiseX*noiseY*noiseZ {
		g.terrain = make([]float64, noiseX*noiseY*noiseZ)
	}
	g.terrain = g.terrain[:noiseX*noiseY*noiseZ]
	var offs [noiseY]float64
	for iy := 0; iy < noiseY; iy++ {
		offs[iy] = math.Cos(float64(iy)*math.Pi*6/float64(noiseY)) * 2
		d := float64(iy)
		if d > float64(noiseY/2) {
			d = float64(noiseY - 1 - iy)
		}
		if d < 4 {
			d = 4 - d
			offs[iy] -= d * d * d * 10
		}
	}
	xyz, xz := 0, 0
	for ix := 0; ix < noiseX; ix++ {
		for iz := 0; iz < noiseZ; iz++ {
			cont := (g.contF[xz] + 256) / 512
			if cont > 1 {
				cont = 1
			}
			dn := g.depthF[xz] / 8000
			if dn < 0 {
				dn = -dn
			}
			dn = dn*3 - 3
			if dn < 0 {
				dn /= 2
				if dn < -1 {
					dn = -1
				}
				dn /= 1.4
				dn /= 2
				cont = 0
			} else {
				if dn > 1 {
					dn = 1
				}
				dn /= 6
			}
			cont += 0.5
			_ = cont
			xz++
			for iy := 0; iy < noiseY; iy++ {
				lowN, highN := g.lowF[xyz]/512, g.highF[xyz]/512
				sel := (g.selF[xyz]/10 + 1) / 2
				var d float64
				switch {
				case sel < 0:
					d = lowN
				case sel > 1:
					d = highN
				default:
					d = lowN + (highN-lowN)*sel
				}
				d -= offs[iy]
				if iy > noiseY-4 {
					fade := float64(float32(iy-(noiseY-4)) / 3)
					d = d*(1-fade) + -10*fade
				}
				g.terrain[xyz] = d
				xyz++
			}
		}
	}
}

func (g *Nether) replace(c *Chunk) {
	const k = 1.0 / 32
	bx, bz := float64(c.X*ChunkW), float64(c.Z*ChunkW)
	g.sand = g.sandGravel.Field(g.sand, bx, bz, 0, 16, 16, 1, k, k, 1)
	g.gravel = g.sandGravel.Field(g.gravel, bx, 109.0134, bz, 16, 1, 16, k, 1, k)
	g.stoneF = g.stone.Field(g.stoneF, bx, bz, 0, 16, 16, 1, k*2, k*2, k*2)
	for x := int32(0); x < ChunkW; x++ {
		for z := int32(0); z < ChunkW; z++ {
			i := x + z*ChunkW
			sandOn := g.sand[i]+g.rand.NextDouble()*0.2 > 0
			gravelOn := g.gravel[i]+g.rand.NextDouble()*0.2 > 3
			stoneDepth := d2i(g.stoneF[i]/3 + 3 + g.rand.NextDouble()*0.25)
			depth := int32(-1)
			top, filler := byte(87), byte(87)
			for y := int32(ChunkH - 1); y >= 0; y-- {
				if y >= ChunkH-1-g.rand.NextIntN(5) || y <= g.rand.NextIntN(5) {
					c.SetBlock(z, y, x, 7)
					continue
				}
				cur := c.Block(z, y, x)
				if cur == 0 {
					depth = -1
					continue
				}
				if cur != 87 {
					continue
				}
				if depth == -1 {
					if stoneDepth <= 0 {
						top, filler = 0, 87
					} else if y >= netherBiomeLava-4 && y <= netherBiomeLava+1 {
						top, filler = 87, 87
						if gravelOn {
							top, filler = 13, 87
						}
						if sandOn {
							top, filler = 88, 88
						}
					}
					if y < netherBiomeLava && top == 0 {
						top = 11
					}
					depth = stoneDepth
					if y >= netherBiomeLava-1 {
						c.SetBlock(z, y, x, top)
					} else {
						c.SetBlock(z, y, x, filler)
					}
				} else if depth > 0 {
					depth--
					c.SetBlock(z, y, x, filler)
				}
			}
		}
	}
}

// Populate decorates nether chunk (cx, cz): lava springs, fire, glowstone and mushrooms
func (g *Nether) Populate(w World, cx, cz int32) {
	bx, bz := cx*ChunkW, cz*ChunkW
	r := g.rand
	popRand(r, g.seed, cx, cz)
	n := func(k int32) int32 { return r.NextIntN(k) }
	pos := func(height func() int32) (int32, int32, int32) {
		x := bx + n(ChunkW) + 8
		y := height()
		z := bz + n(ChunkW) + 8
		return x, y, z
	}
	low := func() int32 { return n(ChunkH-8) + 4 }
	any := func() int32 { return n(ChunkH) }
	for i := 0; i < 8; i++ {
		x, y, z := pos(low)
		genLiquid(w, 10, x, y, z, true)
	}
	fires := n(n(10)+1) + 1
	for i := int32(0); i < fires; i++ {
		x, y, z := pos(low)
		genFire(w, r, x, y, z)
	}
	glows := n(n(10) + 1)
	for i := int32(0); i < glows; i++ {
		x, y, z := pos(low)
		genGlowstone(w, r, x, y, z)
	}
	for i := 0; i < 10; i++ {
		x, y, z := pos(any)
		genGlowstone(w, r, x, y, z)
	}
	if n(1) == 0 {
		x, y, z := pos(any)
		genFlowers(w, r, 39, x, y, z)
	}
	if n(1) == 0 {
		x, y, z := pos(any)
		genFlowers(w, r, 40, x, y, z)
	}
}
