package packethandler

// Building. The owner draws a plan on the page (ghost blocks on the map); nothing is built until they tell the bot
// to. Then it places the plan's blocks, lowest first and nearest first, from what's in its bag, through the same
// code as a player's block placement (reach, claims, only into air, the item used up). It stops when it runs out of
// materials or when what's left would float. It can be attacked while it builds: the fight comes first.

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/packet/packets"
)

type PlanBlock struct {
	X  int32 `json:"x"`
	Y  int32 `json:"y"`
	Z  int32 `json:"z"`
	Id byte  `json:"id"`
	M  byte  `json:"m,omitempty"` // its kind (wool colour, wood type...): which stack to take it from
}

const botPlanMax = 4096  // blocks in a plan
const botPlanReach = 112 // a plan stays this close to the bot

// botNoPlace: blocks a plan can't have: they hang on a wall, need special ground, or aren't something you hold
var botNoPlace = map[byte]bool{7: true, 8: true, 9: true, 10: true, 11: true, 26: true, 31: true, 32: true, 34: true,
	36: true, 51: true, 52: true, 55: true, 59: true, 60: true, 62: true, 63: true, 64: true, 65: true, 68: true, 71: true,
	74: true, 75: true, 77: true, 81: true, 83: true, 90: true, 92: true, 93: true, 94: true, 96: true}

// buildable: a block item the bot can put down from its bag in a plan
func buildable(id byte) bool { return id != 0 && id < 97 && !botNoPlace[id] }

// sameBlock: what's in the world counts as the planned block (a lit furnace is still the furnace)
func sameBlock(have, want byte) bool {
	return have == want || want == 61 && have == 62 || want == 73 && have == 74
}

// replaceable: a block can go there (air, or something a placed block simply replaces)
func replaceable(b byte) bool {
	switch b {
	case 0, 31, 32, 37, 38, 78, 8, 9:
		return true
	}
	return false
}

// interactive: clicking it does something else than placing against it (opens, toggles...)
func interactive(b byte) bool {
	switch b {
	case 23, 25, 26, 54, 58, 61, 62, 64, 69, 71, 77, 84, 92, 93, 94, 96:
		return true
	}
	return false
}

// SetPlan replaces the bot's plan (from the page)
func (b *Bot) SetPlan(w *level.World, blocks []PlanBlock) error {
	if len(blocks) > botPlanMax {
		return fmt.Errorf("a plan can have at most %d blocks", botPlanMax)
	}
	x, _, z, dim := b.where()
	seen := map[BlockPos]bool{}
	clean := make([]PlanBlock, 0, len(blocks))
	for _, p := range blocks {
		if (p.Id != 0 && !buildable(p.Id)) || p.Y < 1 || p.Y > 126 || math.Abs(float64(p.X)-x) > botPlanReach || math.Abs(float64(p.Z)-z) > botPlanReach {
			continue
		}
		k := BlockPos{p.X, p.Y, p.Z}
		if !seen[k] {
			seen[k] = true
			clean = append(clean, p)
		}
	}
	b.Plan, b.PlanDim = clean, dim
	b.planVer++
	return nil
}

// planLeft: the plan's blocks that aren't there yet
func (b *Bot) planLeft(w *level.World) []PlanBlock {
	var left []PlanBlock
	for _, p := range b.Plan {
		if w.IsLoaded(p.X, p.Z, b.PlanDim) {
			id := w.GetBlock(p.X, byte(p.Y), p.Z, b.PlanDim).TypeId
			if sameBlock(id, p.Id) || p.Id == 0 && replaceable(id) && id != 8 && id != 9 { // built, or removed
				continue
			}
		}
		left = append(left, p)
	}
	return left
}

