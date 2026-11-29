package level

// This code is AI-generated for experimental world gen purposes
// Floating islands in the style of the Beta-era sky dimension (ChunkProviderSky): the overworld's 3D density noise
// without sea level or height falloff, pushed down by a constant and faded to air at the top and bottom of the
// world, then capped with grass over dirt. Re-implemented from the algorithm; the noise is seeded with Go's
// math/rand, so a seed does not give the same islands as vanilla.

import (
	"math"
	"math/rand"
	"sync"
)

type perlin struct {
	p          [512]int
	ox, oy, oz float64
}

func newPerlin(r *rand.Rand) *perlin {
	n := &perlin{ox: r.Float64() * 256, oy: r.Float64() * 256, oz: r.Float64() * 256}
	for i := range 256 {
		n.p[i] = i
	}
	for i := range 256 {
		j := i + r.Intn(256-i)
		n.p[i], n.p[j] = n.p[j], n.p[i]
		n.p[i+256] = n.p[i]
	}
	return n
}

func perlinGrad(h int, x, y, z float64) float64 {
	h &= 15
	u, v := y, z
	if h < 8 {
		u = x
	}
	if h < 4 {
		v = y
	} else if h == 12 || h == 14 {
		v = x
	}
	if h&1 != 0 {
		u = -u
	}
	if h&2 != 0 {
		v = -v
	}
	return u + v
}

func fade(t float64) float64 { return t * t * t * (t*(t*6-15) + 10) }

func (n *perlin) noise(x, y, z float64) float64 {
	x, y, z = x+n.ox, y+n.oy, z+n.oz
	fx, fy, fz := math.Floor(x), math.Floor(y), math.Floor(z)
	X, Y, Z := int(fx)&255, int(fy)&255, int(fz)&255
	x, y, z = x-fx, y-fy, z-fz
	u, v, w := fade(x), fade(y), fade(z)
	p := &n.p
	a, b := p[X]+Y, p[X+1]+Y
	aa, ab, ba, bb := p[a]+Z, p[a+1]+Z, p[b]+Z, p[b+1]+Z
	return lerp(
		lerp(lerp(perlinGrad(p[aa], x, y, z), perlinGrad(p[ba], x-1, y, z), u),
			lerp(perlinGrad(p[ab], x, y-1, z), perlinGrad(p[bb], x-1, y-1, z), u), v),
		lerp(lerp(perlinGrad(p[aa+1], x, y, z-1), perlinGrad(p[ba+1], x-1, y, z-1), u),
			lerp(perlinGrad(p[ab+1], x, y-1, z-1), perlinGrad(p[bb+1], x-1, y-1, z-1), u), v),
		w)
}

// octaves sums perlin layers like NoiseGeneratorOctaves: each layer has half the frequency and twice the amplitude
// of the one before, so n layers range up to about ±2^n.
type octaves []*perlin

func newOctaves(r *rand.Rand, n int) octaves {
	o := make(octaves, n)
	for i := range o {
		o[i] = newPerlin(r)
	}
	return o
}

func (o octaves) sample(x, y, z float64) float64 {
	sum, d := 0.0, 1.0
	for _, p := range o {
		sum += p.noise(x*d, y*d, z*d) / d
		d /= 2
	}
	return sum
}

type skyNoise struct {
	low, high, sel, depth octaves
}

var (
	skyNoiseMu    sync.Mutex
	skyNoiseCache = map[int64]*skyNoise{}
)

func skyNoiseFor(seed int64) *skyNoise {
	skyNoiseMu.Lock()
	defer skyNoiseMu.Unlock()
	if n := skyNoiseCache[seed]; n != nil {
		return n
	}
	r := rand.New(rand.NewSource(seed))
	n := &skyNoise{low: newOctaves(r, 16), high: newOctaves(r, 16), sel: newOctaves(r, 8), depth: newOctaves(r, 4)}
	skyNoiseCache[seed] = n
	return n
}

const (
	skyCellXZ  = 8                          // blocks per density cell horizontally
	skyCellY   = 4                          // blocks per density cell vertically
	skyCellsXZ = CHUNK_SIZE_X/skyCellXZ + 1 // density samples per chunk side
	skyCellsY  = CHUNK_SIZE_Y/skyCellY + 1  // 33
	skyScaleXZ = 684.412 * 2
	skyScaleY  = 684.412
)

