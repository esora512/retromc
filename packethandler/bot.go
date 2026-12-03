package packethandler

// Helper bots ("second monitor content"): every player can own one bot. A bot is a real *player.Player that lives
// only on the server (its connection drops everything written to it), so other players see an ordinary player,
// item pickup, mob targeting and damage work as for anyone, and the bot breaks blocks through the same handler a
// client's dig packet goes through (reach, claims, tool wear and drops included). The owner steers it with /bot in
// game or from the browser (botweb.go). Everything here runs on the world goroutine.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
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
	botMaxOnline   = 10   // bots in the world at once
	botLogSize     = 50   // events kept per bot
	botSaveEvery   = 1200 // ticks (1 minute)
	botWalkSpeed   = 0.2  // blocks per tick, about a player's walking speed
	botHandReach   = 6.0  // how close the owner must be to hand items over
	botLinkCodeTTL = 10 * time.Minute
)

type BlockPos struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
	Z int32 `json:"z"`
}

func (p BlockPos) add(dx, dy, dz int32) BlockPos { return BlockPos{p.X + dx, p.Y + dy, p.Z + dz} }

type BotEvent struct {
	Time int64  `json:"time"`
	Msg  string `json:"msg"`
}

type BotMark struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Z    float64 `json:"z"`
	Dim  int32   `json:"dim"`
	Time int64   `json:"time,omitempty"`
}

type BotStats struct {
	Mined     map[string]int `json:"mined"`
	Deposited map[string]int `json:"deposited"`
	Walked    float64        `json:"walked"`
	Kills     int            `json:"kills"`
	Deaths    int            `json:"deaths"`
	Placed    int            `json:"placed"`
	WorkTicks int64          `json:"workTicks"`
}

type BotTask struct {
	Kind   string   `json:"kind"`             // "", "mine", "goto", "come", "deposit", "collect", "fetch", "restock"
	Slot   int      `json:"slot,omitempty"`   // fetch: the home chest's slot
	Recipe string   `json:"recipe,omitempty"` // craft: what to make
	Block  byte     `json:"block,omitempty"`
	Want   int      `json:"want,omitempty"`
	Done   int      `json:"done,omitempty"`
	Goal   BlockPos `json:"goal"`
}

type botDig struct {
	Pos            BlockPos
	Block          byte
	Progress, Need int
}

type botBreak struct {
	Pos   BlockPos
	Block byte
	Tick  int64
}

type Bot struct {
	Owner   string           `json:"owner"`
	Home    *BlockPos        `json:"home,omitempty"` // a chest the bot empties its bag into
	HomeDim int32            `json:"homeDim"`
	Death   *BotMark         `json:"death,omitempty"`
	Stats   BotStats         `json:"stats"`
	Log     []BotEvent       `json:"log"`
	Items   []inventory.Item `json:"items,omitempty"` // the bag while the bot is away
	Pos     *BotMark         `json:"pos,omitempty"`
	Spawned bool             `json:"spawned"`
	Tokens  []string         `json:"tokens,omitempty"` // sha256 of the browser sessions' tokens
	Task    BotTask          `json:"task"`
	Manual  bool             `json:"manual,omitempty"` // the owner chose what it holds: don't swap tools
	// NoDefend: it doesn't hit back at monsters on its own (real-time fighting); it does with what it holds otherwise
	NoDefend bool `json:"noDefend,omitempty"`
	BedSpawn    *BlockPos   `json:"bedSpawn,omitempty"` // the bed it last slept in: it comes back there
	Plan        []PlanBlock `json:"plan,omitempty"`     // what the owner drew to build (Id 0: remove that block)
	Built       []BlockPos  `json:"built,omitempty"`    // blocks it placed itself (it may take those away again)
	PlanDim     int32       `json:"planDim,omitempty"`
	Held        int         `json:"held,omitempty"` // the hotbar slot (36-44) in its hand

	pl                     *player.Player
	spawnIP                string
	status                 string
	anim                   string
	path                   []BlockPos
	target                 *BlockPos
	bonus                  []BlockPos // ores the bot uncovered next to it, mined on the way
	dig                    *botDig
	lastBreak              *botBreak
	resume                 *BotTask
	failed                 map[BlockPos]int
	wait                   int
	deadFor                int
	fall                   float64
	lastHP                 int16
	hurtLog                int64
	noTarget               int
	stepping               bool
	stepFrom               BlockPos
	ownStation             *BlockPos  // a crafting table or furnace it put down for the job at hand (it takes it back after)
	mineArea               []BlockPos // an area to mine, in the order it goes through it
	doorOpened             *BlockPos  // a door it opened on its way, to shut behind itself
	asleep                 bool
	awakeAt                BlockPos // where it stood before it lay down
	areaLo, areaHi         BlockPos
	stationsAt             int64 // when it last looked for a crafting table and furnace nearby (for the page)
	tableNear, furnaceNear bool
	blocked                int
	toSpawn                bool  // the owner killed it to bring it back at the world spawn
	planVer                int64 // the plan changes: the page fetches it again
	built                  map[BlockPos]bool
	placed                 int        // blocks placed by this build
	fight                  *botFight  // what its owner chose to do on its next turn in a fight
	lastFight              *Encounter // the fight that just ended, for the page
	watchedAt              time.Time  // when its owner's page last asked for it (they're watching: it waits for their choice)
	hurtBy                 string     // what hurt it last ("fell 25 blocks", "killed by a Zombie"), for the death message
	hurtTick               int64
	swungAt                int64     // when it last swung at a mob (real-time fighting)
	shots                  []botShot // arrows on their way: they hit when they get there
	hop                    *BlockPos // the next stop on a long trip
	hopFails               int
	deathSeen              bool // a collect job has been to where it died

	collected  int // bag total when a collect job started
	nearby     []BotNearby
	nearbyTick int64
	nearbyFrom BlockPos
}

// BotNearby: a kind of block the bot could go and mine from where it is
type BotNearby struct {
	Id    byte   `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"` // capped at botNearbyCap
	Dist  int    `json:"dist"`  // blocks to the closest one
}

type botCode struct {
	Owner   string
	Expires time.Time
}

type BotManager struct {
	off     bool       // the kill switch: no bots in the world (/bots off)
	chat    []ChatLine // what was said in game lately, for the page
	chatSeq int64
	bots    map[string]*Bot
	codes   map[string]botCode
	tracker *entities.EntityTracker
	tick    int64
	saveMu  sync.Mutex
}

var Bots = &BotManager{bots: map[string]*Bot{}, codes: map[string]botCode{}}

func BotName(owner string) string {
	r := []rune(owner)
	if len(r) > 15 {
		r = r[:15]
	}
	return "~" + string(r) // "~" can't be in a real (premium or /register) name, so nobody can join as a bot
}

func (m *BotManager) Get(owner string) *Bot {
	b := m.bots[owner]
	if b == nil {
		b = &Bot{Owner: owner}
		m.bots[owner] = b
	}
	if b.Stats.Mined == nil {
		b.Stats.Mined = map[string]int{}
	}
	if b.Stats.Deposited == nil {
		b.Stats.Deposited = map[string]int{}
	}
	return b
}

func (b *Bot) event(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	b.Log = append(b.Log, BotEvent{Time: time.Now().Unix(), Msg: msg})
	if len(b.Log) > botLogSize {
		b.Log = b.Log[len(b.Log)-botLogSize:]
	}
}

// ---------------------------------------------------------------- connection with nobody behind it

type botConn struct{}
type botAddr struct{}

func (botAddr) Network() string { return "bot" }
func (botAddr) String() string  { return "bot:0" }

func (botConn) Read([]byte) (int, error)         { return 0, errors.New("bots don't send packets") }
func (botConn) Write(p []byte) (int, error)      { return len(p), nil }
func (botConn) Close() error                     { return nil }
func (botConn) LocalAddr() net.Addr              { return botAddr{} }
func (botConn) RemoteAddr() net.Addr             { return botAddr{} }
func (botConn) SetDeadline(time.Time) error      { return nil }
func (botConn) SetReadDeadline(time.Time) error  { return nil }
func (botConn) SetWriteDeadline(time.Time) error { return nil }

