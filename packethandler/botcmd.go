package packethandler

// /bot in game, and what the browser page (botweb.go) asks for. Everything here runs on the world goroutine.

import (
	"encoding/base64"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/leNicDev/retromc/constants"
	"github.com/leNicDev/retromc/crafting"
	"github.com/leNicDev/retromc/entities"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/player"
)

var botHelp = []string{
	"/bot spawn | despawn | stop - send your bot out, call it back, make it rest",
	"/bot mine <block> [count] - e.g. /bot mine stone 64",
	"/bot come - walk to you    /bot home - the chest next to you is home",
	"/bot deposit - empty the bag into the home chest",
	"/bot give - hand it what you hold    /bot take - get its bag",
	"/bot hold <1-9> - which hotbar slot it holds    /bot autotool on|off    /bot defend on|off",
	"/bot collect - pick up items lying around",
	"/bot fetch <item> - get it from the home chest, e.g. iron_pickaxe",
	"/bot craft <thing> [times] - e.g. /bot craft stone_pickaxe",
	"/bot build - build what you drew on the bot page",
	"/bot kill - stuck? it dies there (drops its things) and comes back at spawn",
	"/bot status    /bot link - a code for the web page",
}

// handleBotCommand: true when your inventory changed and the client should get it again
func handleBotCommand(w *level.World, pl *player.Player, args []string) bool {
	if pl.IsBot {
		return false
	}
	b := Bots.Get(pl.Username)
	say := func(format string, a ...any) { sendDebugMessage(pl, fmt.Sprintf(format, a...)) }
	if len(args) == 0 {
		sendDebugMessage(pl, botHelp...)
		return false
	}
	near := func() bool {
		if b.pl == nil {
			say("§cYour bot isn't out. /bot spawn")
			return false
		}
		dx, dy, dz := b.pl.X-pl.X, b.pl.Y-pl.Y, b.pl.Z-pl.Z
		if b.pl.Dimension != pl.Dimension || dx*dx+dy*dy+dz*dz > botHandReach*botHandReach {
			say("§cStand next to your bot first")
			return false
		}
		return true
	}
	switch strings.ToLower(args[0]) {
	case "link":
		say("Web code: §f%s§e (valid 10 minutes, type it with your name on the bot page)", Bots.NewLinkCode(pl.Username))
	case "status":
		for _, l := range botStatusLines(b) {
			say("%s", l)
		}
	case "home":
		home, ok := nearestChest(w, pl)
		if !ok {
			say("§cStand next to a chest to make it home")
			return false
		}
		b.Home, b.HomeDim = &home, pl.Dimension
		b.event("New home chest at %d %d %d", home.X, home.Y, home.Z)
		say("Home chest set at %d %d %d (it unloads there and may take tools and food from it)", home.X, home.Y, home.Z)
	case "give":
		if !near() {
			return false
		}
		it := pl.Inventory.Items[pl.HotbarSlot]
		if it.TypeId == -1 {
			say("§cHold the stack you want to give")
			return false
		}
		before, name := it.Count, itemName(it.TypeId, it.Metadata)
		b.pl.Inventory.PickupItem(&it)
		if it.Count == before {
			say("§cIts bag is full")
			return false
		}
		if it.Count == 0 {
			it = inventory.EmptyItem()
		}
		pl.Inventory.Items[pl.HotbarSlot] = it
		sendEquipmentChangeForHotbarSlot(w, pl)
		b.event("Got %d %s from you", before-it.Count, name)
		say("Handed over")
		return true
	case "take":
		if !near() {
			return false
		}
		n := 0
		for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
			it := b.pl.Inventory.Items[i]
			if it.TypeId == -1 {
				continue
			}
			before := it.Count
			pl.Inventory.PickupItem(&it)
			n += int(before - it.Count)
			if it.Count == 0 {
				it = inventory.EmptyItem()
			}
			b.pl.Inventory.Items[i] = it
		}
		sendEquipmentChangeForHotbarSlot(w, b.pl)
		say("Took %d items from your bot", n)
		return true
	default:
		var extra []string
		if len(args) > 1 {
			extra = args[1:]
		}
		if strings.ToLower(args[0]) == "hold" && len(extra) == 1 {
			if n, err := strconv.Atoi(extra[0]); err == nil && n >= 1 && n <= 9 {
				extra = []string{strconv.Itoa(inventory.HotbarStart - 1 + n)}
			} else {
				say("\u00A7c/bot hold <1-9>: the hotbar slot")
				return false
			}
		}
		msg, err := BotCommand(w, b, strings.ToLower(args[0]), extra, remoteIP(pl.Connection))
		if err != nil {
			say("§c%s", err.Error())
			return false
		}
		say("%s", msg)
	}
	return false
}