// skyDensity samples the density field on the cell lattice of one chunk; index (x*skyCellsXZ+z)*skyCellsY+y.
func (n *skyNoise) skyDensity(cx, cz int32) []float64 {
	field := make([]float64, skyCellsXZ*skyCellsXZ*skyCellsY)
	i := 0
	for x := range skyCellsXZ {
		for z := range skyCellsXZ {
			px := float64(int(cx)*(skyCellsXZ-1) + x)
			pz := float64(int(cz)*(skyCellsXZ-1) + z)
			for y := range skyCellsY {
				py := float64(y)
				low := n.low.sample(px*skyScaleXZ, py*skyScaleY, pz*skyScaleXZ) / 512
				high := n.high.sample(px*skyScaleXZ, py*skyScaleY, pz*skyScaleXZ) / 512
				t := (n.sel.sample(px*skyScaleXZ/80, py*skyScaleY/160, pz*skyScaleXZ/80)/10 + 1) / 2
				d := low
				if t >= 1 {
					d = high
				} else if t > 0 {
					d = lerp(low, high, t)
				}
				d -= 8
				if top := skyCellsY - 32; y > top {
					s := float64(y-top) / 31
					d = d*(1-s) - 30*s
				}
				if y < 8 {
					s := float64(8-y) / 7
					d = d*(1-s) - 30*s
				}
				field[i] = d
				i++
			}
		}
	}
	return field
}

// GenerateSky fills the chunk with sky-dimension islands.
func (c *Chunk) GenerateSky(seed int64, cx, cz int32) {
	n := skyNoiseFor(seed)
	field := n.skyDensity(cx, cz)
	at := func(x, z, y int) float64 { return field[(x*skyCellsXZ+z)*skyCellsY+y] }

	blocks := make([]byte, CHUNK_SIZE_X*CHUNK_SIZE_Y*CHUNK_SIZE_Z)
	for x := range CHUNK_SIZE_X {
		gx, fx := x/skyCellXZ, float64(x%skyCellXZ)/skyCellXZ
		for z := range CHUNK_SIZE_Z {
			gz, fz := z/skyCellXZ, float64(z%skyCellXZ)/skyCellXZ
			for y := range CHUNK_SIZE_Y {
				gy, fy := y/skyCellY, float64(y%skyCellY)/skyCellY
				corner := func(dy int) float64 {
					return lerp(
						lerp(at(gx, gz, gy+dy), at(gx+1, gz, gy+dy), fx),
						lerp(at(gx, gz+1, gy+dy), at(gx+1, gz+1, gy+dy), fx), fz)
				}
				if lerp(corner(0), corner(1), fy) > 0 {
					blocks[x*CHUNK_SIZE_Z*CHUNK_SIZE_Y+z*CHUNK_SIZE_Y+y] = idStone
				}
			}
		}
	}

	s := uint32(seed)
	worldX, worldZ := int(cx)*CHUNK_SIZE_X, int(cz)*CHUNK_SIZE_Z
	for x := range CHUNK_SIZE_X {
		for z := range CHUNK_SIZE_Z {
			wx, wz := worldX+x, worldZ+z
			jitter := (hash3(int64(wx), 0, int64(wz), s+5) + 1) / 2
			depth := int(n.depth.sample(float64(wx)*0.0625, float64(wz)*0.0625, 0)/3 + 3 + jitter*0.25)
			left := -1 // filler blocks still to place under the current surface; -1 while in air
			for y := CHUNK_SIZE_Y - 1; y >= 0; y-- {
				i := x*CHUNK_SIZE_Z*CHUNK_SIZE_Y + z*CHUNK_SIZE_Y + y
				switch {
				case blocks[i] == idAir:
					left = -1
				case left == -1:
					left = depth
					if depth > 0 {
						blocks[i] = idGrass
					}
				case left > 0:
					left--
					blocks[i] = idDirt
				default:
					blocks[i] = skyOre(wx, y, wz, s)
				}
			}
		}
	}
	c.setData(blocks, make([]byte, len(blocks)/2))
}

var skyOres = []struct {
	id     byte
	chance float64
}{
	{idCoalOre, 0.06}, {idIronOre, 0.04}, {idRedstoneOr, 0.015}, {idGoldOre, 0.012}, {idLapisOre, 0.008}, {idDiamondOre, 0.006},
}

// skyOre picks stone or an ore, in 2x2x2 clusters.
func skyOre(wx, y, wz int, seed uint32) byte {
	r := (hash3(int64(wx>>1), int64(y>>1), int64(wz>>1), seed+3) + 1) / 2
	for _, o := range skyOres {
		if r < o.chance {
			return o.id
		}
		r -= o.chance
	}
	return idStone
}