// ---------------------------------------------------------------- spawning

func (m *BotManager) online() int {
	n := 0
	for _, b := range m.bots {
		if b.pl != nil {
			n++
		}
	}
	return n
}

// Spawn puts the bot into the world: next to its owner when they're online, else where it was last, else at home.
// ip is where the request came from; one address can only run one bot at a time.
func (m *BotManager) Spawn(w *level.World, b *Bot, ip string) error {
	if b.pl != nil {
		return errors.New("your bot is already out")
	}
	if m.off {
		return errors.New("bots are switched off on this server right now")
	}
	if m.online() >= botMaxOnline {
		return fmt.Errorf("the server already has %d bots out", botMaxOnline)
	}
	if ip != "" && ip != "bot" {
		for _, o := range m.bots {
			if o != b && o.pl != nil && o.spawnIP == ip {
				return errors.New("another account's bot is already running from your address")
			}
		}
	}
	x, y, z, dim := float64(player.SpawnX)+0.5, float64(player.SpawnY), float64(player.SpawnZ)+0.5, int32(0)
	switch owner, ok := w.GetPlayerByUsername(b.Owner); {
	case b.toSpawn && b.bedSpot(w) != nil: // next to its bed
		p := b.bedSpot(w)
		x, y, z, dim = float64(p.X)+0.5, float64(p.Y), float64(p.Z)+0.5, 0
	case b.toSpawn: // brought back at the world spawn (the owner's "respawn")
	case ok && owner.LoggedIn && !owner.IsBot && owner.HP > 0:
		x, y, z, dim = owner.X, owner.Y, owner.Z, owner.Dimension
	case b.Pos != nil:
		x, y, z, dim = b.Pos.X, b.Pos.Y, b.Pos.Z, b.Pos.Dim
	case b.Home != nil:
		x, y, z, dim = float64(b.Home.X)+0.5, float64(b.Home.Y)+1, float64(b.Home.Z)+0.5, b.HomeDim
	}
	if dim != 0 && dim != -1 && dim != level.SkyDim {
		dim = 0
	}
	feet := BlockPos{int32(math.Floor(x)), int32(math.Floor(y + 0.01)), int32(math.Floor(z))}
	if !standable(w, feet, dim) && !floating(w, feet, dim) {
		var ok bool
		if feet, ok = groundAt(w, feet.X, feet.Z, feet.Y, dim); !ok {
			return errors.New("couldn't find a place to stand")
		}
	}
	pl := player.NewPlayer(botConn{})
	pl.IsBot = true
	pl.Username = BotName(b.Owner)
	pl.LoggedIn = true
	pl.Dimension = dim
	if len(b.Items) == len(pl.Inventory.Items) {
		copy(pl.Inventory.Items, b.Items)
	}
	b.Items = nil
	if b.Held >= inventory.HotbarStart && b.Held <= inventory.HotbarEnd {
		pl.HotbarSlot = int16(b.Held)
	}
	b.pl = pl
	fy := float64(feet.Y)
	if floating(w, feet, dim) {
		fy += floatY
	}
	b.place(float64(feet.X)+0.5, fy, float64(feet.Z)+0.5)
	w.AddPlayer(pl)
	b.Spawned = true
	b.spawnIP = ip
	b.lastHP = pl.HP
	b.deadFor = 0
	b.hurtBy = ""
	b.clearNav()
	b.status = "Ready"
	b.event("Spawned at %d %d %d", feet.X, feet.Y, feet.Z)
	w.BroadcastWorldMsg(fmt.Sprintf("§7%s's bot clocked in", b.Owner))
	if ip != "" { // not when the server starts and brings the bots back: that would flood Discord
		w.RelayEvent(BotName(b.Owner), b.Owner+"'s bot clocked in")
	}
	return nil
}

// Watched: the owner's page is open (it asked for the bot's state)
func (b *Bot) Watched() { b.watchedAt = time.Now() }

// Respawn: the owner's way out when the bot is stuck. It dies where it is (dropping what it carries there, like any
// death, so this can't carry a bag anywhere) and comes back at the world spawn.
func (m *BotManager) Respawn(w *level.World, b *Bot) error {
	pl := b.pl
	if pl == nil || pl.HP <= 0 {
		return errors.New("your bot isn't out")
	}
	b.hurtBy, b.toSpawn = "sent back to spawn", true
	pl.SetHP(0)
	killPlayer(w, pl)
	w.BroadcastWorldMsg(fmt.Sprintf("\u00A77%s's bot was sent back to spawn", b.Owner))
	w.RelayEvent(BotName(b.Owner), b.Owner+"'s bot was sent back to spawn")
	return nil
}

// ---------------------------------------------------------------- the kill switch

// SwitchOff calls every bot back and lets none out until SwitchOn; it stays off across restarts
func (m *BotManager) SwitchOff(w *level.World, by string) int {
	n := 0
	for _, b := range m.bots {
		if b.pl != nil {
			b.event("Called back: %s switched bots off", by)
			m.Despawn(w, b)
			n++
		}
	}
	m.off = true
	m.SaveSync(w)
	log.Printf("bots: %s switched bots off (%d called back)", by, n)
	w.BroadcastWorldMsg("\u00A77Bots are switched off")
	w.RelayEvent("", "Bots are switched off")
	return n
}

func (m *BotManager) SwitchOn(w *level.World, by string) {
	m.off = false
	m.Save(w)
	log.Printf("bots: %s switched bots on", by)
	w.BroadcastWorldMsg("\u00A77Bots are allowed again")
	w.RelayEvent("", "Bots are allowed again")
}

func (m *BotManager) Off() bool { return m.off }

// Stop calls one player's bot back (an admin's /bots stop <player>)
func (m *BotManager) Stop(w *level.World, owner, by string) bool {
	for name, b := range m.bots {
		if strings.EqualFold(name, owner) && b.pl != nil {
			b.event("Called back by %s", by)
			m.Despawn(w, b)
			m.Save(w)
			log.Printf("bots: %s called back %s's bot", by, name)
			return true
		}
	}
	return false
}

// Out lists whose bots are out, and where
func (m *BotManager) Out() []string {
	var out []string
	for name, b := range m.bots {
		if b.pl != nil {
			out = append(out, fmt.Sprintf("%s (%d %d %d)", name, int(b.pl.X), int(b.pl.Y), int(b.pl.Z)))
		}
	}
	sort.Strings(out)
	return out
}

// Despawn takes the bot out of the world and keeps its bag and position for next time
func (m *BotManager) Despawn(w *level.World, b *Bot) {
	pl := b.pl
	if pl == nil {
		return
	}
	b.wakeUp(w) // (out of bed first: it mustn't stay counted as sleeping)
	b.Items = append([]inventory.Item(nil), pl.Inventory.Items...)
	b.Pos = &BotMark{X: pl.X, Y: pl.Y, Z: pl.Z, Dim: pl.Dimension}
	b.Held = int(pl.HotbarSlot)
	w.BroadcastPacket(packets.NewEntityDespawnPacket(pl.GetEntityId()))
	w.RemovePlayer(pl)
	if m.tracker != nil {
		m.tracker.ResetEntity(pl.GetEntityId())
	}
	b.pl = nil
	b.Spawned = false
	b.clearNav()
	b.status = "Off duty"
}

func (b *Bot) clearNav() {
	b.path, b.target, b.dig, b.bonus, b.wait = nil, nil, nil, nil, 0
	b.stepping, b.blocked = false, 0
	b.hop, b.hopFails, b.deathSeen = nil, 0, false
	b.failed = map[BlockPos]int{}
}

// bedSpot: where it gets up next to the bed it last slept in, like a player does (nil: the bed is gone, or boxed in)
func (b *Bot) bedSpot(w *level.World) *BlockPos {
	bed := b.BedSpawn
	if bed == nil || w.GetBlock(bed.X, byte(bed.Y), bed.Z, 0).TypeId != 26 {
		return nil
	}
	for _, dy := range []int32{0, 1, -1} {
		for dx := int32(-1); dx <= 1; dx++ {
			for dz := int32(-1); dz <= 1; dz++ {
				if p := bed.add(dx, dy, dz); (dx != 0 || dz != 0) && standable(w, p, 0) {
					return &p
				}
			}
		}
	}
	return nil
}