// handleBotsAdmin: the kill switch, for admins (the ban permission): /bots off | on | status | stop <player>
func handleBotsAdmin(w *level.World, pl *player.Player, args []string) {
	say := func(format string, a ...any) { sendDebugMessage(pl, fmt.Sprintf(format, a...)) }
	cmd := ""
	if len(args) > 0 {
		cmd = strings.ToLower(args[0])
	}
	switch cmd {
	case "off":
		n := Bots.SwitchOff(w, pl.Username)
		say("Bots are switched off (%d called back). /bots on to allow them again", n)
	case "on":
		Bots.SwitchOn(w, pl.Username)
		say("Bots are allowed again")
	case "stop":
		if len(args) < 2 {
			say("\u00A7c/bots stop <player>")
			return
		}
		if Bots.Stop(w, args[1], pl.Username) {
			say("Called back %s's bot", args[1])
		} else {
			say("\u00A7c%s has no bot out", args[1])
		}
	default:
		state := "allowed"
		if Bots.Off() {
			state = "switched OFF"
		}
		out := Bots.Out()
		say("Bots are %s. Out now: %d", state, len(out))
		if len(out) > 0 {
			say("%s", strings.Join(out, ", "))
		}
		say("/bots off | on | stop <player>")
	}
}

// BotCommand runs one order, from chat or the web page. ip: where it came from (for the one-bot-per-address rule).
func BotCommand(w *level.World, b *Bot, cmd string, args []string, ip string) (string, error) {
	switch cmd {
	case "say": // chat works whether the bot is out or not
		return Bots.Say(w, b, strings.Join(args, " "), ip)
	case "spawn":
		if err := Bots.Spawn(w, b, ip); err != nil {
			return "", err
		}
		return "Your bot is out", nil
	case "despawn", "recall":
		if b.pl == nil {
			return "", fmt.Errorf("your bot isn't out")
		}
		b.event("Clocked out")
		Bots.Despawn(w, b)
		w.BroadcastWorldMsg(fmt.Sprintf("\u00A77%s's bot clocked out", b.Owner))
		w.RelayEvent(BotName(b.Owner), b.Owner+"'s bot clocked out")
		Bots.Save(w)
		return "Your bot went home for the day", nil
	}
	if cmd == "forgetdeath" { // (also while it isn't out)
		if b.Death == nil {
			return "", fmt.Errorf("there's no death mark")
		}
		b.Death = nil
		return "Death mark cleared", nil
	}
	if b.pl == nil {
		return "", fmt.Errorf("your bot isn't out, spawn it first")
	}
	switch cmd {
	case "fight", "attack":
		if !turnBased {
			if cmd == "fight" {
				return "", fmt.Errorf("fights don't take turns here: use attack (it keeps hitting until they're all gone)")
			}
			return b.attackOrder(w, args)
		}
		return b.fightOrder(w, cmd, args)
	case "build":
		return b.Build(w)
	case "minearea":
		if len(args) < 6 {
			return "", fmt.Errorf("minearea x1 y1 z1 x2 y2 z2")
		}
		var c [6]int32
		for i := range c {
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return "", fmt.Errorf("minearea x1 y1 z1 x2 y2 z2")
			}
			c[i] = int32(n)
		}
		return b.MineArea(w, BlockPos{c[0], c[1], c[2]}, BlockPos{c[3], c[4], c[5]})
	case "sleep":
		if len(args) >= 3 {
			var c [3]int
			for i := range c {
				n, err := strconv.Atoi(args[i])
				if err != nil {
					return "", fmt.Errorf("sleep [x y z]")
				}
				c[i] = n
			}
			p := BlockPos{int32(c[0]), int32(c[1]), int32(c[2])}
			return b.Sleep(w, &p)
		}
		return b.Sleep(w, nil)
	case "door":
		if len(args) < 3 {
			return "", fmt.Errorf("door x y z")
		}
		var c [3]int
		for i := range c {
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return "", fmt.Errorf("door x y z")
			}
			c[i] = n
		}
		return b.UseDoor(w, BlockPos{int32(c[0]), int32(c[1]), int32(c[2])})
	case "dig", "place":
		if len(args) < 3 {
			return "", fmt.Errorf("%s x y z", cmd)
		}
		var c [3]int
		for i := range c {
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return "", fmt.Errorf("%s x y z", cmd)
			}
			c[i] = n
		}
		if cmd == "place" {
			return b.Place(w, BlockPos{int32(c[0]), int32(c[1]), int32(c[2])})
		}
		return b.Dig(w, BlockPos{int32(c[0]), int32(c[1]), int32(c[2])})
	case "craft":
		if len(args) == 0 {
			return "", fmt.Errorf("craft what?")
		}
		times := 1
		if len(args) > 1 {
			if n, err := strconv.Atoi(args[1]); err == nil && n > 0 && n <= 64 {
				times = n
			}
		}
		return b.Craft(w, args[0], times)
	case "smelt":
		if len(args) == 0 {
			return "", fmt.Errorf("smelt what? (an item id)")
		}
		id, err := strconv.Atoi(args[0])
		if err != nil {
			return "", fmt.Errorf("smelt what? (an item id)")
		}
		n := 64
		if len(args) > 1 {
			if k, err := strconv.Atoi(args[1]); err == nil && k > 0 {
				n = k
			}
		}
		return b.Smelt(w, int16(id), n)
	case "flee":
		if !turnBased {
			if b.Task.Kind != "fight" {
				return "", fmt.Errorf("it isn't fighting")
			}
			resume := b.resume
			b.setTask(BotTask{})
			if resume != nil {
				b.setTask(*resume)
			}
			b.event("Stopped fighting")
			return "It stops fighting", nil
		}
		return b.fightOrder(w, "fight", []string{"flee"})
	case "kill", "respawn":
		if err := Bots.Respawn(w, b); err != nil {
			return "", err
		}
		return "It drops its things where it is and comes back at the spawn", nil
	case "stop":
		b.setTask(BotTask{})
		b.event("Stopped")
		return "Stopped", nil
	case "mine":
		if len(args) == 0 {
			return "", fmt.Errorf("mine what? %s", strings.Join(MineableNames(), ", "))
		}
		id, ok := BlockIdByName(args[0])
		if !ok {
			return "", fmt.Errorf("it can mine: %s", strings.Join(MineableNames(), ", "))
		}
		count := 64
		if len(args) > 1 {
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 1 || n > 2304 {
				return "", fmt.Errorf("count: 1 to 2304")
			}
			count = n
		}
		seen := false
		for _, n := range b.Nearby(w, true) {
			seen = seen || n.Id == id
		}
		if !seen {
			if isOreId(id) {
				return "", fmt.Errorf("no %s in sight nearby. Mine stone: the bot grabs any ore it uncovers", blockName(id))
			}
			return "", fmt.Errorf("no %s nearby", blockName(id))
		}
		b.setTask(BotTask{Kind: "mine", Block: id, Want: count})
		b.event("New job: mine %d %s", count, blockName(id))
		return fmt.Sprintf("Mining %d %s", count, blockName(id)), nil
	case "come":
		owner, ok := w.GetPlayerByUsername(b.Owner)
		if !ok || owner.IsBot || !owner.LoggedIn || owner.Dimension != b.pl.Dimension {
			return "", fmt.Errorf("you need to be online, in the bot's dimension")
		}
		b.setTask(BotTask{Kind: "come"})
		b.event("Coming to you")
		return "On its way", nil
	case "goto":
		if len(args) < 3 {
			return "", fmt.Errorf("goto x y z")
		}
		var c [3]int
		for i := range c {
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return "", fmt.Errorf("goto x y z")
			}
			c[i] = n
		}
		goal := BlockPos{int32(c[0]), int32(c[1]), int32(c[2])}
		dx, dz := float64(goal.X)-b.pl.X, float64(goal.Z)-b.pl.Z
		if dx*dx+dz*dz <= 64*64 && w.IsLoaded(goal.X, goal.Z, b.pl.Dimension) && !standable(w, goal, b.pl.Dimension) && !floating(w, goal, b.pl.Dimension) {
			if g, ok := groundAt(w, goal.X, goal.Z, goal.Y, b.pl.Dimension); ok {
				goal = g // the nearest place to stand in that column, so a rough height still works
			}
		}
		if dx*dx+dz*dz > 64*64 {
			return "", fmt.Errorf("that's too far, pick somewhere within 64 blocks")
		}
		b.setTask(BotTask{Kind: "goto", Goal: goal})
		b.event("Walking to %d %d %d", goal.X, goal.Y, goal.Z)
		return "Walking there", nil
	case "sethome":
		if len(args) < 3 {
			return "", fmt.Errorf("sethome x y z")
		}
		var c [3]int32
		for i := range c {
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return "", fmt.Errorf("sethome x y z")
			}
			c[i] = int32(n)
		}
		if w.GetChest(c[0], c[1], c[2], b.pl.Dimension) == nil {
			return "", fmt.Errorf("that's not a chest")
		}
		if owner, ok := w.ClaimOwner(c[0], c[1], c[2], b.pl.Dimension); ok && owner != b.Owner {
			return "", fmt.Errorf("that chest is in %s's claim", owner)
		}
		home := BlockPos{c[0], c[1], c[2]}
		b.Home, b.HomeDim = &home, b.pl.Dimension
		b.event("New home chest at %d %d %d", home.X, home.Y, home.Z)
		return "Home set", nil
	case "hold", "swap", "drop":
		var slots []int
		for _, a := range args {
			n, err := strconv.Atoi(a)
			if err != nil {
				return "", fmt.Errorf("slots are numbers")
			}
			slots = append(slots, n)
		}
		need := map[string]int{"hold": 1, "swap": 2, "drop": 1}[cmd]
		if len(slots) != need {
			return "", fmt.Errorf("%s needs %d slot(s)", cmd, need)
		}
		switch cmd {
		case "hold":
			return "Holding it", b.Hold(w, slots[0])
		case "swap":
			return "Moved", b.Swap(w, slots[0], slots[1])
		default:
			return "Thrown out", b.Drop(w, slots[0])
		}
	case "autotool":
		on := len(args) == 0 || args[0] == "on"
		b.Manual = !on
		if on {
			b.event("Auto tools on: it picks the best tool for each block")
			return "Auto tools on", nil
		}
		b.event("Auto tools off: it keeps what it holds")
		return "Auto tools off", nil
	case "defend":
		if turnBased {
			return "", fmt.Errorf("fights are turn-based here")
		}
		on := len(args) == 0 || args[0] == "on"
		b.NoDefend = !on
		if on {
			b.event("Auto-defend on: it hits back at monsters with what it holds")
			return "Auto-defend on (it uses what it holds: give it a sword)", nil
		}
		b.event("Auto-defend off: it won't fight unless told to")
		return "Auto-defend off", nil
	case "collect":
		b.setTask(BotTask{Kind: "collect"})
		b.collected = b.bagTotal()
		b.event("Picking up what's lying around")
		return "Picking things up", nil
	case "eat":
		if combat.byPlayer[b.pl.GetEntityId()] != nil {
			return b.fightOrder(w, "fight", []string{"eat"})
		}
		if b.pl.HP >= 20 {
			return "", fmt.Errorf("it isn't hurt")
		}
		i := b.foodSlot()
		if len(args) > 0 {
			if n, err := strconv.Atoi(args[0]); err == nil {
				i = n
			}
		}
		if i < inventory.MainInventoryStart || i > inventory.HotbarEnd || !b.eatSlot(w, i) {
			return "", fmt.Errorf("that's nothing it can eat")
		}
		return fmt.Sprintf("Ate it (%d/20 HP)", b.pl.HP), nil
	case "store":
		if b.Home == nil {
			return "", fmt.Errorf("set a home chest first (click a chest on the map)")
		}
		slot := -1
		if len(args) > 0 {
			slot, _ = strconv.Atoi(args[0])
		}
		if slot < inventory.MainInventoryStart || slot > inventory.HotbarEnd || b.pl.Inventory.Items[slot].TypeId == -1 {
			return "", fmt.Errorf("store what? (a bag slot)")
		}
		it := b.pl.Inventory.Items[slot]
		resume := b.Task
		b.setTask(BotTask{Kind: "deposit", Slot: slot})
		if resume.Kind == "mine" || resume.Kind == "collect" || resume.Kind == "build" {
			b.resume = &resume
		}
		b.event("Taking %s home", itemName(it.TypeId, it.Metadata))
		return "Taking it home", nil
	case "chestmove":
		return b.chestMove(w, args)
	case "fetch":
		if b.Home == nil {
			return "", fmt.Errorf("set a home chest first (/bot home next to a chest)")
		}
		if !b.homeOpen(w) {
			return "", fmt.Errorf("the home chest is in someone else's claim now: it may only unload there")
		}
		chest := b.homeChest(w)
		if chest == nil {
			return "", fmt.Errorf("the home chest isn't loaded or is gone")
		}
		if len(args) == 0 {
			return "", fmt.Errorf("fetch what? e.g. /bot fetch iron_pickaxe")
		}
		slot := -1
		if n, err := strconv.Atoi(args[0]); err == nil {
			slot = n
		} else {
			want := strings.ReplaceAll(strings.ToLower(strings.Join(args, "_")), " ", "_")
			for i, it := range chest.Items {
				if it.TypeId != -1 && strings.Contains(strings.ReplaceAll(itemName(it.TypeId, it.Metadata), " ", "_"), want) {
					slot = i
					break
				}
			}
		}
		if slot < 0 || slot >= len(chest.Items) || chest.Items[slot].TypeId == -1 {
			return "", fmt.Errorf("that isn't in the home chest")
		}
		it := chest.Items[slot]
		resume := b.Task
		b.setTask(BotTask{Kind: "fetch", Slot: slot})
		if resume.Kind == "mine" || resume.Kind == "collect" {
			b.resume = &resume
		}
		b.event("Going home for %s", itemName(it.TypeId, it.Metadata))
		return "Going to get it", nil
	case "deposit":
		if b.Home == nil {
			return "", fmt.Errorf("set a home chest first (/bot home next to a chest)")
		}
		b.setTask(BotTask{Kind: "deposit"})
		return "Going home to put things away", nil
	}
	return "", fmt.Errorf("unknown order %q, try /bot", cmd)
}

