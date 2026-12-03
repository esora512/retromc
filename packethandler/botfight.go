package packethandler

// Real-time fighting (with turnBased off): mobs fight as in vanilla Beta, and a bot told to attack a mob walks up to
// it and keeps swinging what it holds at it, and at the monsters around it, until none are left; then it goes back
// to what it was doing. Whatever it's doing, it hits back at monsters that come within reach.

import (
	"fmt"
	"math"
	"sort"

	"github.com/leNicDev/retromc/crafting"
	"github.com/leNicDev/retromc/entities"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
)

const (
	botReach      = 3.2  // how far it hits (a player's reach is about 3 blocks for mobs)
	botSwingTicks = 10   // a swing every half second: a mob can't be hurt again sooner anyway (Beta's 10 ticks)
	botFightNear  = 8.0  // after its target, it takes on the monsters this close
	botFightGive  = 72.0 // a target further than this got away (an order reaches 64)
)

// swing hits m with what it holds, like a player's attack (the item's damage, and wear on a tool or weapon), and
// the other monsters within reach with it
func (b *Bot) swing(w *level.World, m *entities.Mob) {
	pl := b.pl
	b.swungAt = Bots.tick
	b.lookAt(m.X, m.Y+1, m.Z)
	pl.MovementState.ArmSwing = true
	b.anim = "fight"
	dmg := int16(1)
	item := pl.Inventory.Items[pl.HotbarSlot]
	if item.TypeId != -1 {
		if d, given := dmgGiven(item.TypeId); given {
			dmg = d
			if crafting.HasDurability(item.TypeId) {
				item.Metadata++
				if item.Metadata >= crafting.Durability(item.TypeId) {
					b.event("Its %s broke", itemName(item.TypeId, 0))
					item = inventory.EmptyItem()
				}
				pl.Inventory.Items[pl.HotbarSlot] = item
				sendEquipmentChangeForHotbarSlot(w, pl)
			}
		}
	}
	// a sweep: what it aims at, and every other monster within reach, at once (it's often more than one)
	hit := func(t *entities.Mob) {
		if _, fresh := t.Hurt(w, dmg); fresh {
			applyKnockback(w, pl, t)
		}
		t.SetTargetForced(pl.GetEntityId())
		if t.HP <= 0 {
			b.Stats.Kills++
			b.event("Beat the %s", mobName(t))
		}
	}
	hit(m)
	for _, e := range w.Entities {
		o, ok := e.(*entities.Mob)
		if !ok || o == m || o.HP <= 0 || o.Dimension != pl.Dimension || !isHostile(o) {
			continue
		}
		dx, dy, dz := o.X-pl.X, o.Y-pl.Y, o.Z-pl.Z
		if dx*dx+dy*dy+dz*dz <= botReach*botReach {
			hit(o)
		}
	}
}

// inReach: the closest live mob within reach (monsters only unless any is true)
func (b *Bot) inReach(w *level.World, any bool) *entities.Mob {
	var best *entities.Mob
	bd := botReach * botReach
	for _, e := range w.Entities {
		m, ok := e.(*entities.Mob)
		if !ok || m.HP <= 0 || m.Dimension != b.pl.Dimension || !any && !isHostile(m) {
			continue
		}
		dx, dy, dz := m.X-b.pl.X, (m.Y+0.9)-(b.pl.Y+0.9), m.Z-b.pl.Z
		if d := dx*dx + dy*dy + dz*dz; d < bd {
			best, bd = m, d
		}
	}
	return best
}

// defend: on any job but a fight, it hits back at a monster within reach (its job waits meanwhile). true: it did.
func (b *Bot) defend(w *level.World) bool {
	if turnBased || b.NoDefend || b.Task.Kind == "fight" || b.asleep {
		return false
	}
	m := b.inReach(w, false)
	if m == nil {
		return false
	}
	if Bots.tick-b.swungAt >= botSwingTicks {
		b.swing(w, m)
	}
	b.status, b.anim = "Fighting off a "+mobName(m), "fight"
	return true
}

