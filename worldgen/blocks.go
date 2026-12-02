// Copyright (c) 2025-2026, Pixel Brush <pixelbrush.dev> (BetrockPlusPlus); Go port for retromc.
// SPDX-License-Identifier: AGPL-3.0-only

package worldgen

type material uint8

// generated from BetrockPlusPlus blocks/block_properties.cpp (material, light opacity, opaque cube)
var blockMaterial = [256]material{
	0:  matAir,
	1:  matRock,
	2:  matGrass,
	3:  matGround,
	4:  matRock,
	5:  matWood,
	6:  matPlants,
	7:  matRock,
	8:  matWater,
	9:  matWater,
	10: matLava,
	11: matLava,
	12: matSand,
	13: matSand,
	14: matRock,
	15: matRock,
	16: matRock,
	17: matWood,
	18: matLeaves,
	19: matSponge,
	20: matGlass,
	21: matRock,
	22: matRock,
	23: matRock,
	24: matRock,
	25: matWood,
	26: matCloth,
	27: matCircuits,
	28: matCircuits,
	29: matPiston,
	30: matWeb,
	31: matPlants,
	32: matPlants,
	33: matPiston,
	34: matPiston,
	35: matCloth,
	36: matPiston,
	37: matPlants,
	38: matPlants,
	39: matPlants,
	40: matPlants,
	41: matIron,
	42: matIron,
	43: matRock,
	44: matRock,
	45: matRock,
	46: matTNT,
	47: matWood,
	48: matRock,
	49: matRock,
	50: matCircuits,
	51: matFire,
	52: matIron,
	53: matWood,
	54: matWood,
	55: matCircuits,
	56: matRock,
	57: matIron,
	58: matWood,
	59: matPlants,
	60: matGround,
	61: matRock,
	62: matRock,
	63: matWood,
	64: matWood,
	65: matCircuits,
	66: matCircuits,
	67: matRock,
	68: matWood,
	69: matCircuits,
	70: matRock,
	71: matIron,
	72: matWood,
	73: matRock,
	74: matRock,
	75: matCircuits,
	76: matCircuits,
	77: matCircuits,
	78: matSnowLayer,
	79: matIce,
	80: matSnowBlock,
	81: matCactus,
	82: matClay,
	83: matPlants,
	84: matWood,
	85: matWood,
	86: matPumpkin,
	87: matRock,
	88: matSand,
	89: matRock,
	90: matPortal,
	91: matPumpkin,
	92: matCake,
	93: matCircuits,
	94: matCircuits,
	96: matWood,
}
var blockOpacity = [256]uint8{
	1:  255,
	2:  255,
	3:  255,
	4:  255,
	5:  255,
	7:  255,
	8:  3,
	9:  3,
	10: 255,
	11: 255,
	12: 255,
	13: 255,
	14: 255,
	15: 255,
	16: 255,
	17: 255,
	18: 1,
	19: 255,
	21: 255,
	22: 255,
	23: 255,
	24: 255,
	25: 255,
	30: 1,
	35: 255,
	41: 255,
	42: 255,
	43: 255,
	44: 255,
	45: 255,
	46: 255,
	47: 255,
	48: 255,
	49: 255,
	53: 255,
	54: 255,
	56: 255,
	57: 255,
	58: 255,
	60: 255,
	61: 255,
	62: 255,
	67: 255,
	73: 255,
	74: 255,
	79: 3,
	80: 255,
	82: 255,
	84: 255,
	86: 255,
	87: 255,
	88: 255,
	89: 255,
	91: 255,
}
var blockOpaqueCube = [256]bool{
	1:  true,
	2:  true,
	3:  true,
	4:  true,
	5:  true,
	7:  true,
	12: true,
	13: true,
	14: true,
	15: true,
	16: true,
	17: true,
	18: true,
	19: true,
	21: true,
	22: true,
	23: true,
	24: true,
	25: true,
	35: true,
	41: true,
	42: true,
	43: true,
	45: true,
	46: true,
	47: true,
	48: true,
	49: true,
	52: true,
	54: true,
	56: true,
	57: true,
	58: true,
	61: true,
	62: true,
	73: true,
	74: true,
	79: true,
	80: true,
	82: true,
	84: true,
	86: true,
	87: true,
	88: true,
	89: true,
	91: true,
}

const (
	matNone material = iota
	matAir
	matCactus
	matCake
	matCircuits
	matClay
	matCloth
	matFire
	matGlass
	matGrass
	matGround
	matIce
	matIron
	matLava
	matLeaves
	matPiston
	matPlants
	matPortal
	matPumpkin
	matRock
	matSand
	matSnowBlock
	matSnowLayer
	matSponge
	matTNT
	matWater
	matWeb
	matWood
)

// isSolid / isLiquid per material (Material.java)
func (m material) solid() bool {
	switch m {
	case matAir, matCircuits, matFire, matLava, matPlants, matPortal, matSnowLayer, matWater, matNone:
		return false
	}
	return true
}
func (m material) liquid() bool { return m == matWater || m == matLava }

func matOf(id byte) material { return blockMaterial[id] }
func isSolid(id byte) bool   { return blockMaterial[id].solid() }
func isLiquid(id byte) bool  { return blockMaterial[id].liquid() }
