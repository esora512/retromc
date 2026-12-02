package packethandler

// How bots find their way: A* over the block grid. A bot stands on a block with two free blocks above it; it can
// walk, step up one block, drop up to three, and (when allowed) tunnel through natural blocks and dig straight
// down. It never digs next to water or lava, never digs player-made blocks, and only goes for ores it can see.

import (
	"container/heap"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/leNicDev/retromc/constants"
	"github.com/leNicDev/retromc/entities"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
)

// blocks a bot may dig through on its way (all of them generate naturally)
var botPathDig = map[byte]bool{1: true, 2: true, 3: true, 12: true, 13: true, 14: true, 15: true, 16: true, 18: true,
	21: true, 24: true, 56: true, 73: true, 74: true, 80: true, 82: true, 87: true, 88: true}

// blocks a bot may be told to mine: the above, plus trees and glowstone
var BotMineable = []byte{1, 3, 2, 12, 13, 82, 24, 17, 87, 88, 89, 80, 16, 15, 14, 21, 73, 56}

func botCanMine(id byte) bool {
	if botPathDig[id] {
		return true
	}
	return id == 17 || id == 89
}

func isOreId(id byte) bool {
	b := constants.WBlock{TypeId: id}
	return b.IsOre()
}

func passableBlock(b constants.WBlock) bool {
	if b.TypeId == byte(constants.SnowLayer.Value) {
		return true
	}
	switch b.TypeId {
	case 8, 9, 10, 11, 30, 51, 90: // water, lava, cobweb, fire, portal
		return false
	}
	return entities.HasNoCollision(b)
}

func solidGround(b constants.WBlock) bool {
	if passableBlock(b) || b.IsFluid() {
		return false
	}
	switch b.TypeId {
	case 30, 51, 81, 85, 90: // cobweb, fire, cactus, fence (too tall to stand on nicely), portal
		return false
	}
	return true
}

func blockAt(w *level.World, p BlockPos, dim int32) constants.WBlock {
	if p.Y < 0 {
		return constants.WBlock{TypeId: 7}
	}
	if p.Y >= 128 {
		return constants.NewAirBlock()
	}
	return w.GetBlock(p.X, byte(p.Y), p.Z, dim)
}

func passable(w *level.World, p BlockPos, dim int32) bool { return passableBlock(blockAt(w, p, dim)) }

func isLiquid(w *level.World, p BlockPos, dim int32) bool {
	b := blockAt(w, p, dim)
	return b.IsFluid()
}

// isWater: still or flowing water (lava never counts)
func isWater(b constants.WBlock) bool { return b.TypeId == 8 || b.TypeId == 9 }

// floatY: how high a swimming bot's feet are in its water block (its head stays out)
const floatY = 0.3

// floating: the bot can swim at p, at the top of the water with air over it (it doesn't dive)
func floating(w *level.World, p BlockPos, dim int32) bool {
	if p.Y < 1 || p.Y > 125 || !isWater(blockAt(w, p, dim)) {
		return false
	}
	above := blockAt(w, p.add(0, 1, 0), dim)
	return passableBlock(above) && !above.IsFluid()
}

// swimCells: what has to be free to go from c into the water at n (n itself is water): the air over n, and on a
// drop the column it falls down. ok false: the move isn't one a swimmer makes (only across the surface, or in
// from the shore, falling up to three blocks into it).
func swimCells(c, n BlockPos, cFloat bool) (cells []BlockPos, ok bool) {
	dy := n.Y - c.Y
	if n.X == c.X && n.Z == c.Z || dy > 0 || cFloat && dy != 0 || dy < -3 {
		return nil, false
	}
	if dy < 0 {
		cells = append(cells, n.add(0, 1-dy, 0))
	}
	for y := n.Y - dy; y > n.Y; y-- {
		cells = append(cells, BlockPos{n.X, y, n.Z})
	}
	return cells, true
}

func standable(w *level.World, p BlockPos, dim int32) bool {
	return p.Y >= 1 && p.Y < 127 && passable(w, p, dim) && passable(w, p.add(0, 1, 0), dim) &&
		solidGround(blockAt(w, p.add(0, -1, 0), dim))
}

// groundAt finds a place to stand in the column x, z, as close to y as it can
func groundAt(w *level.World, x, z, y int32, dim int32) (BlockPos, bool) {
	for d := int32(0); d < 128; d++ {
		for _, cy := range []int32{y + d, y - d} {
			if p := (BlockPos{x, cy, z}); standable(w, p, dim) {
				return p, true
			}
		}
	}
	return BlockPos{}, false
}