// attackOrder: go after mob id (the attack order, real time)
func (b *Bot) attackOrder(w *level.World, args []string) (string, error) {
	var m *entities.Mob
	if len(args) > 0 {
		var id int
		if _, err := fmt.Sscan(args[0], &id); err != nil {
			return "", fmt.Errorf("attack what?")
		}
		mob, ok := w.Entities[int32(id)].(*entities.Mob)
		if !ok || mob.HP <= 0 || mob.Dimension != b.pl.Dimension {
			return "", fmt.Errorf("there's nothing to attack there")
		}
		m = mob
	} else if m = b.nearestFoe(w, 16); m == nil { // no target given: the closest monster
		return "", fmt.Errorf("there are no monsters around")
	}
	if distTo(b.pl, m) > 64 {
		return "", fmt.Errorf("that's too far away, pick one within 64 blocks")
	}
	resume := b.Task
	if resume.Kind == "fight" && b.resume != nil {
		resume = *b.resume
	}
	b.setTask(BotTask{Kind: "fight", Slot: int(m.EntityId)})
	if resume.Kind == "mine" || resume.Kind == "build" || resume.Kind == "area" {
		b.resume = &resume
	}
	b.event("Going after the %s", mobName(m))
	return "Going after it", nil
}

// doFight: walk up to the target and keep hitting it, and the monsters near it; then back to the old job
func (b *Bot) doFight(w *level.World) {
	pl := b.pl
	m, ok := w.Entities[int32(b.Task.Slot)].(*entities.Mob)
	if !ok || m.HP <= 0 || m.Dimension != pl.Dimension || distTo(pl, m) > botFightGive {
		if next := b.nearestFoe(w, botFightNear); next != nil { // the next one around
			b.Task.Slot = int(next.EntityId)
			b.clearNav()
			return
		}
		why := "Fight over"
		if ok && m.HP > 0 {
			why = fmt.Sprintf("The %s got away", mobName(m))
		}
		b.event("%s", why)
		resume := b.resume
		b.setTask(BotTask{})
		if resume != nil {
			b.setTask(*resume)
		}
		return
	}
	b.status = "Fighting the " + mobName(m)
	if Bots.tick-b.swungAt >= botSwingTicks {
		if distTo(pl, m) <= botReach {
			b.clearNav()
			b.swing(w, m)
			return
		}
		if o := b.inReach(w, false); o != nil { // one that came close on the way
			b.swing(w, o)
		}
	}
	if distTo(pl, m) <= botReach-0.3 {
		b.anim = "fight"
		b.lookAt(m.X, m.Y+1, m.Z)
		return
	}
	at := BlockPos{int32(math.Floor(m.X)), int32(math.Floor(m.Y + 0.01)), int32(math.Floor(m.Z))}
	if abs32(at.X-b.Task.Goal.X)+abs32(at.Z-b.Task.Goal.Z)+abs32(at.Y-b.Task.Goal.Y) >= 2 && !b.stepping {
		b.Task.Goal = at // it moved: a new way there
		b.clearNav()
	}
	close := func(p BlockPos) bool {
		return math.Hypot(float64(p.X)+0.5-m.X, float64(p.Z)+0.5-m.Z) <= botReach-0.7 && math.Abs(float64(p.Y)-m.Y) <= 2
	}
	if b.walkTo(w, close, at) == navFailed {
		b.Task.Done++
		if b.Task.Done > 3 {
			b.event("Couldn't get to the %s", mobName(m))
			b.Task.Slot = -1 // the next one around, or done
		}
	}
}

// realtimeView: the mob it's after and the monsters close by that are after it (or within reach), with their health;
// nil when there are none
func (b *Bot) realtimeView(w *level.World) *CombatView {
	pl := b.pl
	me := pl.GetEntityId()
	v := &CombatView{Realtime: true, Enemies: []EnemyView{}, Log: []string{}}
	add := func(m *entities.Mob, target bool) {
		v.Enemies = append(v.Enemies, EnemyView{Id: m.EntityId, Name: mobName(m), HP: max(0, m.HP), Max: entities.MaxHealth(m.MobType),
			Dist: math.Round(distTo(pl, m)*10) / 10, Turn: target})
	}
	var target *entities.Mob
	if b.Task.Kind == "fight" {
		if m, ok := w.Entities[int32(b.Task.Slot)].(*entities.Mob); ok && m.HP > 0 && m.Dimension == pl.Dimension {
			target = m
			add(m, true)
		}
	}
	for _, e := range w.Entities {
		m, ok := e.(*entities.Mob)
		if !ok || m == target || m.HP <= 0 || m.Dimension != pl.Dimension {
			continue
		}
		d := distTo(pl, m)
		if d <= botReach && isHostile(m) || d <= botFightNear && m.TargetId == me {
			add(m, false)
		}
	}
	if len(v.Enemies) == 0 {
		return nil
	}
	if len(v.Enemies) > 1 { // the target first, then the closest
		rest := v.Enemies[1:]
		if target == nil {
			rest = v.Enemies
		}
		sort.Slice(rest, func(i, j int) bool { return rest[i].Dist < rest[j].Dist })
	}
	if len(v.Enemies) > 6 {
		v.Enemies = v.Enemies[:6]
	}
	return v
}
