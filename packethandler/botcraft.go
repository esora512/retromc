package packethandler

// Crafting for bots. The recipes here only say what goes where on the grid: what comes out (and whether it works
// at all) is always the server's own crafting code (crafting.Craft2x2 / Craft3x3), checked when the server starts,
// so a bot can't craft anything a player couldn't. What fits in 2x2 can be crafted anywhere; the rest needs a
// crafting table next to the bot (it walks to one nearby).

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strings"

	"github.com/leNicDev/retromc/crafting"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
)

type botRecipe struct {
	Key   string
	Grid  [9]int16 // row by row, -1 empty
	Table bool     // needs a crafting table (doesn't fit in 2x2)
	Out   crafting.Result
}

// the patterns: rows of 3 characters, with what each letter is
var recipePatterns = []struct {
	key  string
	rows [3]string
	keys map[byte]int16
}{
	{"planks", [3]string{"L..", "...", "..."}, map[byte]int16{'L': 17}},
	{"sticks", [3]string{"P..", "P..", "..."}, map[byte]int16{'P': 5}},
	{"crafting_table", [3]string{"PP.", "PP.", "..."}, map[byte]int16{'P': 5}},
	{"torches", [3]string{"C..", "S..", "..."}, map[byte]int16{'C': 263, 'S': 280}},
	{"snow_block", [3]string{"SS.", "SS.", "..."}, map[byte]int16{'S': 332}},
	{"wool", [3]string{"SS.", "SS.", "..."}, map[byte]int16{'S': 287}},
	{"chest", [3]string{"PPP", "P.P", "PPP"}, map[byte]int16{'P': 5}},
	{"furnace", [3]string{"CCC", "C.C", "CCC"}, map[byte]int16{'C': 4}},
	{"wooden_pickaxe", [3]string{"PPP", ".S.", ".S."}, map[byte]int16{'P': 5, 'S': 280}},
	{"stone_pickaxe", [3]string{"CCC", ".S.", ".S."}, map[byte]int16{'C': 4, 'S': 280}},
	{"iron_pickaxe", [3]string{"III", ".S.", ".S."}, map[byte]int16{'I': 265, 'S': 280}},
	{"gold_pickaxe", [3]string{"GGG", ".S.", ".S."}, map[byte]int16{'G': 266, 'S': 280}},
	{"diamond_pickaxe", [3]string{"DDD", ".S.", ".S."}, map[byte]int16{'D': 264, 'S': 280}},
	{"wooden_shovel", [3]string{".P.", ".S.", ".S."}, map[byte]int16{'P': 5, 'S': 280}},
	{"stone_shovel", [3]string{".C.", ".S.", ".S."}, map[byte]int16{'C': 4, 'S': 280}},
	{"iron_shovel", [3]string{".I.", ".S.", ".S."}, map[byte]int16{'I': 265, 'S': 280}},
	{"diamond_shovel", [3]string{".D.", ".S.", ".S."}, map[byte]int16{'D': 264, 'S': 280}},
	{"wooden_axe", [3]string{"PP.", "PS.", ".S."}, map[byte]int16{'P': 5, 'S': 280}},
	{"stone_axe", [3]string{"CC.", "CS.", ".S."}, map[byte]int16{'C': 4, 'S': 280}},
	{"iron_axe", [3]string{"II.", "IS.", ".S."}, map[byte]int16{'I': 265, 'S': 280}},
	{"diamond_axe", [3]string{"DD.", "DS.", ".S."}, map[byte]int16{'D': 264, 'S': 280}},
	{"wooden_sword", [3]string{".P.", ".P.", ".S."}, map[byte]int16{'P': 5, 'S': 280}},
	{"stone_sword", [3]string{".C.", ".C.", ".S."}, map[byte]int16{'C': 4, 'S': 280}},
	{"iron_sword", [3]string{".I.", ".I.", ".S."}, map[byte]int16{'I': 265, 'S': 280}},
	{"diamond_sword", [3]string{".D.", ".D.", ".S."}, map[byte]int16{'D': 264, 'S': 280}},
	{"ladder", [3]string{"S.S", "SSS", "S.S"}, map[byte]int16{'S': 280}},
	{"fence", [3]string{"SSS", "SSS", "..."}, map[byte]int16{'S': 280}},
	{"wooden_stairs", [3]string{"P..", "PP.", "PPP"}, map[byte]int16{'P': 5}},
	{"cobblestone_stairs", [3]string{"C..", "CC.", "CCC"}, map[byte]int16{'C': 4}},
	{"stone_slab", [3]string{"SSS", "...", "..."}, map[byte]int16{'S': 1}},
	{"wooden_door", [3]string{"PP.", "PP.", "PP."}, map[byte]int16{'P': 5}},
	{"sign", [3]string{"PPP", "PPP", ".S."}, map[byte]int16{'P': 5, 'S': 280}},
	{"bowl", [3]string{"P.P", ".P.", "..."}, map[byte]int16{'P': 5}},
	{"bucket", [3]string{"I.I", ".I.", "..."}, map[byte]int16{'I': 265}},
	{"boat", [3]string{"P.P", "PPP", "..."}, map[byte]int16{'P': 5}},
	{"bed", [3]string{"WWW", "PPP", "..."}, map[byte]int16{'W': 35, 'P': 5}},
}