var sixSides = [6][3]int32{{1, 0, 0}, {-1, 0, 0}, {0, 1, 0}, {0, -1, 0}, {0, 0, 1}, {0, 0, -1}}

// diggable: a natural block that isn't claimed and has no water or lava next to it
func diggable(w *level.World, p BlockPos, dim int32) bool {
	if p.Y < 1 || p.Y > 126 || !botPathDig[blockAt(w, p, dim).TypeId] || w.IsClaimed(p.X, p.Y, p.Z, dim) {
		return false
	}
	for _, d := range sixSides {
		if isLiquid(w, p.add(d[0], d[1], d[2]), dim) {
			return false
		}
	}
	return true
}

// exposed: the block touches air (or water), so a player could have seen it
func exposed(w *level.World, p BlockPos, dim int32) bool {
	for _, d := range sixSides {
		b := blockAt(w, p.add(d[0], d[1], d[2]), dim)
		if passableBlock(b) || b.IsFluid() {
			return true
		}
	}
	return false
}

// targetable: the bot may go for this block. Ores only once they're in sight, so a bot can't be an x-ray.
func targetable(w *level.World, p BlockPos, dim int32) bool {
	b := blockAt(w, p, dim)
	if !botCanMine(b.TypeId) || p.Y < 1 || w.IsClaimed(p.X, p.Y, p.Z, dim) {
		return false
	}
	for _, d := range sixSides {
		if isLiquid(w, p.add(d[0], d[1], d[2]), dim) {
			return false
		}
	}
	return !b.IsOre() || exposed(w, p, dim)
}

// reachSafely: from feet the bot can mine t without falling: like touching, but the block under its own feet only
// when there's solid ground right under that (a one-block step down), never over a cave or lava
func reachSafely(w *level.World, feet, t BlockPos, dim int32) bool {
	if !touching(feet, t) {
		return false
	}
	if t == feet.add(0, -1, 0) {
		return solidGround(blockAt(w, t.add(0, -1, 0), dim))
	}
	return true
}

// touching: standing at feet, the bot can reach t without moving
func touching(feet, t BlockPos) bool {
	dx, dy, dz := t.X-feet.X, t.Y-feet.Y, t.Z-feet.Z
	if dx == 0 && dz == 0 {
		return dy == -1 || dy == 2
	}
	return abs32(dx)+abs32(dz) == 1 && (dy == 0 || dy == 1)
}

// moveCells: what has to be free to go from c to n, top first, and the block n stands on.
// digOK: the cells may be dug out (not for drops of two or three blocks).
func moveCells(c, n BlockPos) (cells []BlockPos, ground BlockPos, digOK bool) {
	dy := n.Y - c.Y
	ground = n.add(0, -1, 0)
	if n.X == c.X && n.Z == c.Z {
		if dy == 1 { // pillar up: room for its head, and it stands on a block put where its feet were
			return []BlockPos{n.add(0, 1, 0)}, c, true
		}
		return []BlockPos{n}, ground, true // dig straight down
	}
	switch dy {
	case 1:
		return []BlockPos{c.add(0, 2, 0), n.add(0, 1, 0), n}, ground, true
	case 0:
		return []BlockPos{n.add(0, 1, 0), n}, ground, true
	case -1:
		return []BlockPos{n.add(0, 2, 0), n.add(0, 1, 0), n}, ground, true
	}
	for y := c.Y + 1; y >= n.Y; y-- {
		cells = append(cells, BlockPos{n.X, y, n.Z})
	}
	return cells, ground, false
}

// ---------------------------------------------------------------- A*

type pathNode struct {
	p      BlockPos
	g, f   float64
	parent *pathNode
	index  int
}

type nodeHeap []*pathNode

func (h nodeHeap) Len() int           { return len(h) }
func (h nodeHeap) Less(i, j int) bool { return h[i].f < h[j].f }
func (h nodeHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *nodeHeap) Push(x any)        { n := x.(*pathNode); n.index = len(*h); *h = append(*h, n) }
func (h *nodeHeap) Pop() any          { old := *h; n := old[len(old)-1]; *h = old[:len(old)-1]; return n }

var fourWays = [4][2]int32{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}