func (b *Bot) setTask(t BotTask) {
	if b.asleep && t.Kind != "sleep" && combat.world != nil {
		b.wakeUp(combat.world) // a new order gets it out of bed
	}
	b.Task = t
	b.resume = nil
	b.clearNav()
	b.noTarget = 0
}

// place moves the bot and tells the entity tracker, the way a client's position packet does
func (b *Bot) place(x, y, z float64) {
	pl := b.pl
	b.Stats.Walked += math.Sqrt((pl.X-x)*(pl.X-x) + (pl.Y-y)*(pl.Y-y) + (pl.Z-z)*(pl.Z-z))
	pl.X, pl.Y, pl.Z = x, y, z
	pl.Stance = y + 1.62
	pl.OnGround = true
	pl.MovementState.X, pl.MovementState.Y, pl.MovementState.Z = x, y, z
	pl.MovementState.Yaw, pl.MovementState.Pitch = pl.Yaw, pl.Pitch
	pl.MovementState.PositionAndRotationChanged = true
	pl.MovementState.UntrackPositionAndRotationIn = 10
}

func (b *Bot) feet() BlockPos {
	return BlockPos{int32(math.Floor(b.pl.X)), int32(math.Floor(b.pl.Y + 0.01)), int32(math.Floor(b.pl.Z))}
}

func (b *Bot) lookAt(x, y, z float64) {
	pl := b.pl
	dx, dy, dz := x-pl.X, y-(pl.Y+1.62), z-pl.Z
	pl.Yaw = float32(math.Atan2(-dx, dz) * 180 / math.Pi)
	pl.Pitch = float32(-math.Atan2(dy, math.Hypot(dx, dz)) * 180 / math.Pi)
	pl.MovementState.Yaw, pl.MovementState.Pitch = pl.Yaw, pl.Pitch
	pl.MovementState.RotationChanged = true
	pl.MovementState.UntrackRotationIn = 10
}

// ---------------------------------------------------------------- the tick

// TickBots runs every server tick on the world goroutine
func TickBots(w *level.World, tracker *entities.EntityTracker) {
	m := Bots
	m.tracker = tracker
	m.tick++
	for _, b := range m.bots {
		if b.pl != nil {
			m.tickBot(w, b)
		}
	}
	if m.tick%100 == 0 {
		now := time.Now()
		for code, c := range m.codes {
			if now.After(c.Expires) {
				delete(m.codes, code)
			}
		}
	}
	if m.tick%botSaveEvery == 0 {
		m.Save(w)
	}
}

func (m *BotManager) tickBot(w *level.World, b *Bot) {
	pl := b.pl
	if !w.HasPlayer(pl) { // removed by someone else (a ban, /kill...)
		b.pl, b.Spawned = nil, false
		return
	}
	if pl.HP <= 0 {
		if b.deadFor == 0 {
			b.Death = &BotMark{X: pl.X, Y: pl.Y, Z: pl.Z, Dim: pl.Dimension, Time: time.Now().Unix()}
			if b.asleep { // (killed in its sleep)
				b.asleep = false
				w.RemoveSleeper(pl)
			}
			b.Stats.Deaths++
			why := b.hurtBy
			if why == "" {
				why = "hurt"
			}
			b.event("Died at %d %d %d (%s). Its things are lying there.", int(pl.X), int(pl.Y), int(pl.Z), why)
			b.setTask(BotTask{})
			b.status, b.anim = "Dead", "dead"
		}
		b.deadFor++
		if b.deadFor > 20 { // let the death animation play, like a client would before respawning
			m.Despawn(w, b)
			b.Items, b.Pos = nil, nil // the bag is on the ground where it died
			b.status = "Dead"
			if b.toSpawn {
				err := m.Spawn(w, b, "")
				b.toSpawn = false
				if err != nil {
					b.event("Couldn't come back: %v", err)
				} else {
					where := "the world spawn"
					if b.BedSpawn != nil && b.bedSpot(w) != nil {
						where = "its bed"
					}
					b.event("Back at %s. Collect items brings it back for its things (they vanish after 5 minutes)", where)
				}
			}
		}
		return
	}
	if pl.HP < b.lastHP {
		if b.hurtTick != m.tick { // not hurt by a fall just now: something hit it
			b.hurtBy = "attacked"
			if foe := b.nearestFoe(w, 5); foe != nil {
				b.hurtBy = "killed by a " + foe.GetName()
			}
			// real time: something hurt it from further off (an arrow): it goes after that, then back to its job
			if foe := b.nearestFoe(w, 16); foe != nil && !turnBased && !b.NoDefend && b.Task.Kind != "fight" && !b.asleep {
				if _, err := b.attackOrder(w, []string{fmt.Sprint(foe.EntityId)}); err == nil {
					b.event("Attacked: fighting back")
				}
			}
		}
		if m.tick-b.hurtLog > 200 {
			b.event("Got hurt (%d/20 HP)", pl.HP)
			b.hurtLog = m.tick
		}
	}
	b.lastHP = pl.HP
	if b.Task.Kind != "" {
		b.Stats.WorkTicks++
	}

	if m.tick%20 == 0 {
		b.eatIfHurt(w)
		b.forgetDeathIfDone()
		b.loadAround(w)
	}
	if ms := &pl.MovementState; ms.VelocityChanged || ms.UntrackVelocityIn > 0 {
		// knockback only tells clients to push the player; a bot has no client and doesn't move, so other players
		// would see it slide away for a few seconds and jump back
		ms.VelocityX, ms.VelocityY, ms.VelocityZ = 0, 0, 0
		ms.VelocityChanged, ms.UntrackVelocityIn = false, 0
	}
	if b.gravity(w) {
		return
	}
	b.landShots(w)
	if b.defend(w) { // a monster within reach: it hits back first
		return
	}
	if e := combat.byPlayer[pl.GetEntityId()]; e != nil { // in a fight: its job waits (combat.go plays its turns)
		if e.Turn > 0 {
			b.status, b.anim = "Fighting: the "+mobName(e.Mobs[e.Turn-1])+"'s turn", "fight"
		}
		return
	}
	if b.wait > 0 {
		b.wait--
		return
	}

	switch b.Task.Kind {
	case "":
		b.status, b.anim = "Idle", "idle"
	case "mine":
		b.doMine(w)
	case "goto", "come":
		goal := b.Task.Goal
		if b.Task.Kind == "come" {
			owner, ok := w.GetPlayerByUsername(b.Owner)
			if !ok || owner.IsBot || owner.Dimension != pl.Dimension {
				b.event("Can't see you anymore, stopping")
				b.setTask(BotTask{})
				return
			}
			goal = BlockPos{int32(math.Floor(owner.X)), int32(math.Floor(owner.Y + 0.01)), int32(math.Floor(owner.Z))}
			if f := b.feet(); abs32(f.X-goal.X)+abs32(f.Z-goal.Z) <= 2 && abs32(f.Y-goal.Y) <= 1 {
				b.event("Came to you")
				b.setTask(BotTask{})
				return
			}
			if len(b.path) > 0 {
				last := b.path[len(b.path)-1]
				if abs32(last.X-goal.X)+abs32(last.Z-goal.Z)+abs32(last.Y-goal.Y) > 3 {
					b.path = nil // you moved, look again
				}
			}
		}
		b.status = fmt.Sprintf("Walking to %d %d %d", goal.X, goal.Y, goal.Z)
		switch b.walkFar(w, func(p BlockPos) bool {
			return abs32(p.X-goal.X)+abs32(p.Z-goal.Z) <= 1 && abs32(p.Y-goal.Y) <= 1
		}, goal) {
		case navArrived:
			if b.Task.Kind == "goto" {
				b.event("Arrived at %d %d %d", goal.X, goal.Y, goal.Z)
			}
			b.setTask(BotTask{})
		case navFailed:
			b.event("Couldn't find a way to %d %d %d", goal.X, goal.Y, goal.Z)
			b.setTask(BotTask{})
		}
	case "deposit":
		b.doDeposit(w)
	case "collect":
		b.doCollect(w)
	case "fetch", "restock":
		b.doFetch(w)
	case "craft":
		b.doCraft(w)
	case "dig":
		b.doDig(w)
	case "place":
		b.doPlace(w)
	case "hunt":
		b.doHunt(w)
	case "fight":
		b.doFight(w)
	case "area":
		b.doArea(w)
	case "door":
		b.doDoor(w)
	case "sleep":
		b.doSleep(w)
	case "build":
		b.doBuild(w)
	case "smelt":
		b.doSmelt(w)
	}
}

