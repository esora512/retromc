package packethandler

// Turn-based combat. A fight (an encounter) is one player (in game, or a bot) against one or more mobs. Everyone
// takes turns: the player, then each mob. A hostile mob that would attack starts a fight and goes first; a player
// who hits a mob (or a bot told to attack) starts one and goes first, that hit being their first turn.
//
// Attacks are light (likely to hit, normal damage, a little wear on the weapon) or heavy (may miss, double damage,
// more wear), for players and mobs alike, pigs and sheep too. In game, a plain hit is light and sneak + hit is heavy;
// hits out of turn do nothing. A bot waits for its owner's choice while the page is open, and fights by itself when
// nobody is watching. Mobs never hurt anyone outside their turn. PvP is off.
//
// Nothing here is saved: fights only exist while they last, and the world stays a plain Beta 1.7.3 world.
//
// With turnBased off (now), none of this runs: mobs fight in real time as in vanilla, and bots fight as in
// botfight.go. PvP stays off either way.

import (
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/leNicDev/retromc/constants"
	"github.com/leNicDev/retromc/crafting"
	"github.com/leNicDev/retromc/entities"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/packet/packets"
	"github.com/leNicDev/retromc/player"
)

const (
	javaTurnTicks  = 120 // 6 s for a player in game to hit
	botWaitTicks   = 600 // 30 s for a bot's owner to choose, while the page is open
	botReachTicks  = 160 // 8 s for a bot to walk up to its target on its turn
	mobTurnTicks   = 14  // a mob's turn takes this long (so you can see who does what)
	fightRange     = 16  // further than this from everyone in the fight: you got away
	calmTicks      = 200 // after getting away, those mobs leave you alone this long
	lightHitChance = 0.9
	heavyHitChance = 0.6
	mobHeavyChance = 0.3
)

type Encounter struct {
	Id     int64
	Player *player.Player
	Mobs   []*entities.Mob
	Turn   int   // 0: the player's; i > 0: Mobs[i-1]'s
	TurnAt int64 // the tick the turn began
	Log    []string
	beaten []string
}

type combatState struct {
	byPlayer map[int32]*Encounter
	byMob    map[int32]*Encounter
	calm     map[[2]int32]int64 // (mob, player): leave them alone until this tick
	nagged   map[int32]int64    // player: when they were last told it's not their turn
	seq      int64
	tick     int64
	world    *level.World
	tracker  *entities.EntityTracker
}

// turnBased: fights take turns (this file); off: real time, as in vanilla (botfight.go)
const turnBased = false

var combat = &combatState{byPlayer: map[int32]*Encounter{}, byMob: map[int32]*Encounter{}, calm: map[[2]int32]int64{}, nagged: map[int32]int64{}}

// SetupCombat turns the combat on: mobs only fight in encounters from now on
func SetupCombat(w *level.World, tracker *entities.EntityTracker) {
	combat.world, combat.tracker = w, tracker
	if turnBased {
		entities.EncounterHook = mobWantsToAttack
	}
}

// mobWantsToAttack: a mob is about to attack a player (in vanilla it would, now). It never attacks right away:
// if it isn't fighting yet, it starts a fight and goes first.
func mobWantsToAttack(m *entities.Mob, p *player.Player, dist, reach float32) bool {
	if dist > reach || p.HP <= 0 || p.IsCreative || p.AuthPending || !p.LoggedIn || m.HP <= 0 {
		return false
	}
	if until, ok := combat.calm[[2]int32{m.EntityId, p.GetEntityId()}]; ok && combat.tick < until {
		return false
	}
	if e := combat.byPlayer[p.GetEntityId()]; e != nil && combat.byMob[m.EntityId] == nil && len(e.Mobs) >= maxFightMobs {
		return false // the fight is full: it waits its chance (and doesn't hurt anyone meanwhile)
	}
	if combat.byMob[m.EntityId] == nil {
		combat.start(p, m, false)
	}
	return false
}

// maxFightMobs: at most this many mobs fight one player at once (with turns, more is a sure loss)
const maxFightMobs = 2