func nearestChest(w *level.World, pl *player.Player) (BlockPos, bool) {
	f := BlockPos{int32(math.Floor(pl.X)), int32(math.Floor(pl.Y)), int32(math.Floor(pl.Z))}
	best, found := 1e9, BlockPos{}
	for dy := int32(-2); dy <= 3; dy++ {
		for dz := int32(-3); dz <= 3; dz++ {
			for dx := int32(-3); dx <= 3; dx++ {
				p := f.add(dx, dy, dz)
				if w.GetChest(p.X, p.Y, p.Z, pl.Dimension) == nil {
					continue
				}
				if d := float64(dx*dx + dy*dy + dz*dz); d < best {
					best, found = d, p
				}
			}
		}
	}
	return found, best < 1e9
}

func botStatusLines(b *Bot) []string {
	if b.pl == nil {
		return []string{"Your bot is off duty. /bot spawn"}
	}
	lines := []string{fmt.Sprintf("%s at %d %d %d, %d/20 HP: %s", BotName(b.Owner), int(b.pl.X), int(b.pl.Y), int(b.pl.Z), b.pl.HP, b.status)}
	total := 0
	for _, n := range b.Stats.Mined {
		total += n
	}
	lines = append(lines, fmt.Sprintf("Mined %d blocks, walked %d blocks, %d kills, %d deaths", total, int(b.Stats.Walked), b.Stats.Kills, b.Stats.Deaths))
	return lines
}

