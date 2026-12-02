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
}

const botPlanMax = 4096  // blocks in a plan
const botPlanReach = 112 // a plan stays this close to the bot

// BotBuildable: the blocks a plan can have (full cubes, so they look right on the map and need no facing)
var BotBuildable = []byte{4, 5, 1, 3, 17, 20, 45, 35, 24, 12, 13, 48, 47, 49, 82, 80, 87, 88, 89, 41, 42, 57}

func buildable(id byte) bool {
	for _, b := range BotBuildable {
		if b == id {
			return true
		}
	}
	return false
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
		if !buildable(p.Id) || p.Y < 1 || p.Y > 126 || math.Abs(float64(p.X)-x) > botPlanReach || math.Abs(float64(p.Z)-z) > botPlanReach {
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
		if w.IsLoaded(p.X, p.Z, b.PlanDim) && w.GetBlock(p.X, byte(p.Y), p.Z, b.PlanDim).TypeId == p.Id {
			continue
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
	// take it in hand
	inv := pl.Inventory.Items
	slot := -1
	for i := inventory.HotbarStart; i <= inventory.HotbarEnd && slot < 0; i++ {
		if inv[i].TypeId == id {
			slot = i
		}
	}
	for i := inventory.MainInventoryStart; i < inventory.HotbarStart && slot < 0; i++ {
		if inv[i].TypeId == id {
			slot = i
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
	return blockAt(w, t, dim).TypeId == byte(id)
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
	if miss := b.missingFor(left); len(miss) == len(materialsOf(left)) {
		return "", fmt.Errorf("it has none of the blocks: needs %s", formatNeeds(miss))
	}
	b.setTask(BotTask{Kind: "build"})
	b.placed = 0
	b.event("Building (%d blocks to place)", len(left))
	return fmt.Sprintf("Building %d blocks", len(left)), nil
}

func materialsOf(left []PlanBlock) map[int16]int {
	n := map[int16]int{}
	for _, p := range left {
		n[int16(p.Id)]++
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
		b.event("Finished building (%d placed)", b.placed)
		b.setTask(BotTask{})
		return
	}
	f := b.feet()
	var todo []PlanBlock
	blocked := 0
	for _, p := range left {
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
			stop("something's in the way of what's left")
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
	if b.placeBlock(w, t, int16(p.Id), 0) {
		b.placed++
		b.Stats.Placed++
		b.wait = 3 // about 5 blocks a second, like a player
	} else {
		b.failed[t]++
	}
}

// what the page sees
type BuildView struct {
	Ver     int64         `json:"ver"`
	Total   int           `json:"total"`
	Left    int           `json:"left"`
	Needs   []BotItemView `json:"needs"` // per block kind: Count = still needed, Slot = in the bag
	Palette []BotItemView `json:"palette"`
}

func (b *Bot) buildView(w *level.World) BuildView {
	v := BuildView{Ver: b.planVer, Total: len(b.Plan), Needs: []BotItemView{}, Palette: []BotItemView{}}
	for _, id := range BotBuildable {
		have := 0
		if b.pl != nil {
			have = b.bagCount(int16(id))
		}
		v.Palette = append(v.Palette, BotItemView{Id: int16(id), Name: blockName(id), Slot: have})
	}
	if b.pl == nil || b.PlanDim != b.pl.Dimension {
		return v
	}
	left := b.planLeft(w)
	v.Left = len(left)
	for id, n := range materialsOf(left) {
		v.Needs = append(v.Needs, BotItemView{Id: id, Name: itemName(id, 0), Count: byte(min(n, 255)), Slot: b.bagCount(id)})
	}
	sort.Slice(v.Needs, func(i, j int) bool { return v.Needs[i].Id < v.Needs[j].Id })
	return v
}

// PlanCopy: the plan and its version, for the page
func (b *Bot) PlanCopy() ([]PlanBlock, int64) { return append([]PlanBlock{}, b.Plan...), b.planVer }