func (c *combatState) start(p *player.Player, m *entities.Mob, playerFirst bool) *Encounter {
	pid := p.GetEntityId()
	if other := c.byMob[m.EntityId]; other != nil {
		return other
	}
	e := c.byPlayer[pid]
	fresh := e == nil
	if fresh {
		c.seq++
		e = &Encounter{Id: c.seq, Player: p}
		c.byPlayer[pid] = e
	}
	e.Mobs = append(e.Mobs, m)
	c.byMob[m.EntityId] = e
	m.SetTargetForced(pid)
	if fresh {
		if playerFirst {
			e.say(true, "§6A fight with a %s! You go first.", mobName(m))
			e.setTurn(0)
		} else {
			e.say(true, "§6A %s attacks! It goes first.", mobName(m))
			e.setTurn(len(e.Mobs))
		}
		if b := botOf(p); b != nil {
			b.event("A fight with a %s", mobName(m))
			b.fight, b.path, b.stepping, b.dig = nil, nil, false, nil
		}
	} else {
		e.say(true, "§6A %s joins the fight", mobName(m))
	}
	return e
}

func (e *Encounter) playerTurn() bool { return e.Turn == 0 }

func (e *Encounter) setTurn(t int) {
	e.Turn, e.TurnAt = t, combat.tick
	if t == 0 && !e.Player.IsBot {
		e.tell(fmt.Sprintf("§aYour turn: hit (sneak + hit for a heavy attack). %ds", javaTurnTicks/20))
	}
	if t == 0 && e.Player.IsBot {
		if b := botOf(e.Player); b != nil {
			b.path, b.stepping = nil, false
		}
	}
}

// say adds a line to the fight's log (shown on the bot page) and tells the player in game
func (e *Encounter) say(tellToo bool, format string, a ...any) {
	line := fmt.Sprintf(format, a...)
	e.Log = append(e.Log, stripColours(line))
	if len(e.Log) > 12 {
		e.Log = e.Log[len(e.Log)-12:]
	}
	if tellToo {
		e.tell(line)
	}
}

func (e *Encounter) tell(line string) {
	if e.Player.IsBot {
		return
	}
	p := packets.ChatMessagePacket{Message: line}
	e.Player.Connection.Write(p.Serialize())
}

func mobName(m *entities.Mob) string { return m.GetName() }

