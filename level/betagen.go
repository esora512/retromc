// SPDX-License-Identifier: AGPL-3.0-only

package level

// The "beta" world type: Minecraft Beta 1.7.3's own terrain (see the worldgen package) for the overworld and the
// nether. A chunk's terrain is generated on its own (on any goroutine); decorating it (trees, ores, lakes...) has to
// wait until the chunks east, south and south-east of it exist too, as in Beta, and happens on the world loop.

import (
	"sync"

	"github.com/leNicDev/retromc/constants"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/worldgen"
)

type betaGens struct {
	over, nether sync.Pool // generators for terrain (they keep buffers, so one per goroutine at a time)
	popOver      *worldgen.Overworld
	popNether    *worldgen.Nether
	biomes       *worldgen.BiomeSource
}

var betaOnce sync.Map // *World -> *betaGens

func (w *World) beta() *betaGens {
	if g, ok := betaOnce.Load(w); ok {
		return g.(*betaGens)
	}
	seed := w.Seed
	g := &betaGens{
		popOver:   worldgen.NewOverworld(seed),
		popNether: worldgen.NewNether(seed),
		biomes:    worldgen.NewBiomeSource(seed),
	}
	g.over.New = func() any { return worldgen.NewOverworld(seed) }
	g.nether.New = func() any { return worldgen.NewNether(seed) }
	actual, _ := betaOnce.LoadOrStore(w, g)
	return actual.(*betaGens)
}

// betaDim: the dimensions the beta world type generates itself (the sky keeps its own)
func betaDim(dim int32) bool { return dim == 0 || dim == -1 }

// GenerateBeta fills c with Beta terrain for chunk (cx, cz); it's decorated later (Unpopulated)
func (c *Chunk) generateBeta(w *World, cx, cz, dim int32) {
	g := w.beta()
	var gc *worldgen.Chunk
	if dim == -1 {
		n := g.nether.Get().(*worldgen.Nether)
		gc = n.Generate(cx, cz)
		g.nether.Put(n)
	} else {
		o := g.over.Get().(*worldgen.Overworld)
		gc = o.Generate(cx, cz)
		g.over.Put(o)
	}
	c.setData(gc.Blocks[:], gc.Meta[:])
	c.Unpopulated = true
}

// populateAround decorates the chunks whose last missing neighbour (cx, cz) was
func (w *World) populateAround(cx, cz, dim int32) {
	if w.WorldType != Beta || !betaDim(dim) {
		return
	}
	for _, d := range [4][2]int32{{-1, -1}, {0, -1}, {-1, 0}, {0, 0}} {
		px, pz := cx+d[0], cz+d[1]
		p, ok := w.PeekChunk(px, pz, dim)
		if !ok || !p.Unpopulated || !w.ChunkExists(px+1, pz, dim) || !w.ChunkExists(px, pz+1, dim) || !w.ChunkExists(px+1, pz+1, dim) {
			continue
		}
		p.Unpopulated = false
		p.HasChanged = true
		pw := &popWorld{w: w, dim: dim, viewed: map[ChunkCoord]bool{}, temps: map[ChunkCoord][]float64{}}
		if dim == -1 {
			w.beta().popNether.Populate(pw, px, pz)
		} else {
			w.beta().popOver.Populate(pw, px, pz)
		}
	}
}

// popWorld is the world as decorating sees it: loaded chunks only
type popWorld struct {
	w      *World
	dim    int32
	viewed map[ChunkCoord]bool // chunks a player already has: their changes are sent
	temps  map[ChunkCoord][]float64
}

func (p *popWorld) chunk(x, z int32) *Chunk {
	c, _ := p.w.PeekChunk(WorldToChunkCoord(x), WorldToChunkCoord(z), p.dim)
	return c
}

func (p *popWorld) Block(x, y, z int32) byte {
	if y < 0 || y >= CHUNK_SIZE_Y {
		return 0
	}
	c := p.chunk(x, z)
	if c == nil {
		return 0
	}
	return c.Data[blockIndex(int(x&15), int(y), int(z&15))]
}

func (p *popWorld) SetBlock(x, y, z int32, id, meta byte) {
	if y < 0 || y >= CHUNK_SIZE_Y || p.chunk(x, z) == nil {
		return
	}
	b := constants.WBlock{TypeId: id, Metadata: meta}
	if p.isViewed(x, z) {
		p.w.SetBlockInQueue(x, y, z, b, p.dim)
	} else {
		p.w.SetBlock(x, byte(y), z, b, p.dim)
	}
}

func (p *popWorld) isViewed(x, z int32) bool {
	k := ChunkCoord{WorldToChunkCoord(x), WorldToChunkCoord(z)}
	if v, ok := p.viewed[k]; ok {
		return v
	}
	v := false
	for _, pl := range p.w.Players {
		if pl.Dimension != p.dim {
			continue
		}
		pl.SentChunksMu.Lock()
		has := pl.SentChunks.Has(k.X, k.Z)
		pl.SentChunksMu.Unlock()
		if has {
			v = true
			break
		}
	}
	p.viewed[k] = v
	return v
}

func (p *popWorld) Height(x, z int32) int32 {
	c := p.chunk(x, z)
	if c == nil {
		return 0
	}
	return int32(c.columnHeight(int(x&15), int(z&15)))
}

func (p *popWorld) Temperature(x, z int32) float64 {
	k := ChunkCoord{WorldToChunkCoord(x), WorldToChunkCoord(z)}
	t, ok := p.temps[k]
	if !ok {
		_, t, _, _ = p.w.beta().biomes.Map(k.X*16, k.Z*16, 16, nil, nil, nil, nil)
		p.temps[k] = t
	}
	return t[(x&15)*16+(z&15)]
}

func (p *popWorld) Chest(x, y, z int32, slots map[int32][3]int16) {
	if !p.w.PlaceChest(x, y, z, p.dim) {
		return
	}
	c := p.w.GetChest(x, y, z, p.dim)
	if c == nil {
		return
	}
	items := ChestHalfItems(c, x, y, z)
	for slot, it := range slots {
		if int(slot) < len(items) {
			items[slot] = inventory.NewItem(it[0], byte(it[1]), uint16(it[2]))
		}
	}
	p.w.MarkChestChanged(c, p.dim)
}

// Spawner: the block is placed; retromc has no mob spawners yet, so it does nothing more
func (p *popWorld) Spawner(x, y, z int32, mob string) {}