// placeBlock puts a block from the bag at t, clicking a plain block next to it, like a player would
func (b *Bot) placeBlock(w *level.World, t BlockPos, id int16, meta uint16) bool {
	pl := b.pl
	dim := pl.Dimension
	if !replaceable(blockAt(w, t, dim).TypeId) {
		return false
	}
	// a block to place it against: X/Y/Z of the clicked block, Face the side the new one goes on
	type side struct {
		off  [3]int32
		face byte
	}
	var against *BlockPos
	var face byte
	for _, s := range []side{{[3]int32{0, -1, 0}, 1}, {[3]int32{0, 0, -1}, 3}, {[3]int32{0, 0, 1}, 2}, {[3]int32{-1, 0, 0}, 5}, {[3]int32{1, 0, 0}, 4}, {[3]int32{0, 1, 0}, 0}} {
		n := t.add(s.off[0], s.off[1], s.off[2])
		nb := blockAt(w, n, dim)
		if nb.TypeId != 0 && !nb.IsFluid() && !replaceable(nb.TypeId) && !interactive(nb.TypeId) && !passableBlock(nb) {
			against, face = &n, s.face
			break
		}
	}
	if against == nil {
		return false
	}
	// take it in hand: the hotbar first, the right kind (colour, wood) if it has it
	inv := pl.Inventory.Items
	slot := -1
	for _, exact := range []bool{true, false} {
		for i := inventory.HotbarStart; i <= inventory.HotbarEnd && slot < 0; i++ {
			if inv[i].TypeId == id && (!exact || inv[i].Metadata == meta) {
				slot = i
			}
		}
		for i := inventory.MainInventoryStart; i < inventory.HotbarStart && slot < 0; i++ {
			if inv[i].TypeId == id && (!exact || inv[i].Metadata == meta) {
				slot = i
			}
		}
	}
	if slot < 0 {
		return false
	}
	if slot >= inventory.HotbarStart {
		pl.HotbarSlot = int16(slot)
	} else {
		inv[slot], inv[pl.HotbarSlot] = inv[pl.HotbarSlot], inv[slot]
	}
	sendEquipmentChangeForHotbarSlot(w, pl)
	held := inv[pl.HotbarSlot]
	b.lookAt(float64(t.X)+0.5, float64(t.Y)+0.5, float64(t.Z)+0.5)
	pl.MovementState.ArmSwing = true
	handlePlaceBlockPacket(pl.Connection, packets.PlaceBlockPacket{X: against.X, Y: byte(against.Y), Z: against.Z, Face: face,
		ItemId: held.TypeId, Amount: held.Count, Damage: int16(held.Metadata)}, w, pl)
	return sameBlock(blockAt(w, t, dim).TypeId, byte(id))
}

// canReachToPlace: standing at feet, the bot can place at t (close enough, and not where it stands)
func canReachToPlace(feet, t BlockPos) bool {
	if t == feet || t == feet.add(0, 1, 0) {
		return false
	}
	dx, dy, dz := float64(t.X)+0.5-(float64(feet.X)+0.5), float64(t.Y)+0.5-(float64(feet.Y)+1.6), float64(t.Z)+0.5-(float64(feet.Z)+0.5)
	return dx*dx+dy*dy+dz*dz <= 4.3*4.3
}

// hasSupport: something next to t to place it against
func hasSupport(w *level.World, t BlockPos, dim int32) bool {
	for _, d := range sixSides {
		nb := blockAt(w, t.add(d[0], d[1], d[2]), dim)
		if nb.TypeId != 0 && !nb.IsFluid() && !replaceable(nb.TypeId) && !interactive(nb.TypeId) && !passableBlock(nb) {
			return true
		}
	}
	return false
}

// Build: start building the plan
func (b *Bot) Build(w *level.World) (string, error) {
	if len(b.Plan) == 0 {
		return "", fmt.Errorf("draw something to build first (Build on the map)")
	}
	if b.PlanDim != b.pl.Dimension {
		return "", fmt.Errorf("the plan is in another dimension")
	}
	left := b.planLeft(w)
	if len(left) == 0 {
		return "", fmt.Errorf("it's all built already")
	}
	if mats := materialsOf(left); len(mats) > 0 && len(b.missingFor(left)) == len(mats) && !hasRemovals(left) {
		miss := b.missingFor(left)
		return "", fmt.Errorf("it has none of the blocks: needs %s", formatNeeds(miss))
	}
	b.setTask(BotTask{Kind: "build"})
	b.placed = 0
	b.event("Building (%d blocks to do)", len(left))
	return fmt.Sprintf("Building %d blocks", len(left)), nil
}

func materialsOf(left []PlanBlock) map[int16]int {
	n := map[int16]int{}
	for _, p := range left {
		if p.Id != 0 { // removing needs no materials
			n[int16(p.Id)]++
		}
	}
	return n
}

// missingFor: what the bag lacks for these blocks
func (b *Bot) missingFor(left []PlanBlock) map[int16]int {
	miss := map[int16]int{}
	for id, n := range materialsOf(left) {
		if have := b.bagCount(id); have < n {
			miss[id] = n - have
		}
	}
	return miss
}