// ---------------------------------------------------------------- what the web page sees

type BotItemView struct {
	Slot   int    `json:"slot"`
	Id     int16  `json:"id"`
	Meta   uint16 `json:"meta"`
	Count  byte   `json:"count"`
	Name   string `json:"name"`
	MaxDur int    `json:"maxDur,omitempty"`
	Place  bool   `json:"place,omitempty"` // a block it can put down in a plan
}

type BotView struct {
	Owner       string        `json:"owner"`
	Name        string        `json:"name"`
	Out         bool          `json:"out"`
	OwnerOn     bool          `json:"ownerOnline"`
	X           float64       `json:"x"`
	Y           float64       `json:"y"`
	Z           float64       `json:"z"`
	Dim         int32         `json:"dim"`
	Yaw         float32       `json:"yaw"`
	HP          int16         `json:"hp"`
	Status      string        `json:"status"`
	Anim        string        `json:"anim"`
	Task        BotTask       `json:"task"`
	TaskName    string        `json:"taskBlock,omitempty"`
	Dig         *BotDigView   `json:"dig,omitempty"`
	Break       *BotDigView   `json:"break,omitempty"`
	Path        []BlockPos    `json:"path"`
	Items       []BotItemView `json:"items"`
	Held        int           `json:"held"`
	Stats       BotStats      `json:"stats"`
	Log         []BotEvent    `json:"log"`
	Home        *BlockPos     `json:"home,omitempty"`
	Death       *BotMark      `json:"death,omitempty"`
	Tick        int64         `json:"tick"`
	Mineable    []string      `json:"mineable"`
	Nearby      []BotNearby   `json:"nearby"`
	Manual      bool          `json:"manual"`
	Defend      bool          `json:"defend"` // it hits back at monsters by itself
	HomeTrusted bool          `json:"homeTrusted"`
	HomeItems   []BotItemView `json:"homeItems"` // the home chest, when its chunk is loaded (nil otherwise)
	HomeSize    int           `json:"homeSize,omitempty"`
	Chat        []ChatLine    `json:"chat"`
	Online      []string      `json:"online"`
	Combat      *CombatView   `json:"combat,omitempty"`
	Recipes     []RecipeView  `json:"recipes"`
	Smelts      []SmeltView   `json:"smelts"`
	Area        *AreaView     `json:"area,omitempty"` // the area it's mining
	TableNear   bool          `json:"tableNear"`      // a crafting table within reach of a walk
	FurnaceNear bool          `json:"furnaceNear"`    // a furnace within reach of a walk
	Build       BuildView     `json:"build"`
	BotsOff     bool          `json:"botsOff,omitempty"` // an admin switched bots off
	Skin        []string      `json:"skin,omitempty"`
	Entities    []BotEntity   `json:"entities"`
}