func distTo(p *player.Player, m *entities.Mob) float64 {
	dx, dy, dz := m.X-p.X, m.Y-p.Y, m.Z-p.Z
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

// ---------------------------------------------------------------- the player's side

// PlayerAttacks: a player hit a mob in game (melee, or an arrow when arrow > 0). Out of turn it does nothing.
func (c *combatState) playerAttacks(p *player.Player, m *entities.Mob, heavy bool, arrow int16) {
	if m.HP <= 0 || p.HP <= 0 || !p.LoggedIn {
		return
	}
	e := c.byPlayer[p.GetEntityId()]
	if other := c.byMob[m.EntityId]; other != nil && other != e {
		c.nag(p, fmt.Sprintf("§7That %s is fighting %s", mobName(m), other.Player.Username))
		return
	}
	switch {
	case e == nil:
		e = c.start(p, m, true)
	case c.byMob[m.EntityId] == nil: // a new mob joins your fight; hitting it is your turn, if it's your turn
		if len(e.Mobs) >= maxFightMobs {
			c.nag(p, "§7You're fighting two already: finish one first")
			return
		}
		if !e.playerTurn() {
			c.nag(p, "§7Not your turn")
			return
		}
		c.start(p, m, true)
	}
	if !e.playerTurn() {
		c.nag(p, fmt.Sprintf("§7Not your turn: the %s goes now", mobName(e.Mobs[e.Turn-1])))
		return
	}
	e.attack(m, heavy, arrow)
	e.next()
}

func (c *combatState) nag(p *player.Player, line string) {
	if p.IsBot || c.tick-c.nagged[p.GetEntityId()] < 30 {
		return
	}
	c.nagged[p.GetEntityId()] = c.tick
	msg := packets.ChatMessagePacket{Message: line}
	p.Connection.Write(msg.Serialize())
}

// attack: the player's light or heavy attack on m (arrow > 0: an arrow that hit, its damage, no wear)
func (e *Encounter) attack(m *entities.Mob, heavy bool, arrow int16) {
	w, p := combat.world, e.Player
	kind := "light"
	chance, mult, wear := lightHitChance, int16(1), uint16(1)
	if heavy {
		kind, chance, mult, wear = "heavy", heavyHitChance, 2, 3
	}
	dmg := arrow
	if arrow <= 0 {
		dmg = 1
		item := p.Inventory.Items[p.HotbarSlot]
		if item.TypeId != -1 {
			if d, _ := dmgGiven(item.TypeId); d > 0 {
				dmg = d
			}
			if crafting.HasDurability(item.TypeId) { // heavy blows wear the weapon more
				item.Metadata += wear
				if item.Metadata >= crafting.Durability(item.TypeId) {
					item = inventory.EmptyItem()
					e.say(true, "§7Your %s broke", itemName(p.Inventory.Items[p.HotbarSlot].TypeId, 0))
				}
				p.Inventory.Items[p.HotbarSlot] = item
				SendSetSlot(p.Connection, 0, p.HotbarSlot, item)
				sendEquipmentChangeForHotbarSlot(w, p)
			}
		}
		p.MovementState.ArmSwing = true
	}
	dmg *= mult
	who := "You"
	if p.IsBot {
		who = "It"
	}
	if rand.Float64() >= chance {
		e.say(true, "§7%s missed the %s (%s)", who, mobName(m), kind)
		return
	}
	dealt, _ := m.HurtNow(w, dmg)
	applyKnockback(w, p, m)
	if m.HP <= 0 {
		e.say(true, "§a%s beat the %s (%s hit, %d)", who, mobName(m), kind, dealt)
		e.beaten = append(e.beaten, mobName(m))
		if b := botOf(p); b != nil {
			b.Stats.Kills++
		}
		return
	}
	e.say(true, "§a%s hit the %s for %d (%s): %d/%d left", who, mobName(m), dealt, kind, max(0, m.HP), entities.MaxHealth(m.MobType))
}

// ---------------------------------------------------------------- the mobs' side

func mobDamage(m *entities.Mob) int16 {
	switch m.MobType {
	case constants.Zombie:
		return 4
	case constants.Skeleton:
		return 3
	case constants.Spider:
		return 2
	}
	return 1 // pigs, sheep
}

func mobReach(m *entities.Mob) float64 {
	switch m.MobType {
	case constants.Skeleton:
		return 12
	case constants.Creeper:
		return 3.5
	}
	return 3.2
}

func (e *Encounter) mobTurn(m *entities.Mob) {
	w, p := combat.world, e.Player
	you := "you"
	if p.IsBot {
		you = "it"
	}
	if distTo(p, m) > mobReach(m) {
		e.say(true, "§7The %s can't reach %s yet", mobName(m), you)
		return
	}
	if m.MobType == constants.Creeper {
		e.say(true, "§cThe Creeper explodes!")
		m.Explode(w, combat.tracker)
		return
	}
	heavy := rand.Float64() < mobHeavyChance
	kind, chance, dmg := "light", 0.85, mobDamage(m)
	if heavy {
		kind, chance, dmg = "heavy", 0.55, dmg*2
	}
	if rand.Float64() >= chance {
		e.say(true, "§7The %s missed %s (%s)", mobName(m), you, kind)
		return
	}
	before := p.HP
	p.HurtTime = 0 // a turn's hit counts in full
	HurtPlayer(w, p, m, dmg)
	e.say(true, "§cThe %s hit %s for %d (%s): %d/20 left", mobName(m), you, before-p.HP, kind, max(0, p.HP))
}

// ---------------------------------------------------------------- the turns

// TickCombat runs the fights, every tick on the world goroutine
func TickCombat(w *level.World, tracker *entities.EntityTracker) {
	c := combat
	c.world, c.tracker = w, tracker
	c.tick++
	for _, e := range c.byPlayer {
		c.tickEncounter(e)
	}
	if c.tick%200 == 0 {
		for k, until := range c.calm {
			if c.tick >= until {
				delete(c.calm, k)
			}
		}
	}
}

func (c *combatState) tickEncounter(e *Encounter) {
	p := e.Player
	if !c.world.HasPlayer(p) || !p.LoggedIn || p.HP <= 0 {
		c.end(e, "lost")
		return
	}
	// mobs that are beaten, gone, or too far drop out of the fight
	turnMob := (*entities.Mob)(nil)
	if e.Turn > 0 && e.Turn <= len(e.Mobs) {
		turnMob = e.Mobs[e.Turn-1]
	}
	kept := e.Mobs[:0]
	for _, m := range e.Mobs {
		_, inWorld := c.world.Entities[m.EntityId]
		switch {
		case m.HP <= 0 || !inWorld:
			delete(c.byMob, m.EntityId)
		case m.Dimension != p.Dimension || distTo(p, m) > fightRange:
			delete(c.byMob, m.EntityId)
			c.calm[[2]int32{m.EntityId, p.GetEntityId()}] = c.tick + calmTicks
			e.say(true, "§7You got away from the %s", mobName(m))
		default:
			kept = append(kept, m)
		}
	}
	e.Mobs = kept
	if len(e.Mobs) == 0 {
		if len(e.beaten) > 0 {
			c.end(e, "won")
		} else {
			c.end(e, "away")
		}
		return
	}
	if e.Turn > 0 && (turnMob == nil || e.Turn > len(e.Mobs) || e.Mobs[e.Turn-1] != turnMob) {
		e.setTurn(0) // the mob whose turn it was dropped out: back to the player
	}
	waited := c.tick - e.TurnAt
	switch {
	case e.Turn > 0:
		if waited >= mobTurnTicks {
			e.mobTurn(e.Mobs[e.Turn-1])
			e.next()
		}
	case p.IsBot:
		if b := botOf(p); b != nil {
			b.combatTurn(e, waited)
		} else {
			e.next()
		}
	default:
		if waited >= javaTurnTicks {
			e.say(true, "§7You waited")
			e.next()
		}
	}
}

func (e *Encounter) next() {
	if combat.byPlayer[e.Player.GetEntityId()] != e {
		return // it ended
	}
	e.setTurn((e.Turn + 1) % (len(e.Mobs) + 1))
}

func (c *combatState) end(e *Encounter, how string) {
	delete(c.byPlayer, e.Player.GetEntityId())
	for _, m := range e.Mobs {
		delete(c.byMob, m.EntityId)
		if how == "away" || how == "fled" {
			c.calm[[2]int32{m.EntityId, e.Player.GetEntityId()}] = c.tick + calmTicks
			if m.IsPassive() {
				m.UnsetTarget()
			}
		}
	}
	switch how {
	case "won":
		e.say(true, "§6The fight is over: you won")
	case "lost":
		e.say(false, "The fight is over: lost")
	default:
		e.say(true, "§6The fight is over: you got away")
	}
	if b := botOf(e.Player); b != nil {
		b.fight = nil
		b.lastFight = e
		switch how {
		case "won":
			b.event("Won a fight (beat %d)", len(e.beaten))
		case "lost":
		default:
			b.event("Got away from a fight")
		}
	}
}

// ---------------------------------------------------------------- bots

type botFight struct {
	Kind   string // light, heavy, eat, flee
	Target int32  // a mob's entity id (0: the closest)
}

func botOf(p *player.Player) *Bot {
	if !p.IsBot {
		return nil
	}
	for _, b := range Bots.bots {
		if b.pl == p {
			return b
		}
	}
	return nil
}

// combatTurn: the bot's turn. It waits for its owner's choice while they watch the page (true turns); without
// anyone watching it fights by itself: light attacks, and running when it's low.
func (b *Bot) combatTurn(e *Encounter, waited int64) {
	choice := b.fight
	watching := time.Since(b.watchedAt) < 15*time.Second
	if choice == nil {
		if watching && waited < botWaitTicks {
			b.status, b.anim = "Fighting: your turn, pick an attack", "fight"
			return
		}
		choice = &botFight{Kind: "light"}
		if b.pl.HP <= 8 && b.foodSlot() >= 0 {
			choice.Kind = "eat"
		} else if b.pl.HP <= 6 {
			choice.Kind = "flee"
		}
		if watching { // you were there but didn't choose in time
			e.say(false, "Time's up: it went for %s by itself", map[string]string{"light": "a light attack", "eat": "something to eat", "flee": "running away"}[choice.Kind])
		}
		b.fight = choice
	}
	if choice.Kind == "eat" { // eating takes its turn
		b.fight = nil
		if i := b.foodSlot(); i >= 0 {
			name := itemName(b.pl.Inventory.Items[i].TypeId, 0)
			b.eatSlot(combat.world, i)
			e.say(false, "It ate %s (%d/20 HP)", name, b.pl.HP)
		} else {
			e.say(false, "It has nothing to eat")
		}
		e.next()
		return
	}
	if choice.Kind == "flee" {
		b.fight = nil
		if rand.Float64() < 0.5 {
			e.say(false, "It got away")
			combat.end(e, "fled")
			return
		}
		e.say(false, "It tried to run, but couldn't get away")
		e.next()
		return
	}
	target := e.Mobs[0]
	for _, m := range e.Mobs {
		if m.EntityId == choice.Target || choice.Target == 0 && distTo(b.pl, m) < distTo(b.pl, target) {
			target = m
		}
	}
	if distTo(b.pl, target) > 3.2 { // walk up to it first (part of its turn)
		if waited > botReachTicks {
			b.fight = nil
			e.say(false, "It couldn't reach the %s", mobName(target))
			e.next()
			return
		}
		b.status, b.anim = "Fighting: going for the "+mobName(target), "walk"
		to := BlockPos{int32(math.Floor(target.X)), int32(math.Floor(target.Y + 0.01)), int32(math.Floor(target.Z))}
		if b.walkTo(combat.world, func(f BlockPos) bool {
			return abs32(f.X-to.X) <= 1 && abs32(f.Z-to.Z) <= 1 && abs32(f.Y-to.Y) <= 1
		}, to) == navFailed {
			b.path = nil
		}
		return
	}
	b.equip(combat.world, func(it inventory.Item) float64 { d, _ := dmgGiven(it.TypeId); return float64(d) })
	b.lookAt(target.X, target.Y+1, target.Z)
	b.fight = nil
	e.attack(target, choice.Kind == "heavy", 0)
	e.next()
}

// ---------------------------------------------------------------- what the page sees

type CombatView struct {
	Turn     string      `json:"turn"` // "you" (the bot) or the mob whose turn it is
	YourTurn bool        `json:"yourTurn"`
	Waiting  bool        `json:"waiting"` // it's waiting for your choice
	Left     float64     `json:"left"`    // seconds left to choose
	Total    float64     `json:"total"`   // seconds there are to choose
	Chosen   string      `json:"chosen,omitempty"`
	Enemies  []EnemyView `json:"enemies"`
	Log      []string    `json:"log"`
	Over     bool        `json:"over,omitempty"`
	Realtime bool        `json:"realtime,omitempty"` // no turns: the mobs it's fighting or that are after it
}

type EnemyView struct {
	Id   int32   `json:"id"`
	Name string  `json:"name"`
	HP   int16   `json:"hp"`
	Max  int16   `json:"max"`
	Dist float64 `json:"dist"`
	Turn bool    `json:"turn"`
}

func (b *Bot) combatView(w *level.World) *CombatView {
	if b.pl == nil {
		return nil
	}
	if !turnBased {
		return b.realtimeView(w)
	}
	e := combat.byPlayer[b.pl.GetEntityId()]
	if e == nil {
		if lf := b.lastFight; lf != nil && combat.tick-lf.TurnAt < 200 { // the last fight's outcome, for a moment
			return &CombatView{Turn: "", Enemies: []EnemyView{}, Log: append([]string{}, lf.Log...), Over: true}
		}
		return nil
	}
	v := &CombatView{Turn: "you", YourTurn: e.Turn == 0, Enemies: []EnemyView{}, Log: append([]string{}, e.Log...)}
	if e.Turn > 0 {
		v.Turn = mobName(e.Mobs[e.Turn-1])
	}
	if b.fight != nil {
		v.Chosen = b.fight.Kind
	}
	if v.YourTurn && b.fight == nil {
		v.Waiting = true
		v.Left = float64(botWaitTicks-(combat.tick-e.TurnAt)) / 20
		v.Total = float64(botWaitTicks) / 20
	}
	for i, m := range e.Mobs {
		v.Enemies = append(v.Enemies, EnemyView{Id: m.EntityId, Name: mobName(m), HP: max(0, m.HP), Max: entities.MaxHealth(m.MobType),
			Dist: math.Round(distTo(b.pl, m)*10) / 10, Turn: e.Turn == i+1})
	}
	return v
}

// fightOrder: fight light|heavy|flee [mob id], or attack <mob id> [light|heavy] to start a fight
func (b *Bot) fightOrder(w *level.World, cmd string, args []string) (string, error) {
	e := combat.byPlayer[b.pl.GetEntityId()]
	kind, target := "light", int32(0)
	if cmd == "attack" {
		if len(args) == 0 {
			return "", fmt.Errorf("attack what?")
		}
		var id int
		if _, err := fmt.Sscan(args[0], &id); err != nil {
			return "", fmt.Errorf("attack what?")
		}
		target = int32(id)
		if len(args) > 1 {
			kind = args[1]
		}
		m, ok := w.Entities[target].(*entities.Mob)
		if !ok || m.HP <= 0 || m.Dimension != b.pl.Dimension {
			return "", fmt.Errorf("there's nothing to attack there")
		}
		if d := distTo(b.pl, m); d > fightRange || b.Task.Kind == "hunt" && d > huntClose {
			if d > 64 {
				return "", fmt.Errorf("that's too far away, pick one within 64 blocks")
			}
			if kind != "light" && kind != "heavy" {
				return "", fmt.Errorf("light or heavy")
			}
			if b.Task.Kind != "hunt" { // walk over first, then attack
				resume := b.Task
				b.setTask(BotTask{Kind: "hunt", Slot: int(target), Recipe: kind})
				if resume.Kind == "mine" || resume.Kind == "build" {
					b.resume = &resume
				}
				b.event("Going after the %s", mobName(m))
			}
			return "Going after it", nil
		}
		if other := combat.byMob[m.EntityId]; other != nil && other != e {
			return "", fmt.Errorf("that %s is fighting %s", mobName(m), other.Player.Username)
		}
		if e == nil {
			e = combat.start(b.pl, m, true)
		} else if combat.byMob[m.EntityId] == nil {
			if len(e.Mobs) >= maxFightMobs {
				return "", fmt.Errorf("it's fighting two already: finish one first")
			}
			combat.start(b.pl, m, true)
		}
	} else {
		if e == nil {
			return "", fmt.Errorf("it isn't in a fight")
		}
		if len(args) > 0 {
			kind = args[0]
		}
		if len(args) > 1 {
			var id int
			fmt.Sscan(args[1], &id)
			target = int32(id)
		}
	}
	if kind != "light" && kind != "heavy" && kind != "flee" && kind != "eat" {
		return "", fmt.Errorf("light, heavy, eat or flee")
	}
	if kind == "eat" && b.foodSlot() < 0 {
		return "", fmt.Errorf("it has nothing to eat")
	}
	b.fight = &botFight{Kind: kind, Target: target}
	if e.Turn == 0 {
		return "On it", nil
	}
	return "It'll do that on its turn", nil
}

// huntClose: how close it walks up to a mob it was told to attack from further away
const huntClose = 3.0

// doHunt walks up to the mob it was told to attack, then starts the fight (the task part of attack <id> from afar)
func (b *Bot) doHunt(w *level.World) {
	id, kind := int32(b.Task.Slot), b.Task.Recipe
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
	m, ok := w.Entities[id].(*entities.Mob)
	if !ok || m.HP <= 0 || m.Dimension != b.pl.Dimension {
		finish("What it went after is gone")
		return
	}
	d := distTo(b.pl, m)
	if d <= huntClose || combat.byPlayer[b.pl.GetEntityId()] != nil {
		resume := b.resume
		b.setTask(BotTask{})
		if _, err := b.fightOrder(w, "attack", []string{fmt.Sprint(id), kind}); err != nil {
			b.event("Couldn't attack the %s: %s", mobName(m), err)
		}
		b.resume = resume
		return
	}
	if b.Task.Done++; d > 80 || b.Task.Done > 20*40 {
		finish("The %s got away", mobName(m))
		return
	}
	at := BlockPos{int32(math.Floor(m.X)), int32(math.Floor(m.Y + 0.01)), int32(math.Floor(m.Z))}
	if abs32(at.X-b.Task.Goal.X)+abs32(at.Z-b.Task.Goal.Z)+abs32(at.Y-b.Task.Goal.Y) >= 2 && !b.stepping {
		b.Task.Goal = at // it moved: a new way there
		b.clearNav()
	}
	b.status = "Going after the " + mobName(m)
	close := func(p BlockPos) bool {
		return math.Hypot(float64(p.X)+0.5-m.X, float64(p.Z)+0.5-m.Z) <= huntClose-0.5 && math.Abs(float64(p.Y)-m.Y) <= 2
	}
	if b.walkTo(w, close, at) == navFailed {
		finish("Couldn't get to the %s", mobName(m))
	}
}

// ---------------------------------------------------------------- PvP is off

func pvpOff(attacker, victim *player.Player) {
	if attacker.IsBot {
		return
	}
	combat.nag(attacker, "§7PvP is off on this server")
}
