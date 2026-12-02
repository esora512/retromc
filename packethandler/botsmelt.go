package packethandler

// Smelting for bots: it puts what's to be smelted and enough fuel into a furnace nearby (or puts its own furnace
// down, and picks it up again after), waits next to it and takes out what comes out. The furnace does the work, the
// same as for a player, so it takes 10 seconds an item.

import (
	"fmt"
	"math"
	"sort"

	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
)

// botFuels: what it burns, best first (never the thing it's smelting)
var botFuels = []int16{263, 17, 5, 280, 6}

const smeltTicks = 200 // a furnace needs this long per item

// fuelFor: the fuel it would use for n items of input, and how many of them it needs
func (b *Bot) fuelFor(input int16, n int) (int16, int) {
	for _, f := range botFuels {
		if f == input {
			continue
		}
		have, burn := b.bagCount(f), inventory.FuelBurnTime(f)
		if have == 0 || burn == 0 {
			continue
		}
		return f, min(have, (n*smeltTicks+burn-1)/burn)
	}
	return 0, 0
}

// smeltable: how many items of input the fuel in its bag can smelt
func (b *Bot) smeltable(input int16) int {
	f, k := b.fuelFor(input, 64*36)
	if f == 0 {
		return 0
	}
	return min(b.bagCount(input), k*inventory.FuelBurnTime(f)/smeltTicks)
}

// nearBlock finds the nearest block of one of ids within r blocks (and 6 up or down) where ok says yes
func (b *Bot) nearBlock(w *level.World, r int32, ok func(BlockPos) bool, ids ...byte) (BlockPos, bool) {
	f, dim := b.feet(), b.pl.Dimension
	best, found := int32(math.MaxInt32), BlockPos{}
	for y := max(1, f.Y-6); y <= min(126, f.Y+6); y++ {
		for z := f.Z - r; z <= f.Z+r; z++ {
			for x := f.X - r; x <= f.X+r; x++ {
				if !w.IsLoaded(x, z, dim) {
					continue
				}
				id := w.GetBlock(x, byte(y), z, dim).TypeId
				for _, want := range ids {
					p := BlockPos{x, y, z}
					if id == want && (ok == nil || ok(p)) {
						if d := abs32(x-f.X) + abs32(y-f.Y) + abs32(z-f.Z); d < best {
							best, found = d, p
						}
					}
				}
			}
		}
	}
	return found, best != math.MaxInt32
}

// furnaceFree: nothing of anyone else's in it (or only more of what it's making), and not in someone's claim
func (b *Bot) furnaceFree(w *level.World, p BlockPos, input int16) bool {
	f := w.GetFurnace(p.X, p.Y, p.Z, b.pl.Dimension)
	if f == nil || len(f.Items) < 3 {
		return false
	}
	if owner, ok := w.ClaimOwner(p.X, p.Y, p.Z, b.pl.Dimension); ok && owner != b.Owner {
		return false
	}
	in, out := f.Items[0], f.Items[2]
	return (in.TypeId <= 0 || in.Count == 0) && (out.TypeId <= 0 || out.Count == 0 || out.TypeId == inventory.SmeltsTo(input))
}

// Smelt: the order
func (b *Bot) Smelt(w *level.World, input int16, n int) (string, error) {
	if !inventory.IsSmeltable(input) {
		return "", fmt.Errorf("that doesn't smelt into anything")
	}
	if b.bagCount(input) == 0 {
		return "", fmt.Errorf("it has no %s", itemName(input, 0))
	}
	can := b.smeltable(input)
	if can == 0 {
		return "", fmt.Errorf("it needs fuel: coal, logs, planks or sticks")
	}
	n = min(max(n, 1), can, 64)
	if _, ok := b.nearBlock(w, 24, func(p BlockPos) bool { return b.furnaceFree(w, p, input) }, 61, 62); !ok && b.bagCount(61) == 0 {
		return "", fmt.Errorf("there's no free furnace nearby (craft one: 8 cobblestone)")
	}
	resume := b.Task
	b.setTask(BotTask{Kind: "smelt", Slot: int(input), Want: n})
	if resume.Kind == "mine" || resume.Kind == "build" {
		b.resume = &resume
	}
	b.event("Going to smelt %d %s", n, itemName(input, 0))
	return fmt.Sprintf("Going to smelt %d %s", n, itemName(input, 0)), nil
}

