// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

const (
	ChunkW     = 16
	ChunkH     = 128
	WaterLevel = 64
)

// Chunk is a freshly generated chunk: blocks and metadata in Beta's layout ((x*16+z)*128+y), and the climate
// per column (x*16+z) that populating needs later
type Chunk struct {
	X, Z        int32
	Blocks      [ChunkW * ChunkW * ChunkH]byte
	Meta        [ChunkW * ChunkW * ChunkH / 2]byte
	Biomes      [ChunkW * ChunkW]Biome
	Temperature [ChunkW * ChunkW]float64
	Humidity    [ChunkW * ChunkW]float64
}

func bidx(x, y, z int32) int { return int(x)<<11 | int(z)<<7 | int(y) }

func (c *Chunk) Block(x, y, z int32) byte        { return c.Blocks[bidx(x, y, z)] }
func (c *Chunk) SetBlock(x, y, z int32, id byte) { c.Blocks[bidx(x, y, z)] = id }

func (c *Chunk) MetaAt(x, y, z int32) byte {
	i := bidx(x, y, z)
	if i&1 == 0 {
		return c.Meta[i>>1] & 15
	}
	return c.Meta[i>>1] >> 4
}

func (c *Chunk) SetMeta(x, y, z int32, m byte) {
	i := bidx(x, y, z)
	if i&1 == 0 {
		c.Meta[i>>1] = c.Meta[i>>1]&0xf0 | m&15
	} else {
		c.Meta[i>>1] = c.Meta[i>>1]&0x0f | m<<4
	}
}

// Overworld is ChunkProviderGenerate. Not safe for use from two goroutines at once (it keeps its buffers).
type Overworld struct {
	seed                                                      int64
	rand                                                      *Random
	low, high, selector, sandGravel, stone, cont, depth, tree *Octaves
	biomes                                                    *BiomeSource
	caves                                                     *caveGen

	terrain, lowF, highF, selF, contF, depthF, sand, gravel, stoneF []float64
	biomeBuf                                                        []Biome
	temp, humi, weird                                               []float64
}

func NewOverworld(seed int64) *Overworld {
	r := NewRandom(seed)
	g := &Overworld{seed: seed, rand: r}
	g.low = NewOctaves(r, 16)
	g.high = NewOctaves(r, 16)
	g.selector = NewOctaves(r, 8)
	g.sandGravel = NewOctaves(r, 4)
	g.stone = NewOctaves(r, 4)
	g.cont = NewOctaves(r, 10)
	g.depth = NewOctaves(r, 16)
	g.tree = NewOctaves(r, 8)
	g.biomes = NewBiomeSource(seed)
	g.caves = newCaveGen()
	return g
}

// Biomes is the world's biome source (the same for every generator of this seed)
func (g *Overworld) Biomes() *BiomeSource { return g.biomes }

// Generate makes the terrain of chunk (cx, cz): stone shaped by noise, water, the biome's ground, bedrock and
// caves. Trees, ores and the like come later, from Populate.
func (g *Overworld) Generate(cx, cz int32) *Chunk {
	c := &Chunk{X: cx, Z: cz}
	g.rand.SetSeed(int64(cx)*341873128712 + int64(cz)*132897987541)
	g.biomeBuf, g.temp, g.humi, g.weird = g.biomes.Map(cx*ChunkW, cz*ChunkW, ChunkW, g.biomeBuf, g.temp, g.humi, g.weird)
	copy(c.Biomes[:], g.biomeBuf)
	copy(c.Temperature[:], g.temp)
	copy(c.Humidity[:], g.humi)
	g.generateTerrain(c)
	g.replaceForBiome(c)
	g.caves.generate(c, g.seed)
	return c
}

const (
	noiseX = ChunkW/4 + 1
	noiseY = ChunkH/8 + 1
	noiseZ = ChunkW/4 + 1
)

