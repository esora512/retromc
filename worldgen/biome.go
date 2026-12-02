// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

type Biome uint8

const (
	BiomeNone Biome = iota
	BiomeRainforest
	BiomeSwampland
	BiomeSeasonalForest
	BiomeForest
	BiomeSavanna
	BiomeShrubland
	BiomeTaiga
	BiomeDesert
	BiomePlains
	BiomeIceDesert
	BiomeTundra
	BiomeHell
	BiomeSky
)

func biomeOf(temp, humi float32) Biome {
	humi *= temp
	switch {
	case temp < 0.1:
		return BiomeTundra
	case humi < 0.2:
		if temp < 0.5 {
			return BiomeTundra
		}
		if temp < 0.95 {
			return BiomeSavanna
		}
		return BiomeDesert
	case humi > 0.5 && temp < 0.7:
		return BiomeSwampland
	case temp < 0.5:
		return BiomeTaiga
	case temp < 0.97:
		if humi < 0.35 {
			return BiomeShrubland
		}
		return BiomeForest
	case humi < 0.45:
		return BiomePlains
	case humi < 0.9:
		return BiomeSeasonalForest
	}
	return BiomeRainforest
}

var biomeLut = func() (t [64 * 64]Biome) {
	for temp := 0; temp < 64; temp++ {
		for humi := 0; humi < 64; humi++ {
			t[temp+humi*64] = biomeOf(float32(temp)/63, float32(humi)/63)
		}
	}
	return
}()

func biomeLookup(temp, humi float32) Biome { return biomeLut[f2i(temp*63)+f2i(humi*63)*64] }

// TopBlock and FillerBlock: what a biome's ground is made of
func (b Biome) TopBlock() byte {
	if b == BiomeDesert || b == BiomeIceDesert {
		return 12
	}
	return 2
}

func (b Biome) FillerBlock() byte {
	if b == BiomeDesert || b == BiomeIceDesert {
		return 12
	}
	return 3
}

func (b Biome) HasSnow() bool { return b == BiomeTaiga || b == BiomeTundra || b == BiomeIceDesert }

// (the scales are float literals in Beta, widened to double)
var (
	tempScale  = float64(float32(0.025))
	humiScale  = float64(float32(0.05))
	weirdScale = float64(float32(0.25))
)

// BiomeSource is WorldChunkManager: temperature, humidity and biome per column
type BiomeSource struct {
	temp, humi, weird *SimplexOctaves
}

func NewBiomeSource(seed int64) *BiomeSource {
	return &BiomeSource{
		temp:  NewSimplexOctaves(NewRandom(int64(uint64(seed)*9871)), 4),
		humi:  NewSimplexOctaves(NewRandom(int64(uint64(seed)*39811)), 4),
		weird: NewSimplexOctaves(NewRandom(int64(uint64(seed)*543321)), 2),
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// Map fills biomes, temperatures and humidities for the w x w columns from block (bx, bz), x major
func (s *BiomeSource) Map(bx, bz int32, w int, biomes []Biome, temp, humi, weird []float64) ([]Biome, []float64, []float64, []float64) {
	temp = s.temp.Field(temp, float64(bx), float64(bz), w, w, tempScale, tempScale, 0.25, 0.5)
	humi = s.humi.Field(humi, float64(bx), float64(bz), w, w, humiScale, humiScale, 1.0/3, 0.5)
	weird = s.weird.Field(weird, float64(bx), float64(bz), w, w, weirdScale, weirdScale, 10.0/17, 0.5)
	if cap(biomes) < w*w {
		biomes = make([]Biome, w*w)
	}
	biomes = biomes[:w*w]
	for i := range biomes {
		wd := weird[i]*1.1 + 0.5
		t := (temp[i]*0.15+0.7)*0.99 + wd*0.01
		h := (humi[i]*0.15+0.5)*0.998 + wd*0.002
		t = clamp01(1 - (1-t)*(1-t))
		h = clamp01(h)
		temp[i], humi[i] = t, h
		biomes[i] = biomeLookup(float32(t), float32(h))
	}
	return biomes, temp, humi, weird
}

// At: the biome of one column
func (s *BiomeSource) At(x, z int32) Biome {
	b, _, _, _ := s.Map(x, z, 1, nil, nil, nil, nil)
	return b[0]
}
