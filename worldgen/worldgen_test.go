package worldgen

import (
	"strings"
	"testing"
)

// memWorld: generated chunks in a map, populated like the server will (each chunk once its neighbours exist)
type memWorld struct {
	g      *Overworld
	chunks map[[2]int32]*Chunk
	chests int
}

func (m *memWorld) chunk(cx, cz int32) *Chunk {
	k := [2]int32{cx, cz}
	if c, ok := m.chunks[k]; ok {
		return c
	}
	c := m.g.Generate(cx, cz)
	m.chunks[k] = c
	return c
}
func (m *memWorld) Block(x, y, z int32) byte {
	if y < 0 || y >= ChunkH {
		return 0
	}
	return m.chunk(x>>4, z>>4).Block(x&15, y, z&15)
}
func (m *memWorld) SetBlock(x, y, z int32, id, meta byte) {
	if y < 0 || y >= ChunkH {
		return
	}
	c := m.chunk(x>>4, z>>4)
	c.SetBlock(x&15, y, z&15, id)
	c.SetMeta(x&15, y, z&15, meta)
}
func (m *memWorld) Height(x, z int32) int32 {
	for y := int32(ChunkH - 1); y >= 0; y-- {
		if blockOpacity[m.Block(x, y, z)] > 0 {
			return y + 1
		}
	}
	return 0
}
func (m *memWorld) Temperature(x, z int32) float64 {
	return m.chunk(x>>4, z>>4).Temperature[(x&15)*16+(z&15)]
}
func (m *memWorld) Chest(x, y, z int32, s map[int32][3]int16) { m.chests++ }
func (m *memWorld) Spawner(x, y, z int32, mob string)         {}

func TestJavaRandom(t *testing.T) {
	// known values of java.util.Random(42)
	r := NewRandom(42)
	if v := r.NextInt(); v != -1170105035 {
		t.Errorf("nextInt: %d", v)
	}
	if v := r.NextIntN(100); v != 63 {
		t.Errorf("nextInt(100): %d", v)
	}
	if v := NewRandom(42).NextLong(); v != -5025562857975149833 {
		t.Errorf("nextLong: %d", v)
	}
	if v := NewRandom(0).NextInt(); v != -1155484576 {
		t.Errorf("Random(0).nextInt: %d", v)
	}
}

func TestOverworld(t *testing.T) {
	const seed = 3257840388504953787
	m := &memWorld{g: NewOverworld(seed), chunks: map[[2]int32]*Chunk{}}
	const R = 6
	for cx := int32(-R); cx < R; cx++ {
		for cz := int32(-R); cz < R; cz++ {
			m.g.Populate(m, cx, cz)
		}
	}
	count := map[byte]int{}
	minY, maxY := map[byte]int32{}, map[byte]int32{}
	var sb strings.Builder
	for cz := int32(-R) * 16; cz < (R-1)*16; cz += 2 {
		for cx := int32(-R) * 16; cx < (R-1)*16; cx++ {
			top := int32(ChunkH - 1)
			for top > 0 && m.Block(cx, top, cz) == 0 {
				top--
			}
			b := m.Block(cx, top, cz)
			ch := map[byte]byte{9: '~', 8: '~', 2: '.', 12: ':', 18: '*', 17: '#', 79: '_', 78: '\'', 1: '^', 13: ','}[b]
			if ch == 0 {
				ch = '?'
			}
			if b == 2 && top > 80 {
				ch = 'o'
			}
			sb.WriteByte(ch)
		}
		sb.WriteByte('\n')
	}
	for k, c := range m.chunks {
		_ = k
		for i, b := range c.Blocks {
			count[b]++
			y := int32(i & 127)
			if v, ok := minY[b]; !ok || y < v {
				minY[b] = y
			}
			if y > maxY[b] {
				maxY[b] = y
			}
		}
	}
	t.Logf("map (~ water, . grass, o high grass, : sand, * leaves, # log, _ ice, ' snow, ^ stone):\n%s", sb.String())
	t.Logf("chunks %d; coal %d iron %d gold %d diamond %d (y %d..%d) redstone %d lapis %d; logs %d; snow %d; dungeon chests %d; lava %d",
		len(m.chunks), count[16], count[15], count[14], count[56], minY[56], maxY[56], count[73], count[21], count[17], count[78], m.chests, count[10]+count[11])
	if maxY[56] > 20 || count[56] == 0 { // (veins are centred 2..4 above y 0..15)
		t.Errorf("diamonds should be low down (got up to %d, %d of them)", maxY[56], count[56])
	}
	if count[17] == 0 {
		t.Errorf("no trees")
	}
	// the sea: open water columns that aren't lakes end at 63
	sea := 0
	for x := int32(-80); x < 64; x++ {
		if top := m.Height(x, -40); m.Block(x, top-1, -40) == 9 && top-1 == 63 {
			sea++
		}
	}
	if sea == 0 {
		t.Errorf("no sea at level 63")
	}
	if minY[7] != 0 || maxY[7] > 4 {
		t.Errorf("bedrock should be at y 0..4, got %d..%d", minY[7], maxY[7])
	}
	// the same seed, the same world
	again := NewOverworld(seed).Generate(2, -3)
	if again.Blocks != m.g.Generate(2, -3).Blocks {
		t.Errorf("generating twice gave different chunks")
	}
}

func TestNether(t *testing.T) {
	g := NewNether(42)
	c := g.Generate(0, 0)
	n := map[byte]int{}
	for _, b := range c.Blocks {
		n[b]++
	}
	t.Logf("nether chunk: netherrack %d, lava %d, air %d, soul sand %d, gravel %d, bedrock %d", n[87], n[11]+n[10], n[0], n[88], n[13], n[7])
	if n[87] < 5000 || n[7] < 256 {
		t.Errorf("that doesn't look like the nether")
	}
}