var botRecipes []botRecipe

func init() {
	for _, pt := range recipePatterns {
		r := botRecipe{Key: pt.key}
		w, h := 0, 0
		for y, row := range pt.rows {
			for x := 0; x < 3; x++ {
				r.Grid[y*3+x] = -1
				if id, ok := pt.keys[row[x]]; ok {
					r.Grid[y*3+x] = id
					w, h = max(w, x+1), max(h, y+1)
				}
			}
		}
		r.Table = w > 2 || h > 2
		r.Out = crafting.Craft3x3(r.Grid)
		if !r.Table { // fits in 2x2: it must also work in a player's own 2x2 grid
			two := crafting.Craft2x2([4]int16{r.Grid[0], r.Grid[1], r.Grid[3], r.Grid[4]})
			if two.TypeId != r.Out.TypeId {
				r.Table = true
			}
		}
		if r.Out.TypeId <= 0 || r.Out.Count == 0 {
			log.Printf("bots: the recipe %q doesn't craft anything here, left out", pt.key)
			continue
		}
		botRecipes = append(botRecipes, r)
	}
}

func recipeByKey(key string) *botRecipe {
	key = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(key)), " ", "_")
	for i := range botRecipes {
		if botRecipes[i].Key == key {
			return &botRecipes[i]
		}
	}
	return nil
}

// needs: how many of each item one craft takes
func (r *botRecipe) needs() map[int16]int {
	n := map[int16]int{}
	for _, id := range r.Grid {
		if id != -1 {
			n[id]++
		}
	}
	return n
}

func (b *Bot) bagCount(id int16) int {
	n := 0
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		if it := b.pl.Inventory.Items[i]; it.TypeId == id {
			n += int(it.Count)
		}
	}
	return n
}

func (b *Bot) takeFromBag(id int16, n int) {
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd && n > 0; i++ {
		it := &b.pl.Inventory.Items[i]
		if it.TypeId != id {
			continue
		}
		k := min(n, int(it.Count))
		it.Count -= byte(k)
		n -= k
		if it.Count == 0 {
			*it = inventory.EmptyItem()
		}
	}
}

// canCraft: how many times the bag has what the recipe takes
func (b *Bot) canCraft(r *botRecipe) int {
	times := math.MaxInt32
	for id, n := range r.needs() {
		times = min(times, b.bagCount(id)/n)
	}
	return times
}

// craftNow crafts up to times right here (the caller checked the table); returns how many it made
func (b *Bot) craftNow(w *level.World, r *botRecipe, times int) int {
	made := 0
	for ; made < times && b.canCraft(r) > 0; made++ {
		out := inventory.NewItem(r.Out.TypeId, r.Out.Count, r.Out.Metadata)
		backup := append([]inventory.Item(nil), b.pl.Inventory.Items...)
		for id, n := range r.needs() {
			b.takeFromBag(id, n)
		}
		b.pl.Inventory.PickupItem(&out)
		if out.Count > 0 { // no room for it: undo this one
			copy(b.pl.Inventory.Items, backup)
			break
		}
	}
	if made > 0 {
		b.pl.MovementState.ArmSwing = true
		sendEquipmentChangeForHotbarSlot(w, b.pl)
		b.event("Crafted %d %s", made*int(r.Out.Count), itemName(r.Out.TypeId, r.Out.Metadata))
	}
	return made
}

// nearTable finds a crafting table within r blocks of the bot
func (b *Bot) nearTable(w *level.World, r int32) (BlockPos, bool) {
	f, dim := b.feet(), b.pl.Dimension
	best, found := int32(math.MaxInt32), BlockPos{}
	for y := max(1, f.Y-6); y <= min(126, f.Y+6); y++ {
		for z := f.Z - r; z <= f.Z+r; z++ {
			for x := f.X - r; x <= f.X+r; x++ {
				if !w.IsLoaded(x, z, dim) || w.GetBlock(x, byte(y), z, dim).TypeId != 58 {
					continue
				}
				d := abs32(x-f.X) + abs32(y-f.Y) + abs32(z-f.Z)
				if d < best {
					best, found = d, BlockPos{x, y, z}
				}
			}
		}
	}
	return found, best != math.MaxInt32
}