// swimCost: a block of swimming counts as this much more than walking one, so it keeps to land where it can
const swimCost = 2.0

// pathOpts: what else the bot can do on its way
type pathOpts struct {
	keep   func(BlockPos) bool // blocks it must not dig through, like what it built (may be nil)
	pillar bool                // it has blocks to jump up on (a block placed under itself), to climb out of a shaft
}

// findPath returns the steps (start not included) to a place where goal is true, heading for target
func findPath(w *level.World, start BlockPos, dim int32, goal func(BlockPos) bool, target BlockPos, allowDig bool, maxNodes int, o pathOpts) ([]BlockPos, bool) {
	keep := o.keep
	// when it may dig, a step costs a few times a block of distance, so lean on the distance more
	// (not the shortest way, but it finds one deep underground before running out of tries)
	weight := 1.0
	if allowDig {
		weight = 2.5
	}
	h := func(p BlockPos) float64 {
		return weight * float64(abs32(p.X-target.X)+abs32(p.Y-target.Y)+abs32(p.Z-target.Z))
	}
	open := &nodeHeap{}
	best := map[BlockPos]*pathNode{}
	first := &pathNode{p: start, f: h(start)}
	heap.Push(open, first)
	best[start] = first
	closed := map[BlockPos]bool{}
	digCost := map[BlockPos]float64{}

	cellCost := func(p BlockPos, digOK bool) (float64, bool) {
		b := blockAt(w, p, dim)
		if passableBlock(b) {
			return 0, true
		}
		if b.TypeId == 64 { // a wooden door: it opens it on the way
			return 1, true
		}
		if !allowDig || !digOK {
			return 0, false
		}
		if c, ok := digCost[p]; ok {
			return c, c >= 0
		}
		c := -1.0
		if diggable(w, p, dim) && (keep == nil || !keep(p)) {
			c = 1 + float64(digTicks(b.TypeId, inventory.Item{TypeId: constants.StonePickaxe.Value}))/8
		}
		digCost[p] = c
		return c, c >= 0
	}

	try := func(cur *pathNode, n BlockPos, extra float64) {
		if closed[n] || n.Y < 1 || n.Y > 125 || !w.IsLoaded(n.X, n.Z, dim) {
			return
		}
		cFloat := floating(w, cur.p, dim)
		cost := 1 + extra
		var cells []BlockPos
		var digOK bool
		if isWater(blockAt(w, n, dim)) { // swimming: across the top of the water, never under it
			var ok bool
			if cells, ok = swimCells(cur.p, n, cFloat); !ok || !floating(w, n, dim) {
				return
			}
			cost += swimCost
		} else {
			if cFloat && (n.Y < cur.p.Y || n.Y > cur.p.Y+1 || n.X == cur.p.X && n.Z == cur.p.Z) {
				return // out of the water: onto the shore, or a block up
			}
			var ground BlockPos
			cells, ground, digOK = moveCells(cur.p, n)
			if ground == cur.p { // pillar up: the block goes where it stands now
				if !o.pillar {
					return
				}
			} else if !solidGround(blockAt(w, ground, dim)) {
				return
			}
		}
		for _, c := range cells {
			cc, ok := cellCost(c, digOK)
			if !ok {
				return
			}
			cost += cc
		}
		g := cur.g + cost
		if old, ok := best[n]; ok {
			if g >= old.g {
				return
			}
			old.g, old.f, old.parent = g, g+h(n), cur
			heap.Fix(open, old.index)
			return
		}
		node := &pathNode{p: n, g: g, f: g + h(n), parent: cur}
		best[n] = node
		heap.Push(open, node)
	}

	for expanded := 0; open.Len() > 0 && expanded < maxNodes; expanded++ {
		cur := heap.Pop(open).(*pathNode)
		if goal(cur.p) {
			var path []BlockPos
			for n := cur; n.parent != nil; n = n.parent {
				path = append(path, n.p)
			}
			for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
				path[i], path[j] = path[j], path[i]
			}
			return path, true
		}
		closed[cur.p] = true
		for _, d := range fourWays {
			for _, dy := range []int32{0, 1, -1, -2, -3} {
				extra := 0.0
				if dy != 0 {
					extra = 0.5 + 0.3*float64(abs32(dy)-1)
				}
				try(cur, cur.p.add(d[0], dy, d[1]), extra)
			}
		}
		if allowDig {
			try(cur, cur.p.add(0, -1, 0), 0.5)
		}
		if allowDig && o.pillar { // (only where it may dig too, so it doesn't leave towers on the surface)
			try(cur, cur.p.add(0, 1, 0), 1.5)
		}
	}
	return nil, false
}