type BotDigView struct {
	X        int32   `json:"x"`
	Y        int32   `json:"y"`
	Z        int32   `json:"z"`
	Block    byte    `json:"block"`
	Progress float64 `json:"progress"`
	Ago      int64   `json:"ago,omitempty"`
}

type BotEntity struct {
	Kind string   `json:"kind"` // player, bot, mob, item
	Name string   `json:"name"`
	X    float64  `json:"x"`
	Y    float64  `json:"y"`
	Z    float64  `json:"z"`
	Id   int32    `json:"id"`
	Item int32    `json:"item,omitempty"`
	Skin []string `json:"skin,omitempty"`
}

// View is what the page shows, with the players, bots, mobs and items around the bot
func (b *Bot) View(w *level.World) BotView {
	x, _, z, _ := b.where()
	return b.ViewAt(w, x, z)
}

// ViewAt is View with what's around (x, z) instead: the page's camera, which may be looking elsewhere on the map
// (it's kept near the bot, like the map area)
func (b *Bot) ViewAt(w *level.World, cx, cz float64) BotView {
	v := BotView{Owner: b.Owner, Name: BotName(b.Owner), Out: b.pl != nil, Status: b.status, Anim: b.anim,
		Task: b.Task, Stats: b.Stats, Home: b.Home, Death: b.Death, Tick: Bots.tick, Path: []BlockPos{}, Items: []BotItemView{}}
	v.Skin = SkinColors(b.Owner)
	v.Manual, v.HomeTrusted, v.BotsOff = b.Manual, b.homeOpen(w), Bots.off
	v.Defend = !b.NoDefend && !turnBased
	v.Combat = b.combatView(w)
	v.Recipes = b.recipeViews()
	v.Smelts = b.smeltViews()
	v.Area = b.areaView()
	if b.pl != nil {
		if b.stationsAt == 0 || Bots.tick-b.stationsAt > 40 { // (a look around every 2 seconds is plenty)
			b.stationsAt = Bots.tick
			_, b.tableNear = b.nearTable(w, 24)
			_, b.furnaceNear = b.nearBlock(w, 24, nil, 61, 62)
		}
		v.TableNear, v.FurnaceNear = b.tableNear, b.furnaceNear
	}
	v.Build = b.buildView(w)
	v.Chat, v.Online = append([]ChatLine{}, Bots.chat...), online(w)
	if chest := b.homeChest(w); chest != nil {
		v.HomeSize, v.HomeItems = len(chest.Items), []BotItemView{}
		for i, it := range chest.Items {
			if it.TypeId == -1 {
				continue
			}
			iv := BotItemView{Slot: i, Id: it.TypeId, Meta: it.Metadata, Count: it.Count, Name: itemName(it.TypeId, it.Metadata)}
			if kind, _ := toolOf(it.TypeId); kind != "" {
				iv.MaxDur = int(crafting.Durability(it.TypeId))
			}
			v.HomeItems = append(v.HomeItems, iv)
		}
	}
	if v.Nearby == nil {
		v.Nearby = []BotNearby{}
	}
	if v.Status == "" {
		v.Status = "Off duty"
	}
	if b.Task.Kind == "mine" {
		v.TaskName = blockName(b.Task.Block)
	}
	for _, id := range BotMineable {
		v.Mineable = append(v.Mineable, blockName(id))
	}
	if owner, ok := w.GetPlayerByUsername(b.Owner); ok && owner.LoggedIn && !owner.IsBot {
		v.OwnerOn = true
	}
	for i := len(b.Log) - 1; i >= 0; i-- {
		v.Log = append(v.Log, b.Log[i])
	}
	items := b.Items
	if b.pl != nil {
		pl := b.pl
		items = pl.Inventory.Items
		v.X, v.Y, v.Z, v.Dim, v.Yaw, v.HP, v.Held = pl.X, pl.Y, pl.Z, pl.Dimension, pl.Yaw, pl.HP, int(pl.HotbarSlot)
		if b.dig != nil {
			v.Dig = &BotDigView{X: b.dig.Pos.X, Y: b.dig.Pos.Y, Z: b.dig.Pos.Z, Block: b.dig.Block, Progress: float64(b.dig.Progress) / float64(max(1, b.dig.Need))}
		}
		if lb := b.lastBreak; lb != nil && Bots.tick-lb.Tick < 40 {
			v.Break = &BotDigView{X: lb.Pos.X, Y: lb.Pos.Y, Z: lb.Pos.Z, Block: lb.Block, Ago: Bots.tick - lb.Tick}
		}
		if len(b.path) > 0 {
			v.Path = append(v.Path, b.path[:min(len(b.path), 64)]...)
		}
		v.Nearby = b.Nearby(w, false)
	} else { // where it was last, where it died, or home
		v.X, v.Y, v.Z, v.Dim = b.where()
	}
	_, _, _, dim := b.where()
	v.Entities = nearbyEntities(w, b, cx, cz, dim)
	for i, it := range items {
		if it.TypeId == -1 || i < inventory.MainInventoryStart {
			continue
		}
		iv := BotItemView{Slot: i, Id: it.TypeId, Meta: it.Metadata, Count: it.Count, Name: itemName(it.TypeId, it.Metadata)}
		iv.Place = it.TypeId > 0 && it.TypeId < 256 && buildable(byte(it.TypeId))
		if kind, _ := toolOf(it.TypeId); kind != "" {
			iv.MaxDur = int(crafting.Durability(it.TypeId))
		}
		v.Items = append(v.Items, iv)
	}
	return v
}