// gravity: a bot that has nothing under it falls; true while it does
func (b *Bot) gravity(w *level.World) bool {
	pl := b.pl
	if b.stepping || b.asleep {
		return false
	}
	f := b.feet()
	if under := blockAt(w, f.add(0, -1, 0), pl.Dimension); math.Abs(pl.Y-float64(f.Y)) < 0.01 && !passableBlock(under) && !isWater(under) {
		if b.fall > 0 { // landed
			if b.fall > 3.5 {
				b.hurtBy, b.hurtTick = fmt.Sprintf("fell %d blocks", int(math.Round(b.fall))), Bots.tick
				damagePlayer(w, pl, nil, int16(math.Ceil(b.fall-3)), "gravity")
			}
			b.fall = 0
			b.path = nil
		}
		return false
	}
	if isLiquid(w, f, pl.Dimension) { // it floats in water (it doesn't dive) and lava just holds it where it is
		if b.fall > 0 { // water breaks a fall
			b.fall = 0
			b.path = nil
		}
		return false
	}
	step := math.Min(0.4, 0.1+b.fall*0.15)
	ny := pl.Y - step
	if c := int32(math.Floor(ny)); isWater(blockAt(w, BlockPos{f.X, c, f.Z}, pl.Dimension)) {
		ny = float64(c) + floatY // splashes in and floats at the top
	} else if !passable(w, BlockPos{f.X, c, f.Z}, pl.Dimension) {
		ny = float64(c + 1) // lands on top of that block
	}
	drop := pl.Y - ny
	b.fall += drop
	b.place(pl.X, ny, pl.Z)
	b.Stats.Walked -= drop // falling isn't walking
	b.anim = "fall"
	if ny < -10 {
		pl.SetHP(0)
		killPlayer(w, pl)
	}
	return true
}

var botFood = map[int16]int16{260: 4, 297: 5, 319: 3, 320: 8, 282: 10, 322: 20, 349: 2, 350: 5, 357: 1}

// forgetDeathIfDone: the mark where it died goes once it's been back there (it picks up what lies at its feet), or
// once its things have vanished anyway (5 minutes); collecting deals with the mark itself
func (b *Bot) forgetDeathIfDone() {
	d, pl := b.Death, b.pl
	if d == nil || b.Task.Kind == "collect" {
		return
	}
	if d.Time > 0 && time.Since(time.Unix(d.Time, 0)) > 6*time.Minute {
		b.Death = nil
		return
	}
	if d.Dim == pl.Dimension && math.Hypot(d.X-pl.X, d.Z-pl.Z) <= 3 && math.Abs(d.Y-pl.Y) <= 3 {
		b.Death = nil
		b.event("Back where it died")
	}
}

// eatIfHurt: low on health and not in a fight (there eating takes a turn), it eats something
func (b *Bot) eatIfHurt(w *level.World) {
	if b.pl.HP > 14 || combat.byPlayer[b.pl.GetEntityId()] != nil {
		return
	}
	if i := b.foodSlot(); i >= 0 {
		b.eatSlot(w, i)
	}
}

// foodSlot: the bag slot of the food that heals the least without going to waste (-1: none)
func (b *Bot) foodSlot() int {
	best, bestHeal := -1, int16(0)
	need := 20 - b.pl.HP
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		it := b.pl.Inventory.Items[i]
		heal, ok := botFood[it.TypeId]
		if !ok || it.Count == 0 {
			continue
		}
		// the smallest that fills it up; if none does, the biggest
		fills, bestFills := heal >= need, bestHeal >= need
		if best < 0 || fills && !bestFills || fills && bestFills && heal < bestHeal || !fills && !bestFills && heal > bestHeal {
			best, bestHeal = i, heal
		}
	}
	return best
}

// eatSlot eats one of the food in slot i, like a player does in Beta: health right away (a stew leaves its bowl)
func (b *Bot) eatSlot(w *level.World, i int) bool {
	pl := b.pl
	it := pl.Inventory.Items[i]
	heal, ok := botFood[it.TypeId]
	if !ok || it.Count == 0 || pl.HP <= 0 {
		return false
	}
	if it.TypeId == 282 {
		pl.Inventory.Items[i] = inventory.NewItem(281, 1, 0)
	} else {
		pl.Inventory.RemoveOne(int16(i))
	}
	pl.SetHP(min(20, pl.HP+heal))
	b.lastHP = pl.HP
	pl.MovementState.ArmSwing = true
	sendEquipmentChangeForHotbarSlot(w, pl)
	b.event("Ate %s (%d/20 HP)", itemName(it.TypeId, it.Metadata), pl.HP)
	return true
}

// nearestFoe: the closest monster within r blocks
func (b *Bot) nearestFoe(w *level.World, r float64) *entities.Mob {
	var foe *entities.Mob
	best := r * r
	for _, e := range w.Entities {
		m, ok := e.(*entities.Mob)
		if !ok || m.GetHP() <= 0 || m.Dimension != b.pl.Dimension || !isHostile(m) {
			continue
		}
		dx, dy, dz := m.X-b.pl.X, m.Y-b.pl.Y, m.Z-b.pl.Z
		if d := dx*dx + dy*dy + dz*dz; d < best {
			foe, best = m, d
		}
	}
	return foe
}

func isHostile(m *entities.Mob) bool {
	switch m.MobType {
	case constants.Zombie, constants.Skeleton, constants.Spider, constants.Creeper:
		return true
	}
	return false
}

// toolHelps: the item is the right kind of tool for the block (it digs faster, or it's what gets the drop)
func toolHelps(block byte, it inventory.Item) bool {
	kind, _ := toolOf(it.TypeId)
	return kind == "pickaxe" && pickaxeBlocks[block] || kind == "shovel" && shovelBlocks[block] || kind == "axe" && axeBlocks[block]
}

// equip takes the item scoring highest in hand (score <= 0: leave the hand as it is), the way a player would:
// scroll to it on the hotbar, or swap it into the held slot from the rest of the bag. Not when the owner chose.
func (b *Bot) equip(w *level.World, score func(inventory.Item) float64) {
	if b.Manual {
		return
	}
	pl := b.pl
	inv := pl.Inventory.Items
	held := int(pl.HotbarSlot)
	bestSlot, bestScore := held, score(inv[held])
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		if inv[i].TypeId == -1 && i < inventory.HotbarStart {
			continue // an empty hotbar slot counts: it's a free hand
		}
		if s := score(inv[i]); s > bestScore {
			bestSlot, bestScore = i, s
		}
	}
	if bestSlot == held {
		return
	}
	if bestSlot >= inventory.HotbarStart {
		pl.HotbarSlot = int16(bestSlot)
	} else {
		inv[bestSlot], inv[held] = inv[held], inv[bestSlot]
	}
	sendEquipmentChangeForHotbarSlot(w, pl)
}

// Hold puts the item in a slot (9-44) in the bot's hand and stops it from changing tools by itself
func (b *Bot) Hold(w *level.World, slot int) error {
	pl := b.pl
	if slot < inventory.MainInventoryStart || slot > inventory.HotbarEnd {
		return fmt.Errorf("no such slot")
	}
	if slot >= inventory.HotbarStart {
		pl.HotbarSlot = int16(slot)
	} else {
		inv := pl.Inventory.Items
		inv[slot], inv[pl.HotbarSlot] = inv[pl.HotbarSlot], inv[slot]
	}
	b.Manual, b.dig = true, nil
	sendEquipmentChangeForHotbarSlot(w, pl)
	it := pl.Inventory.Items[pl.HotbarSlot]
	if it.TypeId == -1 {
		b.event("Now working bare-handed (auto tools off)")
	} else {
		b.event("Now holding %s (auto tools off)", itemName(it.TypeId, it.Metadata))
	}
	return nil
}