// ---------------------------------------------------------------- following a path

const (
	navMoving = iota
	navArrived
	navFailed
)

// walkTo moves the bot one tick closer to a place where goal is true
func (b *Bot) walkTo(w *level.World, goal func(BlockPos) bool, target BlockPos) int {
	dim := b.pl.Dimension
	if !b.stepping && len(b.path) == 0 {
		f := b.feet()
		if goal(f) {
			return navArrived
		}
		o := b.pathOpts()
		path, ok := findPath(w, f, dim, goal, target, b.Task.Kind == "mine", 4000, o)
		if !ok && b.Task.Kind != "mine" {
			path, ok = findPath(w, f, dim, goal, target, true, 6000, o)
		}
		if !ok || len(path) == 0 {
			return navFailed
		}
		b.path = path
	}
	if !b.step(w) {
		b.path = nil
		b.stepping = false
		b.blocked++
		if b.blocked > 4 {
			b.blocked = 0
			return navFailed
		}
		return navMoving
	}
	if !b.stepping && len(b.path) == 0 && goal(b.feet()) {
		return navArrived
	}
	return navMoving
}

// step works on the next block of the path: digs what's in the way, then walks there. false: the way is blocked.
func (b *Bot) step(w *level.World) bool {
	if len(b.path) == 0 {
		return true
	}
	pl := b.pl
	dim := pl.Dimension
	n := b.path[0]
	if !b.stepping {
		c := b.feet()
		if abs32(n.X-c.X)+abs32(n.Z-c.Z) > 1 || n.Y-c.Y > 1 || c.Y-n.Y > 3 {
			return false // knocked off the path
		}
		var cells []BlockPos
		var digOK bool
		if isWater(blockAt(w, n, dim)) {
			var ok bool
			if cells, ok = swimCells(c, n, floating(w, c, dim)); !ok || !floating(w, n, dim) {
				return false
			}
		} else {
			var ground BlockPos
			cells, ground, digOK = moveCells(c, n)
			if ground == c {
				if b.pillarBlock() == 0 {
					return false
				}
			} else if !solidGround(blockAt(w, ground, dim)) {
				return false
			}
		}
		for _, cell := range cells {
			if passable(w, cell, dim) {
				continue
			}
			if blockAt(w, cell, dim).TypeId == 64 { // a wooden door: open it (and shut it again behind itself)
				b.openDoor(w, cell)
				continue
			}
			if !digOK || !diggable(w, cell, dim) || b.keep(cell) {
				return false
			}
			b.status = strings.Replace(b.status, "Walking", "Tunnelling", 1)
			b.digAt(w, cell)
			return true
		}
		b.dig = nil
		b.stepFrom = c
		b.stepping = true
	}
	c := b.stepFrom
	tx, ty, tz := float64(n.X)+0.5, float64(n.Y), float64(n.Z)+0.5
	swim := isWater(blockAt(w, n, dim))
	if swim {
		ty += floatY
	}
	x, y, z := pl.X, pl.Y, pl.Z
	horizontalDone := math.Abs(tx-x) < 1e-6 && math.Abs(tz-z) < 1e-6
	switch {
	case n.Y > c.Y && y < ty: // up first (a jump), then across
		if n.X == c.X && n.Z == c.Z {
			y = math.Min(ty, y+0.12) // a jump to put a block under itself takes a moment
		} else {
			y = math.Min(ty, y+0.3)
		}
	case n.Y < c.Y && horizontalDone: // across first, then down
		y = math.Max(ty, y-0.35)
	default:
		dx, dz := tx-x, tz-z
		d := math.Hypot(dx, dz)
		if d <= botWalkSpeed {
			x, z = tx, tz
		} else {
			x, z = x+dx/d*botWalkSpeed, z+dz/d*botWalkSpeed
		}
		pl.Yaw = float32(math.Atan2(-dx, dz) * 180 / math.Pi)
		pl.Pitch = 0
		if n.Y == c.Y && y != ty { // in or out of the water on the level: its feet sink in or come up as it goes
			if y < ty {
				y = math.Min(ty, y+0.15)
			} else {
				y = math.Max(ty, y-0.15)
			}
		}
	}
	b.place(x, y, z)
	b.anim = "walk"
	if swim {
		b.status = strings.Replace(b.status, "Walking", "Swimming", 1)
	} else {
		b.status = strings.Replace(b.status, "Swimming", "Walking", 1)
	}
	if math.Abs(tx-x) < 1e-6 && math.Abs(tz-z) < 1e-6 && math.Abs(ty-y) < 1e-6 {
		b.closeDoorBehind(w)
		if n == c.add(0, 1, 0) && passable(w, c, dim) { // at the top of the jump: the block under it
			if id := b.pillarBlock(); id == 0 || !b.placeBlock(w, c, id, 0) {
				b.stepping = false // nothing to stand on: it drops back
				return false
			}
		}
		b.stepping = false
		b.path = b.path[1:]
		b.blocked = 0
		b.lookForOres(w)
	}
	return true
}