// nearbyEntities: what's in the map box around (x, z) (clamped near the bot, like the map area). Players and bots
// always make it; mobs and dropped items are capped, nearest first, so a pile of drops can't push anyone out.
func nearbyEntities(w *level.World, b *Bot, x, z float64, dim int32) []BotEntity {
	bx, _, bz, _ := b.where()
	if d := math.Hypot(x-bx, z-bz); d > botMapReach {
		x, z = bx+(x-bx)*botMapReach/d, bz+(z-bz)*botMapReach/d
	}
	var people, mobs, items []BotEntity
	for _, e := range w.Entities {
		if e.GetDim() != dim {
			continue
		}
		ex, ey, ez := e.GetPosition()
		if math.Abs(ex-x) > botAreaRadius+4 || math.Abs(ez-z) > botAreaRadius+4 {
			continue
		}
		be := BotEntity{X: ex, Y: ey, Z: ez, Id: e.GetEntityId()}
		switch t := e.(type) {
		case *player.Player:
			if !t.LoggedIn || t == b.pl || t.HP <= 0 || t.AuthPending {
				continue
			}
			be.Kind, be.Name = "player", t.Username
			if t.IsBot {
				be.Kind, be.Skin = "bot", ownerSkin(t.Username)
			} else {
				be.Skin = SkinColors(t.Username)
			}
			people = append(people, be)
		case *entities.Mob:
			if t.GetHP() <= 0 {
				continue
			}
			be.Kind, be.Name = "mob", strings.ToLower(t.GetName())
			mobs = append(mobs, be)
		case *entities.DroppedItem:
			if t.Dead || t.CollectorId != -1 {
				continue
			}
			be.Kind, be.Item = "item", t.ItemId
			items = append(items, be)
		}
	}
	nearest := func(list []BotEntity, keep int) []BotEntity {
		sort.Slice(list, func(i, j int) bool {
			return math.Hypot(list[i].X-x, list[i].Z-z) < math.Hypot(list[j].X-x, list[j].Z-z)
		})
		return list[:min(len(list), keep)]
	}
	out := append(append(nearest(people, 50), nearest(mobs, 60)...), nearest(items, 80)...)
	sort.Slice(out, func(i, j int) bool { return out[i].Id < out[j].Id })
	if out == nil {
		out = []BotEntity{}
	}
	return out
}