// doSmelt: the task part. Goal is the furnace once it has one; Done counts what it took out; Block 1: loaded.
func (b *Bot) doSmelt(w *level.World) {
	input, dim := int16(b.Task.Slot), b.pl.Dimension
	out := inventory.SmeltsTo(input)
	finish := func(why string) {
		if why != "" {
			b.event("%s", why)
		}
		b.stationDone(w)
	}
	if b.Task.Block == 0 { // find the furnace and fill it
		t, ok := b.nearBlock(w, 24, func(p BlockPos) bool { return b.furnaceFree(w, p, input) }, 61, 62)
		if !ok {
			if b.bagCount(61) == 0 || !b.placeOwn(w, 61) {
				finish("Couldn't find or put down a furnace")
			}
			return
		}
		b.status = "Going to the furnace"
		if !touchingOrNear(b.feet(), t) {
			if b.walkTo(w, func(p BlockPos) bool { return touchingOrNear(p, t) }, t) == navFailed {
				finish("Couldn't get to the furnace")
			}
			return
		}
		f := w.GetFurnace(t.X, t.Y, t.Z, dim)
		fuel, k := b.fuelFor(input, b.Task.Want)
		n := min(b.Task.Want, b.bagCount(input))
		if fuel == 0 || n == 0 {
			finish("Ran out of things to smelt or fuel")
			return
		}
		if f.Items[1].TypeId > 0 && f.Items[1].Count > 0 && f.Items[1].TypeId != fuel {
			k = 0 // someone's fuel is already in: it burns that
		}
		b.lookAt(float64(t.X)+0.5, float64(t.Y)+0.5, float64(t.Z)+0.5)
		b.takeFromBag(input, n)
		f.Items[0] = inventory.NewItem(input, byte(n), 0)
		if k > 0 {
			b.takeFromBag(fuel, k)
			f.Items[1] = inventory.NewItem(fuel, byte(int(max(f.Items[1].Count, 0))+k), 0)
		}
		w.FurnaceSlotChanged(f, 0)
		w.FurnaceSlotChanged(f, 1)
		w.MarkContainerChanged(t.X, t.Z, dim)
		sendEquipmentChangeForHotbarSlot(w, b.pl)
		b.Task.Goal, b.Task.Block, b.Task.Want, b.Task.Done = t, 1, n, 0
		b.wait = 0
		return
	}
	t := b.Task.Goal
	f := w.GetFurnace(t.X, t.Y, t.Z, dim)
	if f == nil {
		finish("The furnace is gone")
		return
	}
	if !touchingOrNear(b.feet(), t) { // pushed away: back to it
		if b.walkTo(w, func(p BlockPos) bool { return touchingOrNear(p, t) }, t) == navFailed {
			finish("Couldn't get back to the furnace")
		}
		return
	}
	if o := &f.Items[2]; o.TypeId == out && o.Count > 0 { // take out what's done
		got := *o
		left := got
		b.pl.Inventory.PickupItem(&left)
		b.Task.Done += int(got.Count - left.Count)
		*o = left
		if o.Count == 0 {
			*o = inventory.EmptyItem()
		}
		w.FurnaceSlotChanged(f, 2)
		w.MarkContainerChanged(t.X, t.Z, dim)
		if left.Count > 0 {
			finish("Its bag is full: the rest waits in the furnace")
			return
		}
	}
	b.status = fmt.Sprintf("Smelting %s: %d of %d", itemName(input, 0), b.Task.Done, b.Task.Want)
	b.anim = ""
	b.lookAt(float64(t.X)+0.5, float64(t.Y)+0.5, float64(t.Z)+0.5)
	if in := f.Items[0]; in.TypeId != input || in.Count == 0 {
		finish(fmt.Sprintf("Smelted %d %s", b.Task.Done, itemName(out, 0)))
		return
	}
	if !f.IsBurning && (f.Items[1].TypeId <= 0 || f.Items[1].Count == 0) { // out of fuel: take the rest back
		rest := f.Items[0]
		b.pl.Inventory.PickupItem(&rest)
		f.Items[0] = rest
		if rest.Count == 0 {
			f.Items[0] = inventory.EmptyItem()
		}
		w.FurnaceSlotChanged(f, 0)
		finish(fmt.Sprintf("Ran out of fuel (smelted %d %s)", b.Task.Done, itemName(out, 0)))
	}
}

// stationDone ends a craft or smelt job: it picks up the table or furnace it put down for it, then goes back to
// what it was doing before
func (b *Bot) stationDone(w *level.World) {
	dim := b.pl.Dimension
	own, resume := b.ownStation, b.resume
	b.setTask(BotTask{})
	b.ownStation = nil
	if own != nil && w.GetBlock(own.X, byte(own.Y), own.Z, dim).TypeId != 58 && !b.hasPickaxe() {
		own = nil // without a pickaxe a furnace breaks into nothing: it stays
	}
	if own != nil && b.mayRemove(w, *own) == "" {
		name := "crafting table"
		if w.GetBlock(own.X, byte(own.Y), own.Z, dim).TypeId != 58 {
			name = "furnace"
		}
		b.event("Picking its %s back up", name)
		b.setTask(BotTask{Kind: "dig", Goal: *own})
		b.resume = resume // (the dig goes back to it when it's done)
	} else if resume != nil {
		b.setTask(*resume)
	}
}

func (b *Bot) hasPickaxe() bool {
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		if kind, _ := toolOf(b.pl.Inventory.Items[i].TypeId); kind == "pickaxe" {
			return true
		}
	}
	return false
}

// placeOwn: it carries a crafting table or furnace and there's none around: it puts it down next to itself
// (and remembers, to pick it up again when it's done)
func (b *Bot) placeOwn(w *level.World, id int16) bool {
	f := b.feet()
	for _, d := range [][2]int32{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
		p := f.add(d[0], 0, d[1])
		if b.placeBlock(w, p, id, 0) {
			b.markBuilt(p)
			b.ownStation = &p
			b.event("Put down its %s", itemName(id, 0))
			return true
		}
	}
	return false
}

// SmeltView: something in the bag a furnace can make into something else
type SmeltView struct {
	Id      int16  `json:"id"`
	Name    string `json:"name"`
	Count   int    `json:"count"` // in the bag
	Can     int    `json:"can"`   // as many as the fuel goes
	OutId   int16  `json:"outId"`
	OutName string `json:"outName"`
}

func (b *Bot) smeltViews() []SmeltView {
	out := []SmeltView{}
	if b.pl == nil {
		return out
	}
	seen := map[int16]bool{}
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		id := b.pl.Inventory.Items[i].TypeId
		if id <= 0 || seen[id] || !inventory.IsSmeltable(id) {
			continue
		}
		seen[id] = true
		o := inventory.SmeltsTo(id)
		out = append(out, SmeltView{Id: id, Name: itemName(id, 0), Count: b.bagCount(id), Can: b.smeltable(id), OutId: o, OutName: itemName(o, 0)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Id < out[j].Id })
	return out
}