// ---------------------------------------------------------------- digging speed (Beta 1.7.3 numbers)

var hardness = map[byte]float64{54: 2.5, 58: 2.5, 61: 3.5, 62: 3.5, 1: 1.5, 2: 0.6, 3: 0.5, 4: 2, 5: 2, 7: -1, 12: 0.5, 13: 0.6, 14: 3, 15: 3, 16: 3, 17: 2,
	18: 0.2, 19: 0.6, 20: 0.3, 21: 3, 22: 3, 24: 0.8, 35: 0.8, 41: 3, 42: 5, 43: 2, 44: 2, 45: 2, 47: 1.5, 48: 2,
	49: 10, 56: 3, 57: 5, 73: 3, 74: 3, 78: 0.1, 79: 0.5, 80: 0.2, 82: 0.6, 87: 0.4, 88: 0.5, 89: 0.3}

var pickaxeBlocks = map[byte]bool{61: true, 62: true, 1: true, 4: true, 14: true, 15: true, 16: true, 21: true, 22: true, 24: true, 41: true,
	42: true, 43: true, 44: true, 48: true, 49: true, 56: true, 57: true, 73: true, 74: true, 79: true, 87: true}
var shovelBlocks = map[byte]bool{2: true, 3: true, 12: true, 13: true, 60: true, 78: true, 80: true, 82: true, 88: true}
var axeBlocks = map[byte]bool{5: true, 17: true, 47: true, 54: true, 58: true}

// toolOf: the kind of tool an item is ("pickaxe", "shovel", "axe", "sword" or "") and how fast it digs
func toolOf(id int16) (string, float64) {
	type t struct {
		kind  string
		speed float64
	}
	tools := map[int16]t{
		268: {"sword", 2}, 269: {"shovel", 2}, 270: {"pickaxe", 2}, 271: {"axe", 2},
		272: {"sword", 4}, 273: {"shovel", 4}, 274: {"pickaxe", 4}, 275: {"axe", 4},
		267: {"sword", 6}, 256: {"shovel", 6}, 257: {"pickaxe", 6}, 258: {"axe", 6},
		276: {"sword", 8}, 277: {"shovel", 8}, 278: {"pickaxe", 8}, 279: {"axe", 8},
		283: {"sword", 12}, 284: {"shovel", 12}, 285: {"pickaxe", 12}, 286: {"axe", 12},
	}
	if x, ok := tools[id]; ok {
		return x.kind, x.speed
	}
	return "", 1
}

// digTicks: how many ticks a player holding it takes to break the block
func digTicks(block byte, held inventory.Item) int {
	hard, ok := hardness[block]
	if !ok {
		hard = 1
	}
	if hard < 0 {
		return math.MaxInt32 / 2
	}
	if hard == 0 {
		return 1
	}
	kind, speed := toolOf(held.TypeId)
	if !(kind == "pickaxe" && pickaxeBlocks[block] || kind == "shovel" && shovelBlocks[block] || kind == "axe" && axeBlocks[block]) {
		speed = 1
	}
	per := speed / hard / 100
	if canHarvest(block, held) {
		per = speed / hard / 30
	}
	return int(math.Ceil(1 / per))
}

// ---------------------------------------------------------------- names

var blockNames, itemNames = map[byte]string{}, map[[2]int]string{}