// BotArea is a box of blocks around the bot, for the map. Blocks a player couldn't see (touching nothing see-
// through) are sent as 255, so the page can't be used as an x-ray. Chunks that aren't loaded are 254.
type BotArea struct {
	X0     int32  `json:"x0"`
	Y0     int32  `json:"y0"`
	Z0     int32  `json:"z0"`
	SX     int    `json:"sx"`
	SY     int    `json:"sy"`
	SZ     int    `json:"sz"`
	Dim    int32  `json:"dim"`
	Blocks string `json:"blocks"` // base64, index (y*SZ + z)*SX + x
	Meta   string `json:"meta"`   // base64, the same layout (wool colours, log kinds...)
	Light  string `json:"light"`  // base64, the same layout: sky light << 4 | block light (as the game lights it)
	Time   int64  `json:"time"`   // time of day, 0-23999 (0 = sunrise, 6000 = noon, 18000 = midnight)
}

const botAreaRadius, botAreaDown, botAreaUp = 48, 32, 24

const botMapReach = 64 // how far from the bot the map may look
const botMapLoad = 8   // chunks from the bot the map may load

// where the bot is (or was last, or its home), for the map
func (b *Bot) where() (x, y, z float64, dim int32) {
	switch {
	case b.pl != nil:
		return b.pl.X, b.pl.Y, b.pl.Z, b.pl.Dimension
	case b.Pos != nil:
		return b.Pos.X, b.Pos.Y, b.Pos.Z, b.Pos.Dim
	case b.Death != nil: // it died: look at where (its things are there)
		return b.Death.X, b.Death.Y, b.Death.Z, b.Death.Dim
	case b.Home != nil:
		return float64(b.Home.X) + 0.5, float64(b.Home.Y) + 1, float64(b.Home.Z) + 0.5, b.HomeDim
	}
	return 0.5, 70, 0.5, 0
}

// loadForMap loads up to 3 missing chunks of the box around (cx, cz), closest to the middle first
func (b *Bot) loadForMap(w *level.World, cx, cz int32, dim int32) {
	bcx, bcz := level.ChunkOf(b.pl.X), level.ChunkOf(b.pl.Z)
	type ch struct{ x, z, d int32 }
	var missing []ch
	for x := level.WorldToChunkCoord(cx - botAreaRadius); x <= level.WorldToChunkCoord(cx+botAreaRadius); x++ {
		for z := level.WorldToChunkCoord(cz - botAreaRadius); z <= level.WorldToChunkCoord(cz+botAreaRadius); z++ {
			if max(abs32(x-bcx), abs32(z-bcz)) > botMapLoad || w.ChunkExists(x, z, dim) {
				continue
			}
			dx, dz := x*16+8-cx, z*16+8-cz
			missing = append(missing, ch{x, z, dx*dx + dz*dz})
		}
	}
	sort.Slice(missing, func(i, j int) bool { return missing[i].d < missing[j].d })
	for i := 0; i < len(missing) && i < 3; i++ {
		w.GetOrCreateChunk(missing[i].x, missing[i].z, dim)
	}
}