// Swap exchanges two slots of the bag (9-44)
func (b *Bot) Swap(w *level.World, a, c int) error {
	if a < inventory.MainInventoryStart || a > inventory.HotbarEnd || c < inventory.MainInventoryStart || c > inventory.HotbarEnd {
		return fmt.Errorf("no such slot")
	}
	inv := b.pl.Inventory.Items
	inv[a], inv[c] = inv[c], inv[a]
	if held := int(b.pl.HotbarSlot); a == held || c == held {
		b.dig = nil
		sendEquipmentChangeForHotbarSlot(w, b.pl)
	}
	return nil
}

// Drop throws a stack out in front of the bot; it leaves it alone for a while so it doesn't pick it straight back up
func (b *Bot) Drop(w *level.World, slot int) error {
	pl := b.pl
	if slot < inventory.MainInventoryStart || slot > inventory.HotbarEnd || pl.Inventory.Items[slot].TypeId == -1 {
		return fmt.Errorf("nothing there")
	}
	it := pl.Inventory.Items[slot]
	pl.Inventory.Items[slot] = inventory.EmptyItem()
	yaw := float64(pl.Yaw) * math.Pi / 180
	vx, vz := -math.Sin(yaw)*0.4, math.Cos(yaw)*0.4
	CreateDroppedItem(w, pl.X, pl.Y+1.3, pl.Z, int32(it.TypeId), it.Count, it.Metadata, vx, 0.2, vz, 200, pl.Dimension)
	pl.MovementState.ArmSwing = true
	if slot == int(pl.HotbarSlot) {
		b.dig = nil
		sendEquipmentChangeForHotbarSlot(w, pl)
	}
	b.event("Threw out %d %s", it.Count, itemName(it.TypeId, it.Metadata))
	return nil
}

func (b *Bot) bagTotal() int {
	n := 0
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		if it := b.pl.Inventory.Items[i]; it.TypeId != -1 {
			n += int(it.Count)
		}
	}
	return n
}

// loadAround loads the chunks around the bot (a player's client asks for them; a bot has to do it itself), so what
// lies there, like the things it dropped when it died, is back in the world when it gets there, and the map page
// has the land ahead to show. The two rings next to it load at once; further out, two chunks per call (every second),
// closest first, so a long walk never makes the server stutter.
func (b *Bot) loadAround(w *level.World) {
	cx, cz, dim := level.ChunkOf(b.pl.X), level.ChunkOf(b.pl.Z), b.pl.Dimension
	far := 0
	for r := int32(0); r <= botLoadRadius; r++ {
		for dx := -r; dx <= r; dx++ {
			for dz := -r; dz <= r; dz++ {
				if max(abs32(dx), abs32(dz)) != r || w.ChunkExists(cx+dx, cz+dz, dim) {
					continue
				}
				if r > 2 {
					if far >= 2 {
						return
					}
					far++
				}
				w.GetOrCreateChunk(cx+dx, cz+dz, dim)
			}
		}
	}
}

const botLoadRadius = 4 // chunks kept loaded around a bot (the map shows 3 out)

// walkFar is walkTo for any distance: far targets are reached in hops of up to 16 blocks (one long path search
// would give up), trying a few directions when the straight way is blocked
func (b *Bot) walkFar(w *level.World, goal func(BlockPos) bool, target BlockPos) int {
	f := b.feet()
	dx, dz := float64(target.X-f.X), float64(target.Z-f.Z)
	if b.hop == nil && math.Hypot(dx, dz) <= 20 {
		return b.walkTo(w, goal, target)
	}
	if b.hop == nil {
		base := math.Atan2(dz, dx)
		for _, turn := range []float64{0, 0.5, -0.5, 1, -1, 1.6, -1.6} {
			for _, r := range []float64{16, 10} {
				x := f.X + int32(math.Round(math.Cos(base+turn)*r))
				z := f.Z + int32(math.Round(math.Sin(base+turn)*r))
				if g, ok := groundAt(w, x, z, f.Y, b.pl.Dimension); ok && abs32(g.Y-f.Y) <= 12 {
					b.hop = &g
					break
				}
			}
			if b.hop != nil {
				break
			}
		}
		if b.hop == nil {
			return navFailed
		}
	}
	hop := *b.hop
	switch b.walkTo(w, func(p BlockPos) bool { return abs32(p.X-hop.X)+abs32(p.Z-hop.Z) <= 2 && abs32(p.Y-hop.Y) <= 2 }, hop) {
	case navArrived:
		b.hop, b.hopFails = nil, 0
	case navFailed:
		b.hop = nil
		if b.hopFails++; b.hopFails > 6 {
			b.hopFails = 0
			return navFailed
		}
	}
	return navMoving
}

const botCollectRange = 48 // how far around itself it looks for things to pick up

// doCollect walks to the items lying around and picks them up: within botCollectRange blocks, and where it last
// died (up to 160 blocks away), then clears the death mark
func (b *Bot) doCollect(w *level.World) {
	pl := b.pl
	finish := func(why string) {
		if n := b.bagTotal() - b.collected; n > 0 {
			b.event("Picked up %d items%s", n, why)
		} else {
			b.event("Nothing to pick up%s", why)
		}
		b.setTask(BotTask{})
	}
	if b.invFull() {
		finish(", the bag is full")
		return
	}
	death := b.Death
	if death != nil && (death.Dim != pl.Dimension || math.Hypot(death.X-pl.X, death.Z-pl.Z) > 160) {
		death = nil
	}
	nearDeath := func(x, z float64) bool { return death != nil && math.Hypot(x-death.X, z-death.Z) <= 8 }
	var best *entities.DroppedItem
	bestD := math.MaxFloat64
	for _, e := range w.Entities {
		d, ok := e.(*entities.DroppedItem)
		if !ok || d.Dead || d.CollectorId != -1 || d.Dim != pl.Dimension {
			continue
		}
		p := BlockPos{int32(math.Floor(d.X)), int32(math.Floor(d.Y + 0.01)), int32(math.Floor(d.Z))}
		dx, dy, dz := d.X-pl.X, d.Y-pl.Y, d.Z-pl.Z
		if b.failed[p] >= 4 || !(math.Abs(dx) <= botCollectRange && math.Abs(dz) <= botCollectRange && math.Abs(dy) <= 16 || nearDeath(d.X, d.Z)) {
			continue
		}
		if dist := dx*dx + dz*dz + dy*dy; dist < bestD {
			best, bestD = d, dist
		}
	}
	if best == nil {
		if death != nil && !b.deathSeen { // its things may be in chunks nobody has loaded: go and look
			spot := BlockPos{int32(math.Floor(death.X)), int32(math.Floor(death.Y + 0.01)), int32(math.Floor(death.Z))}
			b.status = "Going back to where it died"
			switch b.walkFar(w, func(f BlockPos) bool { return abs32(f.X-spot.X)+abs32(f.Z-spot.Z) <= 3 }, spot) {
			case navArrived:
				b.deathSeen, b.wait = true, 20 // the chunks are loaded now: give the items a moment to appear
			case navFailed:
				b.deathSeen = true
				b.event("Couldn't find the way back to where it died")
			}
			return
		}
		if death != nil && b.deathSeen {
			b.Death = nil
			if b.bagTotal() > b.collected {
				b.event("Got its things back from where it died")
			} else {
				b.event("Nothing left where it died (things lying around vanish after 5 minutes)")
			}
		}
		finish("")
		return
	}
	p := BlockPos{int32(math.Floor(best.X)), int32(math.Floor(best.Y + 0.01)), int32(math.Floor(best.Z))}
	b.status = "Picking up " + itemName(int16(best.ItemId), best.Metadata)
	switch b.walkFar(w, func(f BlockPos) bool { return abs32(f.X-p.X)+abs32(f.Z-p.Z) <= 1 && abs32(f.Y-p.Y) <= 1 }, p) {
	case navArrived:
		if best.PickupDelay <= 0 { // it can be picked up now: if that doesn't happen after a few tries, it's out of reach
			b.failed[p]++
		}
		b.wait = 10
	case navFailed:
		b.failed[p] += 4
	}
}