func init() {
	pick := func(old, name string) bool {
		return old == "" || len(name) < len(old) || len(name) == len(old) && name < old
	}
	for name, b := range constants.BlockCommandMap {
		if b.Meta == 0 && pick(blockNames[byte(b.Value)], name) {
			blockNames[byte(b.Value)] = name
		}
		k := [2]int{int(b.Value), int(b.Meta)}
		if pick(itemNames[k], name) {
			itemNames[k] = name
		}
	}
	for name, it := range constants.ItemMap {
		k := [2]int{int(it.Value), int(it.Meta)}
		if pick(itemNames[k], name) {
			itemNames[k] = name
		}
	}
}

func pretty(s string) string { return strings.ReplaceAll(s, "_", " ") }

// the names of what a bot can mine (the command map has no diamond ore, and calls some blocks oddly)
var botBlockNames = map[byte]string{1: "stone", 2: "grass", 3: "dirt", 12: "sand", 13: "gravel", 14: "gold ore",
	15: "iron ore", 16: "coal ore", 17: "log", 18: "leaves", 21: "lapis ore", 24: "sandstone", 56: "diamond ore",
	73: "redstone ore", 74: "redstone ore", 80: "snow block", 82: "clay", 87: "netherrack", 88: "soul sand", 89: "glowstone"}

func blockName(id byte) string {
	if n, ok := botBlockNames[id]; ok {
		return n
	}
	if n, ok := blockNames[id]; ok {
		return pretty(n)
	}
	return "block " + strconv.Itoa(int(id))
}

// names the server's command lists don't have
var extraNames = map[int16]string{58: "crafting table", 65: "ladder", 67: "cobblestone stairs"}

func itemName(id int16, meta uint16) string {
	if n, ok := extraNames[id]; ok {
		return n
	}
	if n, ok := itemNames[[2]int{int(id), int(meta)}]; ok {
		return pretty(n)
	}
	if n, ok := itemNames[[2]int{int(id), 0}]; ok {
		return pretty(n)
	}
	return "item " + strconv.Itoa(int(id))
}

// BlockIdByName turns "iron ore" / "iron_ore" into a block id the bot may mine
func BlockIdByName(name string) (byte, bool) {
	name = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "_")
	for _, id := range BotMineable {
		if strings.ReplaceAll(botBlockNames[id], " ", "_") == name {
			return id, true
		}
	}
	b := constants.GetBlockByName(name)
	if b.Value < 0 || b.Value > 255 || !botCanMine(byte(b.Value)) {
		return 0, false
	}
	return byte(b.Value), true
}

// MineableNames lists what /bot mine accepts, for help texts
func MineableNames() []string {
	var out []string
	for _, id := range BotMineable {
		out = append(out, strings.ReplaceAll(blockName(id), " ", "_"))
	}
	sort.Strings(out)
	return out
}

// ---------------------------------------------------------------- doors

// doorOpen: the door block at p stands open
func doorOpen(w *level.World, p BlockPos, dim int32) bool {
	m := blockAt(w, p, dim).Metadata
	return int(m) < len(doorStates) && doorStates[m].open
}

// openDoor opens the wooden door at p (both halves, the normal way, with its sound) and remembers to close it
func (b *Bot) openDoor(w *level.World, p BlockPos) {
	dim := b.pl.Dimension
	if doorOpen(w, p, dim) {
		return
	}
	if int(blockAt(w, p, dim).Metadata) < len(doorStates) && doorStates[blockAt(w, p, dim).Metadata].top {
		p = p.add(0, -1, 0) // (the lower half is the door)
	}
	b.lookAt(float64(p.X)+0.5, float64(p.Y)+1, float64(p.Z)+0.5)
	b.pl.MovementState.ArmSwing = true
	interactWithDoor(b.pl, w, p.X, p.Y, p.Z, dim)
	b.doorOpened = &p
}

// closeDoorBehind: once it's through a door it opened, it shuts it again (so nothing follows it in)
func (b *Bot) closeDoorBehind(w *level.World) {
	d := b.doorOpened
	if d == nil {
		return
	}
	f := b.feet()
	if f.X == d.X && f.Z == d.Z && abs32(f.Y-d.Y) <= 1 {
		return // still in the doorway
	}
	b.doorOpened = nil
	if blockAt(w, *d, b.pl.Dimension).TypeId == 64 && doorOpen(w, *d, b.pl.Dimension) && abs32(f.X-d.X)+abs32(f.Z-d.Z) <= 3 {
		interactWithDoor(b.pl, w, d.X, d.Y, d.Z, b.pl.Dimension)
	}
}