// Area: the box around (x, z), which the page asks for around its camera, a little ahead of where it's moving.
// It stays within botMapReach blocks of the bot. Chunks in the box that aren't loaded get loaded, a few per call,
// closest to the middle first (within botMapLoad chunks of the bot), so the next look has them.
func (b *Bot) Area(w *level.World, x, z float64, centred bool) BotArea {
	bx, by, bz, dim := b.where()
	if !centred {
		x, z = bx, bz
	}
	if d := math.Hypot(x-bx, z-bz); d > botMapReach {
		x, z = bx+(x-bx)*botMapReach/d, bz+(z-bz)*botMapReach/d
	}
	cx, cy, cz := int32(math.Floor(x)), int32(math.Floor(by)), int32(math.Floor(z))
	if b.pl != nil {
		b.loadForMap(w, cx, cz, dim)
	}
	a := BotArea{X0: cx - botAreaRadius, Z0: cz - botAreaRadius, Y0: max(0, cy-botAreaDown), Dim: dim}
	top := min(127, cy+botAreaUp)
	a.SX, a.SZ, a.SY = 2*botAreaRadius, 2*botAreaRadius, int(top-a.Y0+1)
	n := a.SX * a.SY * a.SZ
	ids, meta, light := make([]byte, n), make([]byte, n), make([]byte, n)
	clear := make([]bool, n)
	idx := func(x, y, z int) int { return (y*a.SZ+z)*a.SX + x }
	for z := 0; z < a.SZ; z++ {
		for x := 0; x < a.SX; x++ {
			wx, wz := a.X0+int32(x), a.Z0+int32(z)
			loaded := w.ReadColumn(wx, wz, a.Dim, int(a.Y0), a.SY, func(y int, id, m, sky, blk byte) {
				i := idx(x, y, z)
				ids[i], meta[i], light[i] = id, m, sky<<4|blk
				clear[i] = seeThrough(constants.WBlock{TypeId: id})
			})
			if !loaded {
				for y := 0; y < a.SY; y++ {
					ids[idx(x, y, z)] = 254
				}
			}
		}
	}
	hidden := make([]bool, n)
	for y := 0; y < a.SY; y++ {
		for z := 0; z < a.SZ; z++ {
			for x := 0; x < a.SX; x++ {
				i := idx(x, y, z)
				if clear[i] || ids[i] == 254 {
					continue
				}
				seen := y == a.SY-1 && a.Y0+int32(y) == 127
				for _, d := range sixSides {
					nx, ny, nz := x+int(d[0]), y+int(d[1]), z+int(d[2])
					if nx < 0 || ny < 0 || nz < 0 || nx >= a.SX || ny >= a.SY || nz >= a.SZ {
						continue // the box's edge: what's beyond is unknown, don't give it away
					}
					if clear[idx(nx, ny, nz)] {
						seen = true
						break
					}
				}
				hidden[i] = !seen
			}
		}
	}
	for i := range ids {
		if hidden[i] {
			ids[i], meta[i], light[i] = 255, 0, 0
		}
	}
	a.Blocks = base64.StdEncoding.EncodeToString(ids)
	a.Meta = base64.StdEncoding.EncodeToString(meta)
	a.Light = base64.StdEncoding.EncodeToString(light)
	a.Time = w.TimeTick % 24000
	return a
}

// seeThrough: light (and eyes) get past it
func seeThrough(b constants.WBlock) bool {
	switch b.TypeId {
	case 0, 6, 8, 9, 10, 11, 18, 20, 27, 28, 30, 31, 32, 37, 38, 39, 40, 50, 51, 55, 59, 63, 64, 65, 66, 68, 69, 70,
		71, 72, 75, 76, 77, 78, 79, 81, 83, 85, 90, 92, 93, 94, 96:
		return true
	}
	return false
}

// chestMove: move the stack in home chest slot a to slot b (both halves of a double chest count, 0-53): onto a
// like stack as much as fits, else the two swap places. Only rearranging: from the page, wherever the bot is.
func (b *Bot) chestMove(w *level.World, args []string) (string, error) {
	if len(args) != 2 {
		return "", fmt.Errorf("chestmove <from slot> <to slot>")
	}
	from, err1 := strconv.Atoi(args[0])
	to, err2 := strconv.Atoi(args[1])
	if err1 != nil || err2 != nil {
		return "", fmt.Errorf("slots are numbers")
	}
	chest := b.homeChest(w)
	if chest == nil {
		return "", fmt.Errorf("the home chest isn't loaded or is gone")
	}
	if !b.homeOpen(w) {
		return "", fmt.Errorf("the home chest is in someone else's claim")
	}
	n := len(chest.Items)
	if from < 0 || from >= n || to < 0 || to >= n || from == to {
		return "", fmt.Errorf("no such slot")
	}
	a, c := chest.Items[from], chest.Items[to]
	if a.TypeId == -1 {
		return "", fmt.Errorf("that slot is empty")
	}
	if c.TypeId == a.TypeId && c.Metadata == a.Metadata && inventory.IsStackable(a.TypeId) {
		room := inventory.MaxStack(a.TypeId) - int(c.Count)
		if room <= 0 {
			chest.Items[from], chest.Items[to] = c, a
		} else {
			k := min(room, int(a.Count))
			c.Count += byte(k)
			a.Count -= byte(k)
			if a.Count == 0 {
				a = inventory.EmptyItem()
			}
			chest.Items[from], chest.Items[to] = a, c
		}
	} else {
		chest.Items[from], chest.Items[to] = c, a
	}
	w.MarkChestChanged(chest, b.HomeDim)
	broadcastChestContents(w, nil, chest)
	return "Moved", nil
}