// ---------------------------------------------------------------- mining

func (b *Bot) invFull() bool {
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		if b.pl.Inventory.Items[i].TypeId == -1 {
			return false
		}
	}
	return true
}

func (b *Bot) doMine(w *level.World) {
	t := &b.Task
	name := blockName(t.Block)
	if t.Done >= t.Want {
		b.event("Done: mined %d %s", t.Done, name)
		b.setTask(BotTask{})
		if b.Home != nil {
			b.setTask(BotTask{Kind: "deposit"})
		}
		return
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
		b.setTask(BotTask{})
		return
	}
	b.status = fmt.Sprintf("Mining %s (%d/%d)", name, t.Done, t.Want)
	if !b.canHarvest(t.Block) {
		if chest := b.homeChest(w); chest != nil && b.homeOpen(w) && !b.invFull() && bestToolSlot(chest, t.Block) >= 0 {
			b.event("No tool for %s in the bag: going home for one", name)
			resume := *t
			b.setTask(BotTask{Kind: "restock", Block: t.Block})
			b.resume = &resume
			return
		}
		if b.Manual {
			held := b.pl.Inventory.Items[b.pl.HotbarSlot]
			b.event("What it holds (%s) gets nothing out of %s. Hold a better pickaxe or turn auto tools on", itemName(held.TypeId, held.Metadata), name)
		} else {
			b.event("It needs a better pickaxe to get anything out of %s. Hand it one with /bot give", name)
		}
		b.setTask(BotTask{})
		return
	}

	// ores that came to light next to the bot come first
	for len(b.bonus) > 0 {
		p := b.bonus[0]
		blk := w.GetBlock(p.X, byte(p.Y), p.Z, b.pl.Dimension)
		if !blk.IsOre() || !reachSafely(w, b.feet(), p, b.pl.Dimension) {
			b.bonus = b.bonus[1:]
			continue
		}
		if b.digAt(w, p) {
			b.bonus = b.bonus[1:]
			b.wait = 8
		}
		return
	}

	if b.target != nil && w.GetBlock(b.target.X, byte(b.target.Y), b.target.Z, b.pl.Dimension).TypeId != t.Block {
		b.target, b.path = nil, nil
	}
	if b.target == nil {
		b.anim = "think"
		if !b.pickTarget(w) {
			b.noTarget++
			b.status = fmt.Sprintf("Looking for %s...", name)
			if b.noTarget >= 3 {
				if isOreId(t.Block) {
					b.event("No %s in sight. Tip: mine stone, it grabs any ore it uncovers", name)
				} else {
					b.event("No reachable %s nearby, stopping", name)
				}
				b.setTask(BotTask{})
				return
			}
			b.wait = 60
			b.failed = map[BlockPos]int{}
		}
		return
	}
	target := *b.target
	if reachSafely(w, b.feet(), target, b.pl.Dimension) {
		if b.digAt(w, target) {
			b.target, b.path = nil, nil
			b.wait = 12 // let the drop land and be picked up
		}
		return
	}
	switch b.walkTo(w, func(p BlockPos) bool { return reachSafely(w, p, target, b.pl.Dimension) }, target) {
	case navFailed:
		b.failed[target]++
		b.target = nil
	}
}

// canHarvest: something in the bag (or a bare hand) gets drops out of the block; in manual mode, what it holds
func (b *Bot) canHarvest(block byte) bool {
	if canHarvest(block, inventory.EmptyItem()) {
		return true
	}
	if b.Manual {
		return canHarvest(block, b.pl.Inventory.Items[b.pl.HotbarSlot])
	}
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		if it := b.pl.Inventory.Items[i]; it.TypeId != -1 && canHarvest(block, it) {
			return true
		}
	}
	return false
}

const botScanR, botScanDown, botScanUp, botNearbyCap = 16, 16, 8, 99

// Nearby lists what the bot could be sent to mine: the blocks pickTarget would consider, in the same box. It's
// looked at again every 5 seconds, or sooner when the bot has moved.
func (b *Bot) Nearby(w *level.World, fresh bool) []BotNearby {
	if b.pl == nil {
		return nil
	}
	f := b.feet()
	moved := abs32(f.X-b.nearbyFrom.X)+abs32(f.Y-b.nearbyFrom.Y)+abs32(f.Z-b.nearbyFrom.Z) > 3
	if !fresh && !moved && b.nearby != nil && Bots.tick-b.nearbyTick < 100 {
		return b.nearby
	}
	dim := b.pl.Dimension
	found := map[byte]*BotNearby{}
	for y := max(1, f.Y-botScanDown); y <= min(126, f.Y+botScanUp); y++ {
		for z := f.Z - botScanR; z <= f.Z+botScanR; z++ {
			for x := f.X - botScanR; x <= f.X+botScanR; x++ {
				if !w.IsLoaded(x, z, dim) {
					x |= 15
					continue
				}
				id := w.GetBlock(x, byte(y), z, dim).TypeId
				if !botCanMine(id) || id == 18 {
					continue
				}
				n := found[id]
				d := int(math.Sqrt(float64((x-f.X)*(x-f.X) + (y-f.Y)*(y-f.Y) + (z-f.Z)*(z-f.Z))))
				if n != nil && n.Count >= botNearbyCap && d >= n.Dist { // enough of them, and not a closer one
					continue
				}
				if !targetable(w, BlockPos{x, y, z}, dim) {
					continue
				}
				if n == nil {
					n = &BotNearby{Id: id, Name: blockName(id), Dist: d}
					found[id] = n
				}
				n.Count = min(botNearbyCap, n.Count+1)
				n.Dist = min(n.Dist, d)
			}
		}
	}
	out := []BotNearby{}
	for _, id := range BotMineable { // keep the list in a steady order
		if n := found[id]; n != nil {
			out = append(out, *n)
		}
	}
	b.nearby, b.nearbyTick, b.nearbyFrom = out, Bots.tick, f
	return out
}

// pickTarget finds the closest block of the task's kind the bot can get to
func (b *Bot) pickTarget(w *level.World) bool {
	pl := b.pl
	dim := pl.Dimension
	f := b.feet()
	type cand struct {
		p BlockPos
		d int32
	}
	var cands []cand
	const r, down, up = 16, 16, 8
	for y := max(1, f.Y-down); y <= min(126, f.Y+up); y++ {
		for z := f.Z - r; z <= f.Z+r; z++ {
			for x := f.X - r; x <= f.X+r; x++ {
				if !w.IsLoaded(x, z, dim) {
					x |= 15 // skip the rest of this chunk's row
					continue
				}
				p := BlockPos{x, y, z}
				if w.GetBlock(x, byte(y), z, dim).TypeId != b.Task.Block || b.failed[p] > 0 || !targetable(w, p, dim) {
					continue
				}
				dx, dy, dz := x-f.X, y-f.Y, z-f.Z
				cands = append(cands, cand{p, dx*dx + 2*dy*dy + dz*dz})
			}
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].d < cands[j].d })
	for i := 0; i < len(cands) && i < 4; i++ {
		c := cands[i].p
		path, ok := findPath(w, f, dim, func(p BlockPos) bool { return reachSafely(w, p, c, dim) }, c, true, 3000, b.pathOpts())
		if ok {
			b.target, b.path = &c, path
			b.noTarget = 0
			return true
		}
		b.failed[c]++
	}
	return false
}