func formatNeeds(n map[int16]int) string {
	var parts []string
	for id, k := range n {
		parts = append(parts, fmt.Sprintf("%d %s", k, itemName(id, 0)))
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

// doBuild places one block at a time: lowest layer first, nearest first, from what's in the bag
func (b *Bot) doBuild(w *level.World) {
	dim := b.pl.Dimension
	left := b.planLeft(w)
	stop := func(why string) {
		b.event("Stopped building: %s (%d placed)", why, b.placed)
		b.setTask(BotTask{})
	}
	if len(left) == 0 {
		b.event("Finished building (%d placed or taken away)", b.placed)
		b.setTask(BotTask{})
		if hasRemovals(b.Plan) { // pick up what the removed blocks dropped
			b.setTask(BotTask{Kind: "collect"})
			b.collected = b.bagTotal()
		}
		return
	}
	f := b.feet()
	// first take away what's marked for removal, top down (so nothing falls on it)
	var removals []BlockPos
	blocked := 0
	for _, p := range left {
		if t := (BlockPos{p.X, p.Y, p.Z}); p.Id == 0 {
			if b.mayRemove(w, t) == "" && b.failed[t] < 3 {
				removals = append(removals, t)
			} else {
				blocked++
			}
		}
	}
	if len(removals) > 0 {
		sort.Slice(removals, func(i, j int) bool {
			if removals[i].Y != removals[j].Y {
				return removals[i].Y > removals[j].Y
			}
			return abs32(removals[i].X-f.X)+abs32(removals[i].Z-f.Z) < abs32(removals[j].X-f.X)+abs32(removals[j].Z-f.Z)
		})
		t := removals[0]
		b.status = fmt.Sprintf("Building: removing, %d left", len(left))
		if !reachToDig(w, f, t, dim) {
			if b.walkTo(w, func(q BlockPos) bool { return reachToDig(w, q, t, dim) }, t) == navFailed {
				b.failed[t]++
			}
			return
		}
		if b.removeAt(w, t) {
			b.placed++
			b.wait = 3
		}
		return
	}
	var todo []PlanBlock
	for _, p := range left {
		if p.Id == 0 {
			continue
		}
		t := BlockPos{p.X, p.Y, p.Z}
		switch {
		case !replaceable(blockAt(w, t, dim).TypeId), b.failed[t] >= 3:
			blocked++ // something else is there, or it couldn't get there
		case b.bagCount(int16(p.Id)) == 0:
		case !hasSupport(w, t, dim):
		default:
			todo = append(todo, p)
		}
	}
	if len(todo) == 0 {
		if miss := b.missingFor(left); len(miss) > 0 {
			stop("out of materials, needs " + formatNeeds(miss))
		} else if blocked == len(left) {
			stop("what's left is in the way, or blocks it may not remove (only natural ones and its own)")
		} else {
			stop("what's left would float (nothing to place it against)")
		}
		return
	}
	sort.Slice(todo, func(i, j int) bool {
		if todo[i].Y != todo[j].Y {
			return todo[i].Y < todo[j].Y
		}
		di := abs32(todo[i].X-f.X) + abs32(todo[i].Z-f.Z)
		dj := abs32(todo[j].X-f.X) + abs32(todo[j].Z-f.Z)
		return di < dj
	})
	p := todo[0]
	t := BlockPos{p.X, p.Y, p.Z}
	b.status = fmt.Sprintf("Building: %d left", len(left))
	if !canReachToPlace(f, t) {
		switch b.walkTo(w, func(q BlockPos) bool { return canReachToPlace(q, t) }, t) {
		case navFailed:
			b.failed[t]++
		}
		return
	}
	b.anim = "mine"
	if b.placeBlock(w, t, int16(p.Id), uint16(p.M)) {
		b.markBuilt(t)
		b.placed++
		b.Stats.Placed++
		b.wait = 3 // about 5 blocks a second, like a player
	} else {
		b.failed[t]++
	}
}

// what the page sees
type BuildView struct {
	Ver    int64         `json:"ver"`
	Total  int           `json:"total"`
	Left   int           `json:"left"`
	Needs  []BotItemView `json:"needs"`  // per block kind: Count = still needed, Slot = in the bag
	Remove int           `json:"remove"` // blocks still to take away
}

func (b *Bot) buildView(w *level.World) BuildView {
	v := BuildView{Ver: b.planVer, Total: len(b.Plan), Needs: []BotItemView{}}
	if b.pl == nil || b.PlanDim != b.pl.Dimension {
		return v
	}
	left := b.planLeft(w)
	v.Left = len(left)
	for _, p := range left {
		if p.Id == 0 {
			v.Remove++
		}
	}
	for id, n := range materialsOf(left) {
		v.Needs = append(v.Needs, BotItemView{Id: id, Name: itemName(id, 0), Count: byte(min(n, 255)), Slot: b.bagCount(id)})
	}
	sort.Slice(v.Needs, func(i, j int) bool { return v.Needs[i].Id < v.Needs[j].Id })
	return v
}

// PlanCopy: the plan and its version, for the page
func (b *Bot) PlanCopy() ([]PlanBlock, int64) { return append([]PlanBlock{}, b.Plan...), b.planVer }

// ---------------------------------------------------------------- removing blocks

// builtSet: the blocks this bot placed itself (it may take those away again)
func (b *Bot) builtSet() map[BlockPos]bool {
	if b.built == nil {
		b.built = map[BlockPos]bool{}
		for _, p := range b.Built {
			b.built[p] = true
		}
	}
	return b.built
}

func (b *Bot) markBuilt(p BlockPos) {
	if s := b.builtSet(); len(s) < 50000 {
		s[p] = true
	}
}

// natural small things it may clear away (plants, snow)
var botClearable = map[byte]bool{6: true, 18: true, 31: true, 32: true, 37: true, 38: true, 39: true, 40: true, 78: true, 81: true, 83: true}

// mayRemove: why the bot may not remove the block at p ("" = it may). Natural blocks and blocks it built itself
// only, so the page can't be used to take apart other people's builds.
func (b *Bot) mayRemove(w *level.World, p BlockPos) string {
	dim := b.pl.Dimension
	blk := blockAt(w, p, dim)
	switch {
	case blk.TypeId == 0:
		return "there's nothing there"
	case blk.IsFluid():
		return "it can't pick up water or lava"
	case blk.TypeId == 7:
		return "bedrock can't be broken"
	case (interactive(blk.TypeId) || blk.TypeId == 52 || blk.TypeId == 63 || blk.TypeId == 68) && !(b.builtSet()[p] && containerEmpty(w, p, dim)):
		return "it leaves chests, furnaces, doors, signs and the like alone (unless it put them there and they're empty)"
	case p.Y < 1 || p.Y > 126:
		return "that's out of reach"
	case w.IsClaimed(p.X, p.Y, p.Z, dim):
		return "that block is in a claim"
	}
	for _, d := range sixSides {
		if isLiquid(w, p.add(d[0], d[1], d[2]), dim) {
			return "there's water or lava next to it"
		}
	}
	if botCanMine(blk.TypeId) || botClearable[blk.TypeId] || b.builtSet()[p] {
		return ""
	}
	return "it only removes natural blocks and blocks it built itself"
}

// keep: blocks it won't dig through on its way: what it built, and what the plan wants where it is
func (b *Bot) keep(p BlockPos) bool {
	if b.builtSet()[p] {
		return true
	}
	if b.Task.Kind == "build" {
		for _, q := range b.Plan {
			if q.Id != 0 && q.X == p.X && q.Y == p.Y && q.Z == p.Z {
				return true
			}
		}
	}
	return false
}

// pillarBlock: a common block it can jump up on (0: none in the bag)
func (b *Bot) pillarBlock() int16 {
	for _, id := range []int16{3, 4, 87, 1} {
		if b.bagCount(id) > 0 {
			return id
		}
	}
	return 0
}

func (b *Bot) pathOpts() pathOpts { return pathOpts{keep: b.keep, pillar: b.pillarBlock() != 0} }

// containerEmpty: nothing would spill out of the block at p (true for anything that isn't a chest or furnace)
func containerEmpty(w *level.World, p BlockPos, dim int32) bool {
	var items []inventory.Item
	if c := w.GetChest(p.X, p.Y, p.Z, dim); c != nil {
		items = c.Items
	} else if f := w.GetFurnace(p.X, p.Y, p.Z, dim); f != nil {
		items = f.Items
	}
	for _, it := range items {
		if it.TypeId > 0 && it.Count > 0 {
			return false
		}
	}
	return true
}

// reachToDig: standing at feet, the bot can mine t (close enough, not where it stands, and not its own floor over a drop)
func reachToDig(w *level.World, feet, t BlockPos, dim int32) bool {
	if t == feet || t == feet.add(0, 1, 0) {
		return false
	}
	if t == feet.add(0, -1, 0) {
		return solidGround(blockAt(w, t.add(0, -1, 0), dim))
	}
	return canReachToPlace(feet, t)
}

// removeAt works on removing the block at t; true once it's gone
func (b *Bot) removeAt(w *level.World, t BlockPos) bool {
	blk := blockAt(w, t, b.pl.Dimension)
	if blk.TypeId == 0 {
		return true
	}
	if passableBlock(blk) { // a flower, snow...: one hit
		b.lookAt(float64(t.X)+0.5, float64(t.Y)+0.5, float64(t.Z)+0.5)
		handleMineBlockPacket(b.pl.Connection, packets.MineBlockPacket{Status: 0, X: t.X, Y: byte(t.Y), Z: t.Z, Face: 1}, w, b.pl)
		handleMineBlockPacket(b.pl.Connection, packets.MineBlockPacket{Status: 2, X: t.X, Y: byte(t.Y), Z: t.Z, Face: 1}, w, b.pl)
		delete(b.builtSet(), t)
		return true
	}
	if b.digAt(w, t) {
		delete(b.builtSet(), t)
		return true
	}
	return false
}

// Dig: the order to mine one particular block
func (b *Bot) Dig(w *level.World, t BlockPos) (string, error) {
	if why := b.mayRemove(w, t); why != "" {
		if !exposed(w, t, b.pl.Dimension) { // (no hints about what's inside the rock)
			return "", fmt.Errorf("it can't mine that one")
		}
		return "", fmt.Errorf("%s", why)
	}
	x, _, z, _ := b.where()
	if math.Hypot(float64(t.X)-x, float64(t.Z)-z) > 64 {
		return "", fmt.Errorf("that's too far, pick something within 64 blocks")
	}
	resume := b.Task
	b.setTask(BotTask{Kind: "dig", Goal: t})
	if resume.Kind == "mine" || resume.Kind == "build" {
		b.resume = &resume
	}
	b.event("Going to mine the %s at %d %d %d", b.seenName(w, t), t.X, t.Y, t.Z)
	return "Going to mine it", nil
}

// doDig: the task part of mining one block
func (b *Bot) doDig(w *level.World) {
	t := b.Task.Goal
	finish := func() {
		resume := b.resume
		b.setTask(BotTask{})
		if resume != nil {
			b.setTask(*resume)
		}
	}
	if b.Task.Block == 1 { // mined: step onto the spot so what it dropped is picked up
		b.Task.Done++
		b.status = "Picking it up"
		on := func(f BlockPos) bool { return f.X == t.X && f.Z == t.Z && f.Y-t.Y <= 1 && t.Y-f.Y <= 2 }
		if b.Task.Done > 80 || on(b.feet()) && b.Task.Done > 15 {
			finish()
		} else if !on(b.feet()) && b.walkTo(w, on, t) == navFailed {
			finish() // (it can't stand there: whatever fell stays)
		}
		return
	}
	if blockAt(w, t, b.pl.Dimension).TypeId == 0 {
		finish()
		return
	}
	if why := b.mayRemove(w, t); why != "" {
		if !exposed(w, t, b.pl.Dimension) {
			why = "it can't mine that one"
		}
		b.event("Left the block at %d %d %d: %s", t.X, t.Y, t.Z, why)
		finish()
		return
	}
	name := b.seenName(w, t)
	b.status = "Mining the " + name
	if !reachToDig(w, b.feet(), t, b.pl.Dimension) {
		if b.walkTo(w, func(q BlockPos) bool { return reachToDig(w, q, t, b.pl.Dimension) }, t) == navFailed {
			b.event("Couldn't get to the %s at %d %d %d", name, t.X, t.Y, t.Z)
			finish()
		}
		return
	}
	blk := blockAt(w, t, b.pl.Dimension).TypeId
	if b.removeAt(w, t) {
		b.event("Mined the %s at %d %d %d", blockName(blk), t.X, t.Y, t.Z)
		b.Task.Block, b.Task.Done = 1, 0
		b.clearNav()
	}
}

// seenName: what the block at t is, if it can be seen (touches air); inside the rock it's just "block", so
// digging orders can't be used as an x-ray
func (b *Bot) seenName(w *level.World, t BlockPos) string {
	if !exposed(w, t, b.pl.Dimension) {
		return "block"
	}
	return blockName(blockAt(w, t, b.pl.Dimension).TypeId)
}

// Place: the order to put the block it holds at t (one block, without a plan)
func (b *Bot) Place(w *level.World, t BlockPos) (string, error) {
	held := b.pl.Inventory.Items[b.pl.HotbarSlot]
	if held.TypeId <= 0 || held.TypeId > 255 || !buildable(byte(held.TypeId)) {
		return "", fmt.Errorf("it isn't holding a block it can put down")
	}
	dim := b.pl.Dimension
	switch {
	case t.Y < 1 || t.Y > 126:
		return "", fmt.Errorf("that's out of reach")
	case !replaceable(blockAt(w, t, dim).TypeId):
		return "", fmt.Errorf("there's something there already")
	case !hasSupport(w, t, dim):
		return "", fmt.Errorf("there's nothing there to put it against")
	case w.IsClaimed(t.X, t.Y, t.Z, dim):
		return "", fmt.Errorf("that's in a claim")
	}
	x, _, z, _ := b.where()
	if math.Hypot(float64(t.X)-x, float64(t.Z)-z) > 64 {
		return "", fmt.Errorf("that's too far, pick somewhere within 64 blocks")
	}
	resume := b.Task
	b.setTask(BotTask{Kind: "place", Goal: t, Block: byte(held.TypeId), Want: int(held.Metadata)})
	if resume.Kind == "mine" || resume.Kind == "build" {
		b.resume = &resume
	}
	return "Going to put it there", nil
}

// doPlace: the task part of placing one block
func (b *Bot) doPlace(w *level.World) {
	t, id, dim := b.Task.Goal, int16(b.Task.Block), b.pl.Dimension
	name := itemName(id, uint16(b.Task.Want))
	finish := func(why string, args ...any) {
		if why != "" {
			b.event(why, args...)
		}
		resume := b.resume
		b.setTask(BotTask{})
		if resume != nil {
			b.setTask(*resume)
		}
	}
	if !replaceable(blockAt(w, t, dim).TypeId) {
		finish("Something is already at %d %d %d", t.X, t.Y, t.Z)
		return
	}
	if b.bagCount(id) == 0 {
		finish("It has no %s left", name)
		return
	}
	b.status = "Going to put down " + name
	if !canReachToPlace(b.feet(), t) {
		if b.walkTo(w, func(q BlockPos) bool { return canReachToPlace(q, t) }, t) == navFailed {
			finish("Couldn't get to %d %d %d", t.X, t.Y, t.Z)
		}
		return
	}
	b.anim = "mine"
	if b.placeBlock(w, t, id, uint16(b.Task.Want)) {
		b.markBuilt(t)
		b.Stats.Placed++
		b.wait = 3
		finish("Put down %s at %d %d %d", name, t.X, t.Y, t.Z)
	} else {
		finish("Couldn't put %s at %d %d %d", name, t.X, t.Y, t.Z)
	}
}

// ---------------------------------------------------------------- doors and beds by hand

// UseDoor: the order to open or close the wooden door at t
func (b *Bot) UseDoor(w *level.World, t BlockPos) (string, error) {
	if blockAt(w, t, b.pl.Dimension).TypeId != 64 {
		return "", fmt.Errorf("that's not a wooden door (iron doors need redstone)")
	}
	resume := b.Task
	b.setTask(BotTask{Kind: "door", Goal: t})
	if resume.Kind == "mine" || resume.Kind == "build" {
		b.resume = &resume
	}
	return "Going to the door", nil
}

func (b *Bot) doDoor(w *level.World) {
	t, dim := b.Task.Goal, b.pl.Dimension
	finish := func() {
		resume := b.resume
		b.setTask(BotTask{})
		if resume != nil {
			b.setTask(*resume)
		}
	}
	if blockAt(w, t, dim).TypeId != 64 {
		finish()
		return
	}
	near := func(q BlockPos) bool { return canReachToPlace(q, t) && !(q.X == t.X && q.Z == t.Z) }
	if !near(b.feet()) {
		b.status = "Going to the door"
		if b.walkTo(w, near, t) == navFailed {
			b.event("Couldn't get to the door")
			finish()
		}
		return
	}
	b.lookAt(float64(t.X)+0.5, float64(t.Y)+0.5, float64(t.Z)+0.5)
	b.pl.MovementState.ArmSwing = true
	interactWithDoor(b.pl, w, t.X, t.Y, t.Z, dim)
	if doorOpen(w, t, dim) {
		b.event("Opened the door")
	} else {
		b.event("Closed the door")
	}
	b.wait = 5
	finish()
}

// Sleep: the order to go to bed at night: the bed at t, or the nearest one within 32 blocks
func (b *Bot) Sleep(w *level.World, t *BlockPos) (string, error) {
	dim := b.pl.Dimension
	if !w.IsNight() {
		return "", fmt.Errorf("it can only sleep at night")
	}
	if dim != 0 {
		return "", fmt.Errorf("beds only work in the overworld")
	}
	if combat.byPlayer[b.pl.GetEntityId()] != nil {
		return "", fmt.Errorf("not in the middle of a fight")
	}
	var bed BlockPos
	if t != nil {
		if blockAt(w, *t, dim).TypeId != 26 {
			return "", fmt.Errorf("that's not a bed")
		}
		bed = *t
	} else {
		p, ok := b.nearBlock(w, 32, nil, 26)
		if !ok {
			return "", fmt.Errorf("there's no bed nearby (craft one: 3 wool and 3 planks)")
		}
		bed = p
	}
	resume := b.Task
	b.setTask(BotTask{Kind: "sleep", Goal: bed})
	if resume.Kind == "mine" || resume.Kind == "build" || resume.Kind == "area" {
		b.resume = &resume
	}
	b.event("Going to bed")
	return "Going to bed", nil
}

// doSleep walks to the bed and lies down; in the morning (or if something attacks it) it gets up again
func (b *Bot) doSleep(w *level.World) {
	t, dim, pl := b.Task.Goal, b.pl.Dimension, b.pl
	if b.asleep {
		inFight := combat.byPlayer[pl.GetEntityId()] != nil
		if w.IsNight() && blockAt(w, t, dim).TypeId == 26 && !inFight {
			b.status, b.anim = "Sleeping", "sleep"
			return
		}
		b.wakeUp(w)
		if inFight {
			b.event("Woken up by a fight")
		} else {
			b.event("Good morning")
		}
		resume := b.resume
		b.setTask(BotTask{})
		if resume != nil {
			b.setTask(*resume)
		}
		return
	}
	if !w.IsNight() || blockAt(w, t, dim).TypeId != 26 {
		b.setTask(BotTask{})
		return
	}
	near := func(q BlockPos) bool { return canReachToPlace(q, t) }
	if !near(b.feet()) {
		b.status = "Going to bed"
		if b.walkTo(w, near, t) == navFailed {
			b.event("Couldn't get to the bed")
			b.setTask(BotTask{})
		}
		return
	}
	blk := blockAt(w, t, dim)
	if !interactWithBed(&blk, w, pl, packets.PlaceBlockPacket{X: t.X, Y: byte(t.Y), Z: t.Z, Face: 1}) {
		b.event("Couldn't lie down")
		b.setTask(BotTask{})
		return
	}
	b.asleep, b.awakeAt = true, b.feet()
	b.place(float64(pl.BedX)+0.5, float64(pl.BedY)+0.5625, float64(pl.BedZ)+0.5) // (lying on it)
	bed := BlockPos{pl.BedX, int32(pl.BedY), pl.BedZ}
	b.BedSpawn = &bed
	b.event("Went to bed: it'll come back here when it dies")
}

// wakeUp: out of bed, back where it stood
func (b *Bot) wakeUp(w *level.World) {
	if !b.asleep {
		return
	}
	b.asleep = false
	w.RemoveSleeper(b.pl)
	b.pl.MovementState.GotUp = true
	f := b.awakeAt
	if !standable(w, f, b.pl.Dimension) {
		if g, ok := groundAt(w, f.X, f.Z, f.Y, b.pl.Dimension); ok {
			f = g
		}
	}
	b.place(float64(f.X)+0.5, float64(f.Y), float64(f.Z)+0.5)
}

// ---------------------------------------------------------------- mining an area

const botAreaMax = 4096 // blocks in one area

// MineArea: dig out the box between two corners. The order is a lawnmower sweep (boustrophedon): the top layer
// first, so nothing falls into what it dug and it always stands on the layer it works on; in a layer row by row
// along the longer side, every other row the other way round, so the next block is always next to the last one.
func (b *Bot) MineArea(w *level.World, a, c BlockPos) (string, error) {
	lo := BlockPos{min(a.X, c.X), max(1, min(a.Y, c.Y)), min(a.Z, c.Z)}
	hi := BlockPos{max(a.X, c.X), min(126, max(a.Y, c.Y)), max(a.Z, c.Z)}
	sx, sy, sz := int(hi.X-lo.X+1), int(hi.Y-lo.Y+1), int(hi.Z-lo.Z+1)
	if sy < 1 || sx*sy*sz > botAreaMax {
		return "", fmt.Errorf("that's too big: at most %d blocks at a time", botAreaMax)
	}
	x, _, z, _ := b.where()
	if math.Hypot(float64(lo.X+hi.X)/2-x, float64(lo.Z+hi.Z)/2-z) > 64 {
		return "", fmt.Errorf("that's too far, pick somewhere within 64 blocks")
	}
	alongX := sx >= sz // rows run along the longer side
	var order []BlockPos
	for y := hi.Y; y >= lo.Y; y-- {
		rows, cols := sz, sx
		if !alongX {
			rows, cols = sx, sz
		}
		for r := 0; r < rows; r++ {
			for k := 0; k < cols; k++ {
				c := k
				if (r+int(hi.Y-y)*rows)%2 == 1 { // every other row backwards (and on, from where the last layer ended)
					c = cols - 1 - k
				}
				p := BlockPos{lo.X + int32(c), y, lo.Z + int32(r)}
				if !alongX {
					p = BlockPos{lo.X + int32(r), y, lo.Z + int32(c)}
				}
				order = append(order, p)
			}
		}
	}
	solid := 0
	for _, p := range order {
		if !replaceable(blockAt(w, p, b.pl.Dimension).TypeId) {
			solid++
		}
	}
	if solid == 0 {
		return "", fmt.Errorf("there's nothing to mine there")
	}
	resume := b.Task
	b.mineArea, b.areaLo, b.areaHi = order, lo, hi
	b.setTask(BotTask{Kind: "area", Want: solid})
	if resume.Kind == "mine" || resume.Kind == "build" {
		b.resume = &resume
	}
	b.event("Mining an area of %d x %d x %d (%d blocks)", sx, sz, sy, solid)
	return fmt.Sprintf("Mining %d blocks", solid), nil
}

// doArea works through the area in its order; Slot is how far it got, Done what it mined
func (b *Bot) doArea(w *level.World) {
	t, dim := &b.Task, b.pl.Dimension
	finish := func() {
		left := 0
		for _, p := range b.mineArea[min(t.Slot, len(b.mineArea)):] {
			if !replaceable(blockAt(w, p, dim).TypeId) {
				left++
			}
		}
		if left > 0 {
			b.event("Mined %d blocks of the area; %d left (not natural, next to water or lava, or out of reach)", t.Done, left)
		} else {
			b.event("Mined out the area (%d blocks)", t.Done)
		}
		resume := b.resume
		b.mineArea = nil
		b.setTask(BotTask{Kind: "collect"}) // what it dropped
		b.collected = b.bagTotal()
		b.resume = resume
	}
	if b.invFull() {
		if b.Home != nil {
			b.event("Bag is full, heading home")
			resume := *t
			b.setTask(BotTask{Kind: "deposit"})
			b.resume = &resume
			return
		}
		b.event("Bag is full and there's no home chest, stopping")
		finish()
		return
	}
	// the next block still there that it may take
	for t.Slot < len(b.mineArea) {
		p := b.mineArea[t.Slot]
		if !replaceable(blockAt(w, p, dim).TypeId) && b.mayRemove(w, p) == "" && b.failed[p] < 3 {
			break
		}
		t.Slot++
	}
	if t.Slot >= len(b.mineArea) {
		finish()
		return
	}
	p := b.mineArea[t.Slot]
	b.status = fmt.Sprintf("Mining the area (%d of %d)", t.Done, t.Want)
	if !reachToDig(w, b.feet(), p, dim) {
		if b.walkTo(w, func(q BlockPos) bool { return reachToDig(w, q, p, dim) }, p) == navFailed {
			b.failed[p] += 3
		}
		return
	}
	if b.removeAt(w, p) {
		t.Done++
		t.Slot++
	}
}

// AreaView: the area it's mining, for the page
type AreaView struct {
	Lo   BlockPos `json:"lo"`
	Hi   BlockPos `json:"hi"`
	Done int      `json:"done"`
	Want int      `json:"want"`
}

func (b *Bot) areaView() *AreaView {
	if b.mineArea == nil {
		return nil
	}
	t := b.Task
	if t.Kind != "area" && (b.resume == nil || b.resume.Kind != "area") {
		return nil
	}
	if t.Kind != "area" {
		t = *b.resume
	}
	return &AreaView{Lo: b.areaLo, Hi: b.areaHi, Done: t.Done, Want: t.Want}
}

func hasRemovals(left []PlanBlock) bool {
	for _, p := range left {
		if p.Id == 0 {
			return true
		}
	}
	return false
}
