// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

import "math"

const carveExtent = 8 // chunks around a chunk whose caves may reach into it

// caveGen is MapGenCaves (and MapGenCavesHell for the nether)
type caveGen struct {
	rand   *Random
	nether bool
}

func newCaveGen() *caveGen { return &caveGen{rand: NewRandom(0)} }

const piF = float32(math.Pi)

func (g *caveGen) generate(c *Chunk, seed int64) {
	g.rand.SetSeed(seed)
	xo := uint64(g.rand.NextLong()/2*2 + 1)
	zo := uint64(g.rand.NextLong()/2*2 + 1)
	for cx := c.X - carveExtent; cx <= c.X+carveExtent; cx++ {
		for cz := c.Z - carveExtent; cz <= c.Z+carveExtent; cz++ {
			g.rand.SetSeed(int64((uint64(int64(cx))*xo + uint64(int64(cz))*zo) ^ uint64(seed)))
			g.caves(c, cx, cz)
		}
	}
}

func (g *caveGen) caves(c *Chunk, ox, oz int32) {
	r := g.rand
	max1, max2 := int32(40), int32(15)
	if g.nether {
		max1, max2 = 10, 5
	}
	n := r.NextIntN(r.NextIntN(r.NextIntN(max1)+1) + 1)
	if r.NextIntN(max2) != 0 {
		n = 0
	}
	for i := int32(0); i < n; i++ {
		x := float64(ox*ChunkW + r.NextIntN(ChunkW))
		var y float64
		if g.nether {
			y = float64(r.NextIntN(128))
		} else {
			y = float64(r.NextIntN(r.NextIntN(120) + 8))
		}
		z := float64(oz*ChunkW + r.NextIntN(ChunkW))
		nodes := int32(1)
		if r.NextIntN(4) == 0 {
			g.carve(c, x, y, z, 1+r.NextFloat()*6, 0, 0, -1, -1, 0.5)
			nodes += r.NextIntN(4)
		}
		for j := int32(0); j < nodes; j++ {
			yaw := r.NextFloat() * piF * 2
			pitch := (r.NextFloat() - 0.5) * 2 / 8
			radius := r.NextFloat()*2 + r.NextFloat()
			if g.nether {
				radius *= 2
			}
			g.carve(c, x, y, z, radius, yaw, pitch, 0, 0, 1)
		}
	}
}

func (g *caveGen) carve(c *Chunk, x, y, z float64, radius, yaw, pitch float32, step, length int32, vScale float64) {
	bx0, bz0 := c.X*ChunkW, c.Z*ChunkW
	cxc, czc := float64(bx0)+ChunkW*0.5, float64(bz0)+ChunkW*0.5
	var pitchVel, yawVel float32
	r2 := NewRandom(g.rand.NextLong())
	if length <= 0 {
		maxLen := int32(carveExtent*ChunkW - ChunkW)
		length = maxLen - r2.NextIntN(maxLen/4)
	}
	branch := false
	if step == -1 {
		step = length / 2
		branch = true
	}
	branchPoint := r2.NextIntN(length/2) + length/4
	steep := r2.NextIntN(6) == 0
	for ; step < length; step++ {
		rXZ := 1.5 + float64(mhSin(float32(step)*piF/float32(length))*radius*1)
		rY := rXZ * vScale
		pc, ps := mhCos(pitch), mhSin(pitch)
		x += float64(mhCos(yaw) * pc)
		y += float64(ps)
		z += float64(mhSin(yaw) * pc)
		if steep {
			pitch *= 0.92
		} else {
			pitch *= 0.7
		}
		pitch += yawVel * 0.1
		yaw += pitchVel * 0.1
		yawVel *= 0.9
		pitchVel *= 12.0 / 16
		yawVel += (r2.NextFloat() - r2.NextFloat()) * r2.NextFloat() * 2
		pitchVel += (r2.NextFloat() - r2.NextFloat()) * r2.NextFloat() * 4
		if !branch && step == branchPoint && radius > 1 {
			g.carve(c, x, y, z, r2.NextFloat()*0.5+0.5, yaw-piF*0.5, pitch/3, step, length, 1)
			g.carve(c, x, y, z, r2.NextFloat()*0.5+0.5, yaw+piF*0.5, pitch/3, step, length, 1)
			return
		}
		if !branch && r2.NextIntN(4) == 0 {
			continue
		}
		dx, dz := x-cxc, z-czc
		dist := float64(length - step)
		limit := float64(radius + 2 + ChunkW)
		if dx*dx+dz*dz-dist*dist > limit*limit {
			return
		}
		if x < cxc-ChunkW-rXZ*2 || z < czc-ChunkW-rXZ*2 || x > cxc+ChunkW+rXZ*2 || z > czc+ChunkW+rXZ*2 {
			continue
		}
		xMin, xMax := max(floorD(x-rXZ)-bx0-1, 0), min(floorD(x+rXZ)-bx0+1, ChunkW)
		yMin, yMax := max(floorD(y-rY)-1, 1), min(floorD(y+rY)+1, 120)
		zMin, zMax := max(floorD(z-rXZ)-bz0-1, 0), min(floorD(z+rXZ)-bz0+1, ChunkW)
		fluid := false
		for bx := xMin; !fluid && bx < xMax; bx++ {
			for bz := zMin; !fluid && bz < zMax; bz++ {
				for by := yMax + 1; !fluid && by >= yMin-1; by-- {
					if by < 0 || by >= ChunkH {
						continue
					}
					b := c.Block(bx, by, bz)
					if !g.nether && (b == 8 || b == 9) || g.nether && (b == 10 || b == 11) {
						fluid = true
					}
					if by != yMin-1 && bx != xMin && bx != xMax-1 && bz != zMin && bz != zMax-1 {
						by = yMin
					}
				}
			}
		}
		if fluid {
			continue
		}
		for bx := xMin; bx < xMax; bx++ {
			ddx := (float64(bx+bx0) + 0.5 - x) / rXZ
			dx2 := ddx * ddx
			if dx2 >= 1 {
				continue
			}
			for bz := zMin; bz < zMax; bz++ {
				ddz := (float64(bz+bz0) + 0.5 - z) / rXZ
				if dx2+ddz*ddz >= 1 {
					continue
				}
				grass := false
				for by := yMax - 1; by >= yMin; by-- {
					ddy := (float64(by) + 0.5 - y) / rY
					if !(ddy > -0.7 && dx2+ddy*ddy+ddz*ddz < 1) {
						continue
					}
					b := c.Block(bx, by+1, bz)
					if g.nether && (b == 87 || b == 3 || b == 2) {
						c.SetBlock(bx, by+1, bz, 0)
						continue
					}
					if b == 2 {
						grass = true
					}
					if b != 1 && b != 3 && b != 2 {
						continue
					}
					if by < 10 {
						c.SetBlock(bx, by+1, bz, 10)
						continue
					}
					c.SetBlock(bx, by+1, bz, 0)
					if grass && c.Block(bx, by, bz) == 3 {
						c.SetBlock(bx, by, bz, 2)
					}
				}
			}
		}
		if branch {
			break
		}
	}
}