// digAt works on one block; true once it's gone (or can't be broken)
func (b *Bot) digAt(w *level.World, p BlockPos) bool {
	pl := b.pl
	dim := pl.Dimension
	blk := w.GetBlock(p.X, byte(p.Y), p.Z, dim)
	if passableBlock(blk) {
		b.dig = nil
		return true
	}
	if b.dig == nil || b.dig.Pos != p || b.dig.Block != blk.TypeId {
		b.equip(w, func(it inventory.Item) float64 {
			s := 1000 / float64(digTicks(blk.TypeId, it))
			if crafting.HasDurability(it.TypeId) && !toolHelps(blk.TypeId, it) {
				s -= 0.5 // a tool that doesn't help here would only wear out: a free hand does as well
			}
			return s
		})
		b.dig = &botDig{Pos: p, Block: blk.TypeId, Need: digTicks(blk.TypeId, pl.Inventory.Items[pl.HotbarSlot])}
	}
	b.lookAt(float64(p.X)+0.5, float64(p.Y)+0.5, float64(p.Z)+0.5)
	b.anim = "mine"
	if b.dig.Progress%5 == 0 {
		pl.MovementState.ArmSwing = true
	}
	b.dig.Progress++
	if b.dig.Progress < b.dig.Need {
		return false
	}
	b.dig = nil
	handleMineBlockPacket(pl.Connection, packets.MineBlockPacket{Status: 2, X: p.X, Y: byte(p.Y), Z: p.Z, Face: 1}, w, pl)
	if after := w.GetBlock(p.X, byte(p.Y), p.Z, dim); after.TypeId == blk.TypeId {
		b.failed[p] += 10 // claimed or out of reach: leave it alone
		return true
	}
	name := blockName(blk.TypeId)
	b.Stats.Mined[name]++
	b.lastBreak = &botBreak{Pos: p, Block: blk.TypeId, Tick: Bots.tick}
	if b.Task.Kind == "mine" && blk.TypeId == b.Task.Block {
		b.Task.Done++
	}
	b.lookForOres(w)
	return true
}

// lookForOres queues ores the bot can now see right next to it
func (b *Bot) lookForOres(w *level.World) {
	if b.Task.Kind != "mine" {
		return
	}
	f := b.feet()
	for _, c := range []BlockPos{f, f.add(0, 1, 0)} {
		for _, d := range [][3]int32{{1, 0, 0}, {-1, 0, 0}, {0, 0, 1}, {0, 0, -1}, {0, 1, 0}, {0, -1, 0}} {
			p := c.add(d[0], d[1], d[2])
			blk := w.GetBlock(p.X, byte(p.Y), p.Z, b.pl.Dimension)
			if !blk.IsOre() || blk.TypeId == b.Task.Block || !diggable(w, p, b.pl.Dimension) || !reachSafely(w, f, p, b.pl.Dimension) {
				continue
			}
			found := false
			for _, q := range b.bonus {
				found = found || q == p
			}
			if !found {
				b.bonus = append(b.bonus, p)
				if blk.TypeId != byte(constants.CoalOre.Value) {
					b.event("Found %s at %d %d %d!", blockName(blk.TypeId), p.X, p.Y, p.Z)
				}
			}
		}
	}
}

// ---------------------------------------------------------------- going home

func (b *Bot) doDeposit(w *level.World) {
	if b.Home == nil {
		b.event("No home chest set")
		b.setTask(BotTask{})
		return
	}
	home := *b.Home
	if b.HomeDim != b.pl.Dimension {
		b.event("Home is in another dimension")
		b.setTask(BotTask{})
		return
	}
	b.status = "Walking home"
	if !touching(b.feet(), home) {
		if b.walkFar(w, func(p BlockPos) bool { return touching(p, home) }, home) == navFailed {
			b.event("Couldn't find the way home")
			b.setTask(BotTask{})
		}
		return
	}
	chest := b.homeChest(w) // (the other half, if the one it was set on is gone)
	if chest == nil {
		b.event("The home chest is gone")
		b.Home = nil
		b.setTask(BotTask{})
		return
	}
	b.lookAt(float64(home.X)+0.5, float64(home.Y)+0.5, float64(home.Z)+0.5)
	b.pl.MovementState.ArmSwing = true
	moved := map[string]int{}
	inv := b.pl.Inventory.Items
	one := b.Task.Slot // >0: just that bag slot (Store), anything in it
	for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
		it := inv[i]
		if it.TypeId == -1 || one > 0 && i != one || one == 0 && keepOnBot(it) {
			continue
		}
		before := it.Count
		storeInChest(chest, &it)
		if it.Count == 0 {
			inv[i] = inventory.EmptyItem()
		} else {
			inv[i] = it
		}
		if n := int(before - it.Count); n > 0 {
			moved[itemName(it.TypeId, it.Metadata)] += n
		}
	}
	if len(moved) == 0 {
		b.event("Nothing to put away (or the chest is full)")
	} else {
		var parts []string
		for name, n := range moved {
			b.Stats.Deposited[name] += n
			parts = append(parts, fmt.Sprintf("%d %s", n, name))
		}
		sort.Strings(parts)
		b.event("Put away %s", strings.Join(parts, ", "))
		w.MarkChestChanged(chest, b.HomeDim)
		broadcastChestContents(w, nil, chest)
	}
	resume := b.resume
	if b.homeOpen(w) && one == 0 {
		b.restock(w, chest, resume)
	}
	b.setTask(BotTask{})
	if resume != nil && b.invFull() {
		b.event("The chest is full, stopping")
	} else if resume != nil {
		b.setTask(*resume)
	}
	b.wait = 10
}

// ---------------------------------------------------------------- taking things from home

// homeOpen: it may take things out of its home chest: anywhere but in someone else's claim (where the owner
// couldn't open it either; a claim may come after the home was set)
func (b *Bot) homeOpen(w *level.World) bool {
	if b.Home == nil {
		return false
	}
	owner, claimed := w.ClaimOwner(b.Home.X, b.Home.Y, b.Home.Z, b.HomeDim)
	return !claimed || owner == b.Owner
}

func (b *Bot) homeChest(w *level.World) *inventory.Chest {
	if b.pl == nil || b.Home == nil || b.HomeDim != b.pl.Dimension {
		return nil
	}
	if c := w.GetChest(b.Home.X, b.Home.Y, b.Home.Z, b.HomeDim); c != nil {
		return c
	}
	// the half it was set on was broken: the other half of a double chest is still home
	for _, d := range [][2]int32{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
		p := b.Home.add(d[0], 0, d[1])
		if c := w.GetChest(p.X, p.Y, p.Z, b.HomeDim); c != nil && blockAt(w, p, b.HomeDim).TypeId == 54 {
			b.Home = &p
			b.event("Its home chest lost a half: home is the other half now")
			return c
		}
	}
	return nil
}

// bestToolSlot: the chest slot with the fastest tool that gets drops out of the block; -1 if there's none
func bestToolSlot(c *inventory.Chest, block byte) int {
	best, bestTicks := -1, math.MaxInt32
	for i, it := range c.Items {
		if it.TypeId == -1 || !toolHelps(block, it) || !canHarvest(block, it) {
			continue
		}
		if t := digTicks(block, it); t < bestTicks {
			best, bestTicks = i, t
		}
	}
	return best
}

// take moves a chest stack (as much as fits) into the bag; returns what moved, and the bag slot it went to
func (b *Bot) take(w *level.World, c *inventory.Chest, slot int) (string, int) {
	if slot < 0 || slot >= len(c.Items) || c.Items[slot].TypeId == -1 {
		return "", -1
	}
	it := c.Items[slot]
	before := it.Count
	touched := b.pl.Inventory.PickupItem(&it)
	if it.Count == before {
		return "", -1
	}
	if it.Count == 0 {
		c.Items[slot] = inventory.EmptyItem()
	} else {
		c.Items[slot] = it
	}
	w.MarkChestChanged(c, b.HomeDim)
	broadcastChestContents(w, nil, c)
	b.pl.MovementState.ArmSwing = true
	to := -1
	if len(touched) > 0 {
		to = int(touched[len(touched)-1])
	}
	return fmt.Sprintf("%d %s", before-it.Count, itemName(it.TypeId, it.Metadata)), to
}

// restock, at the home chest: a tool for the job it's going back to (when it has none that works), and food when
// it's hurt and has none
func (b *Bot) restock(w *level.World, c *inventory.Chest, job *BotTask) {
	if job != nil && job.Kind == "mine" && !b.canHarvest(job.Block) {
		if what, to := b.take(w, c, bestToolSlot(c, job.Block)); what != "" {
			b.event("Took %s from the chest", what)
			if b.Manual && to >= 0 { // the owner picks its tools: put the new one in its hand
				b.Hold(w, to)
			}
		} else {
			b.event("No tool for %s in the chest either", blockName(job.Block))
		}
	}
	if b.pl.HP <= 14 {
		hasFood := false
		for i := inventory.MainInventoryStart; i <= inventory.HotbarEnd; i++ {
			_, ok := botFood[b.pl.Inventory.Items[i].TypeId]
			hasFood = hasFood || ok
		}
		for i, it := range c.Items {
			if _, ok := botFood[it.TypeId]; ok && !hasFood {
				if what, _ := b.take(w, c, i); what != "" {
					b.event("Took %s from the chest to eat", what)
				}
				break
			}
		}
	}
}