// Craft: the order. 2x2 recipes right away; the rest at a crafting table (it walks to one, or puts its own down)
func (b *Bot) Craft(w *level.World, key string, times int) (string, error) {
	r := recipeByKey(key)
	if r == nil {
		return "", fmt.Errorf("it doesn't know how to make that")
	}
	if times < 1 {
		times = 1
	}
	if b.canCraft(r) == 0 {
		var miss []string
		for id, n := range r.needs() {
			if have := b.bagCount(id); have < n {
				miss = append(miss, fmt.Sprintf("%d %s", n-have, itemName(id, 0)))
			}
		}
		sort.Strings(miss)
		return "", fmt.Errorf("it needs %s more", strings.Join(miss, ", "))
	}
	if !r.Table {
		made := b.craftNow(w, r, times)
		if made == 0 {
			return "", fmt.Errorf("its bag is full")
		}
		return fmt.Sprintf("Made %d %s", made*int(r.Out.Count), itemName(r.Out.TypeId, r.Out.Metadata)), nil
	}
	if t, ok := b.nearTable(w, 4); ok && touchingOrNear(b.feet(), t) {
		made := b.craftNow(w, r, times)
		if made == 0 {
			return "", fmt.Errorf("its bag is full")
		}
		return fmt.Sprintf("Made %d %s", made*int(r.Out.Count), itemName(r.Out.TypeId, r.Out.Metadata)), nil
	}
	if _, ok := b.nearTable(w, 24); !ok && b.bagCount(58) == 0 {
		return "", fmt.Errorf("that needs a crafting table, and there's none nearby (craft one: 4 planks)")
	}
	resume := b.Task
	b.setTask(BotTask{Kind: "craft", Recipe: r.Key, Want: times})
	if resume.Kind == "mine" || resume.Kind == "build" {
		b.resume = &resume
	}
	return "Going to a crafting table", nil
}

func touchingOrNear(f, t BlockPos) bool {
	return abs32(f.X-t.X) <= 2 && abs32(f.Z-t.Z) <= 2 && t.Y-f.Y >= -1 && t.Y-f.Y <= 2
}

// doCraft: the task part of crafting at a table
func (b *Bot) doCraft(w *level.World) {
	r := recipeByKey(b.Task.Recipe)
	finish := func() {
		resume := b.resume
		b.setTask(BotTask{})
		if resume != nil {
			b.setTask(*resume)
		}
	}
	if r == nil || b.canCraft(r) == 0 {
		finish()
		return
	}
	t, ok := b.nearTable(w, 24)
	if !ok {
		if b.bagCount(58) == 0 || !b.placeOwnTable(w) {
			b.event("Couldn't find or put down a crafting table")
			finish()
		}
		return
	}
	b.status = "Going to the crafting table"
	if !touchingOrNear(b.feet(), t) {
		if b.walkTo(w, func(p BlockPos) bool { return touchingOrNear(p, t) }, t) == navFailed {
			b.event("Couldn't get to the crafting table")
			finish()
		}
		return
	}
	b.lookAt(float64(t.X)+0.5, float64(t.Y)+0.5, float64(t.Z)+0.5)
	if b.craftNow(w, r, b.Task.Want) == 0 {
		b.event("Couldn't craft %s (no room in the bag?)", strings.ReplaceAll(r.Key, "_", " "))
	}
	b.wait = 10
	finish()
}

// what the page sees
type RecipeView struct {
	Key   string        `json:"key"`
	Name  string        `json:"name"`
	Id    int16         `json:"id"`
	Count byte          `json:"count"`
	Can   int           `json:"can"`
	Table bool          `json:"table"`
	Needs []BotItemView `json:"needs"`
}

func (b *Bot) recipeViews() []RecipeView {
	out := []RecipeView{}
	if b.pl == nil {
		return out
	}
	for i := range botRecipes {
		r := &botRecipes[i]
		v := RecipeView{Key: r.Key, Name: itemName(r.Out.TypeId, r.Out.Metadata), Id: r.Out.TypeId, Count: r.Out.Count, Can: b.canCraft(r), Table: r.Table}
		for id, n := range r.needs() {
			v.Needs = append(v.Needs, BotItemView{Id: id, Count: byte(n), Name: itemName(id, 0), Slot: b.bagCount(id)})
		}
		sort.Slice(v.Needs, func(i, j int) bool { return v.Needs[i].Id < v.Needs[j].Id })
		out = append(out, v)
	}
	return out
}

// placeOwnTable: it carries a crafting table and there's none around: it puts it down next to itself
func (b *Bot) placeOwnTable(w *level.World) bool {
	f := b.feet()
	for _, d := range [][2]int32{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
		p := f.add(d[0], 0, d[1])
		if b.placeBlock(w, p, 58, 0) {
			b.event("Put down its crafting table")
			return true
		}
	}
	return false
}