func (g *Overworld) generateTerrain(c *Chunk) {
	g.terrainNoise(c.X*4, 0, c.Z*4)
	// water up to the sea, ice on top where it's cold; then stone where the noise says so
	for x := int32(0); x < ChunkW; x++ {
		for z := int32(0); z < ChunkW; z++ {
			for y := int32(0); y < WaterLevel; y++ {
				c.SetBlock(x, y, z, 9)
			}
			if c.Temperature[x*ChunkW+z] < 0.5 {
				c.SetBlock(x, WaterLevel-1, z, 79)
			}
		}
	}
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
				if c000 <= 0 && c010 <= 0 && c100 <= 0 && c110 <= 0 && c001 <= 0 && c011 <= 0 && c101 <= 0 && c111 <= 0 {
					continue
				}
				for subY := int32(0); subY < 8; subY++ {
					const hStep = 0.25
					x0, x1 := c000, c010
					stepX0, stepX1 := (c100-c000)*hStep, (c110-c010)*hStep
					for subX := int32(0); subX < 4; subX++ {
						bx, by, bz := subX+sx*4, sy*8+subY, sz*4
						d := x0
						stepZ := (x1 - x0) * hStep
						for subZ := int32(0); subZ < 4; subZ++ {
							if d > 0 {
								c.SetBlock(bx, by, bz, 1)
							}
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

func (g *Overworld) terrainNoise(px, py, pz int32) {
	const hori, vert = 684.412, 684.412
	g.contF = g.cont.Field2(g.contF, px, pz, noiseX, noiseZ, 1.121, 1.121)
	g.depthF = g.depth.Field2(g.depthF, px, pz, noiseX, noiseZ, 200, 200)
	g.selF = g.selector.Field(g.selF, float64(px), float64(py), float64(pz), noiseX, noiseY, noiseZ, hori/80, vert/160, hori/80)
	g.lowF = g.low.Field(g.lowF, float64(px), float64(py), float64(pz), noiseX, noiseY, noiseZ, hori, vert, hori)
	g.highF = g.high.Field(g.highF, float64(px), float64(py), float64(pz), noiseX, noiseY, noiseZ, hori, vert, hori)
	if cap(g.terrain) < noiseX*noiseY*noiseZ {
		g.terrain = make([]float64, noiseX*noiseY*noiseZ)
	}
	g.terrain = g.terrain[:noiseX*noiseY*noiseZ]
	xyz, xz := 0, 0
	const frac = 16 / noiseX
	for ix := 0; ix < noiseX; ix++ {
		sampleX := ix*frac + frac/2
		for iz := 0; iz < noiseZ; iz++ {
			sampleZ := iz*frac + frac/2
			si := sampleX*ChunkW + sampleZ
			temp := g.temp[si]
			humi := 1 - g.humi[si]*temp
			humi *= humi
			humi *= humi
			humi = 1 - humi
			cont := (g.contF[xz] + 256) / 512
			cont *= humi
			if cont > 1 {
				cont = 1
			}
			dn := g.depthF[xz] / 8000
			if dn < 0 {
				dn = -dn * 0.3
			}
			dn = dn*3 - 2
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
				dn /= 8
			}
			if cont < 0 {
				cont = 0
			}
			cont += 0.5
			dn = dn * float64(noiseY) / 16
			elevation := float64(noiseY)/2 + dn*4
			xz++
			div := 12 / cont
			for iy := 0; iy < noiseY; iy++ {
				off := (float64(iy) - elevation) * div
				if off < 0 {
					off *= 4
				}
				lowN, highN := g.lowF[xyz]/512, g.highF[xyz]/512
				sel := (g.selF[xyz]/10 + 1) / 2
				var d float64
				switch {
				case sel < 0:
					d = lowN
				case sel > 1:
					d = highN
				default:
					d = lerp(sel, lowN, highN)
				}
				d -= off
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

func (g *Overworld) replaceForBiome(c *Chunk) {
	const k = 1.0 / 32
	bx, bz := float64(c.X*ChunkW), float64(c.Z*ChunkW)
	g.sand = g.sandGravel.Field(g.sand, bx, bz, 0, 16, 16, 1, k, k, 1)
	g.gravel = g.sandGravel.Field(g.gravel, bx, 109.0134, bz, 16, 1, 16, k, 1, k)
	g.stoneF = g.stone.Field(g.stoneF, bx, bz, 0, 16, 16, 1, k*2, k*2, k*2)
	for x := int32(0); x < ChunkW; x++ {
		for z := int32(0); z < ChunkW; z++ {
			i := x + z*ChunkW // (x and z swapped here on purpose: so is Beta)
			biome := c.Biomes[i]
			sandOn := g.sand[i]+g.rand.NextDouble()*0.2 > 0
			gravelOn := g.gravel[i]+g.rand.NextDouble()*0.2 > 3
			stoneDepth := d2i(g.stoneF[i]/3 + 3 + g.rand.NextDouble()*0.25)
			depth := int32(-1)
			top, filler := biome.TopBlock(), biome.FillerBlock()
			for y := int32(ChunkH - 1); y >= 0; y-- {
				if y <= g.rand.NextIntN(5) {
					c.SetBlock(z, y, x, 7)
					continue
				}
				cur := c.Block(z, y, x)
				if cur == 0 {
					depth = -1
					continue
				}
				if cur != 1 {
					continue
				}
				if depth == -1 {
					if stoneDepth <= 0 {
						top, filler = 0, 1
					} else if y >= WaterLevel-4 && y <= WaterLevel+1 {
						top, filler = biome.TopBlock(), biome.FillerBlock()
						if gravelOn {
							top, filler = 0, 13
						}
						if sandOn {
							top, filler = 12, 12
						}
					}
					if y < WaterLevel && top == 0 {
						top = 9
					}
					depth = stoneDepth
					if y >= WaterLevel-1 {
						c.SetBlock(z, y, x, top)
					} else {
						c.SetBlock(z, y, x, filler)
					}
				} else if depth > 0 {
					depth--
					c.SetBlock(z, y, x, filler)
					if depth == 0 && filler == 12 {
						depth = g.rand.NextIntN(4)
						filler = 24
					}
				}
			}
		}
	}
}