// doFetch walks home, takes what it was sent for (fetch: a chest slot; restock: a tool for its job) and goes back
// to what it was doing
func (b *Bot) doFetch(w *level.World) {
	if b.Home == nil || !b.homeOpen(w) {
		b.event("It may not take things from a chest in someone else's claim")
		b.setTask(BotTask{})
		return
	}
	home := *b.Home
	if b.HomeDim != b.pl.Dimension {
		b.event("Home is in another dimension")
		b.setTask(BotTask{})
		return
	}
	b.status = "Going home to get something"
	if !touching(b.feet(), home) {
		if b.walkFar(w, func(p BlockPos) bool { return touching(p, home) }, home) == navFailed {
			b.event("Couldn't find the way home")
			b.setTask(BotTask{})
		}
		return
	}
	chest := b.homeChest(w)
	if chest == nil {
		b.event("The home chest is gone")
		b.Home = nil
		b.setTask(BotTask{})
		return
	}
	b.lookAt(float64(home.X)+0.5, float64(home.Y)+0.5, float64(home.Z)+0.5)
	resume := b.resume
	if b.Task.Kind == "fetch" {
		if what, _ := b.take(w, chest, b.Task.Slot); what != "" {
			b.event("Took %s from the chest", what)
		} else {
			b.event("Couldn't take that (gone, or the bag is full)")
		}
	} else {
		job := &BotTask{Kind: "mine", Block: b.Task.Block}
		if resume != nil {
			job = resume
		}
		b.restock(w, chest, job)
	}
	b.setTask(BotTask{})
	if resume != nil {
		b.setTask(*resume)
	}
	b.wait = 10
}

// keepOnBot: tools, weapons and food stay in the bag
func keepOnBot(it inventory.Item) bool {
	if _, ok := botFood[it.TypeId]; ok {
		return true
	}
	if kind, _ := toolOf(it.TypeId); kind != "" {
		return true
	}
	return false
}

func storeInChest(c *inventory.Chest, it *inventory.Item) {
	if inventory.IsStackable(it.TypeId) {
		for i := range c.Items {
			s := &c.Items[i]
			if it.Count == 0 {
				return
			}
			if s.TypeId == it.TypeId && s.Metadata == it.Metadata && int(s.Count) < inventory.MaxStack(s.TypeId) {
				n := min(inventory.MaxStack(s.TypeId)-int(s.Count), int(it.Count))
				s.Count += byte(n)
				it.Count -= byte(n)
			}
		}
	}
	for i := range c.Items {
		if it.Count > 0 && c.Items[i].TypeId == -1 {
			c.Items[i] = *it
			it.Count = 0
		}
	}
}

// ---------------------------------------------------------------- persistence

type botFile struct {
	Bots map[string]*Bot `json:"bots"`
	Off  bool            `json:"off,omitempty"` // an admin switched bots off (/bots off)
}

func (m *BotManager) file(w *level.World) string { return filepath.Join(w.WorldDir, "bots.json") }

func (m *BotManager) snapshot() []byte {
	for _, b := range m.bots {
		if b.pl != nil {
			b.Items = append([]inventory.Item(nil), b.pl.Inventory.Items...)
			b.Pos = &BotMark{X: b.pl.X, Y: b.pl.Y, Z: b.pl.Z, Dim: b.pl.Dimension}
			b.Held = int(b.pl.HotbarSlot)
		}
		if b.built != nil {
			b.Built = b.Built[:0]
			for p := range b.built {
				b.Built = append(b.Built, p)
			}
		}
	}
	data, err := json.MarshalIndent(botFile{Bots: m.bots, Off: m.off}, "", " ")
	for _, b := range m.bots {
		if b.pl != nil {
			b.Items = nil
		}
	}
	if err != nil {
		log.Println("bots: failed to encode:", err)
		return nil
	}
	return data
}

func (m *BotManager) write(path string, data []byte) {
	if data == nil {
		return
	}
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Println("bots: failed to save:", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		err = os.Rename(tmp, path)
		if err != nil {
			log.Println("bots: failed to save:", err)
		}
	} else {
		log.Println("bots: failed to save:", err)
	}
}

// Save writes bots.json in the background (call on the world goroutine)
func (m *BotManager) Save(w *level.World) {
	data, path := m.snapshot(), m.file(w)
	go m.write(path, data)
}

// SaveSync writes bots.json now (call on the world goroutine, e.g. on shutdown)
func (m *BotManager) SaveSync(w *level.World) { m.write(m.file(w), m.snapshot()) }

// Load reads bots.json and puts back the bots that were out when the server stopped
func (m *BotManager) Load(w *level.World) {
	raw, err := os.ReadFile(m.file(w))
	if err != nil {
		if !os.IsNotExist(err) {
			log.Println("bots: failed to read bots.json:", err)
		}
		return
	}
	var f botFile
	if err := json.Unmarshal(raw, &f); err != nil {
		log.Println("bots: failed to parse bots.json:", err)
		return
	}
	m.off = f.Off
	if m.off {
		log.Println("bots: switched off (/bots on to allow them again)")
	}
	for owner, b := range f.Bots {
		b.Owner = owner
		m.bots[owner] = b
		m.Get(owner) // fills the maps
		if b.Spawned && m.off {
			b.Spawned = false
		}
		if b.Spawned {
			task := b.Task
			b.Spawned = false
			if err := m.Spawn(w, b, ""); err != nil {
				log.Printf("bots: couldn't bring back %s's bot: %v", owner, err)
				continue
			}
			b.setTask(task)
		}
	}
	log.Printf("bots: loaded %d bots", len(f.Bots))
}

// ---------------------------------------------------------------- browser sign-in

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomString(alphabet string, n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(buf)
}

// NewLinkCode gives the owner a short code to type into the browser page
func (m *BotManager) NewLinkCode(owner string) string {
	for code, c := range m.codes {
		if c.Owner == owner {
			delete(m.codes, code)
		}
	}
	code := randomString("ABCDEFGHJKLMNPQRSTUVWXYZ23456789", 6)
	m.codes[code] = botCode{Owner: owner, Expires: time.Now().Add(botLinkCodeTTL)}
	return code
}

// UseLinkCode trades a code for a browser session token; "" if the code is wrong, old, or someone else's
func (m *BotManager) UseLinkCode(name, code string) (owner, token string) {
	code = strings.ToUpper(strings.TrimSpace(code))
	c, ok := m.codes[code]
	if !ok || !strings.EqualFold(c.Owner, name) || time.Now().After(c.Expires) {
		return "", ""
	}
	delete(m.codes, code)
	return c.Owner, m.NewSession(c.Owner)
}

// NewSession makes a browser session token for the owner (the caller checked who they are)
func (m *BotManager) NewSession(owner string) string {
	b := m.Get(owner)
	token := randomString("abcdefghijklmnopqrstuvwxyz0123456789", 40)
	b.Tokens = append(b.Tokens, hashToken(token))
	if len(b.Tokens) > 5 {
		b.Tokens = b.Tokens[len(b.Tokens)-5:]
	}
	return token
}

// BySession finds the bot a browser session token belongs to
func (m *BotManager) BySession(token string) *Bot {
	if token == "" {
		return nil
	}
	h := hashToken(token)
	for _, b := range m.bots {
		for _, t := range b.Tokens {
			if t == h {
				return b
			}
		}
	}
	return nil
}

func (m *BotManager) Logout(b *Bot, token string) {
	h := hashToken(token)
	for i, t := range b.Tokens {
		if t == h {
			b.Tokens = append(b.Tokens[:i], b.Tokens[i+1:]...)
			return
		}
	}
}
