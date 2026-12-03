package packethandler

import (
	// "log"
	"math"
	"math/rand"

	"github.com/leNicDev/retromc/constants"
	"github.com/leNicDev/retromc/crafting"
	"github.com/leNicDev/retromc/entities"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/packet/packets"
	"github.com/leNicDev/retromc/player"
)

func DropInventory(
	world *level.World,
	inv *inventory.Inventory,
	x, y, z float64,
	dim int32,
) {
	world.ScatterItems(inv.Items, x, y, z, dim, 60)
	for i := range inv.Items {
		inv.Items[i] = inventory.EmptyItem()
	}
}

func CreateDroppedItem(w *level.World, x, y, z float64, itemId int32, amount byte, meta uint16, velX, velY, velZ float64, pickupDelay, dim int32) *entities.DroppedItem {
	entityId := w.AddDroppedItem(x, y, z, itemId, amount, meta, pickupDelay, dim, velX, velY, velZ)
	e, _ := w.Entities[entityId]
	d, _ := e.(*entities.DroppedItem)
	d.MovementState.VelocityX = velX
	d.MovementState.VelocityY = velY
	d.MovementState.VelocityZ = velZ
	d.MovementState.X = x
	d.MovementState.Y = y
	d.MovementState.Z = z
	d.MovementState.VelocityChanged = true
	return d
}

func dmgGiven(typeId int16) (int16, bool) {
	if typeId == constants.WoodenAxe.Value || typeId == constants.GoldAxe.Value {
		return 3, true
	}
	if typeId == constants.WoodenShovel.Value || typeId == constants.GoldShovel.Value {
		return 1, true
	}
	if typeId == constants.WoodenSword.Value || typeId == constants.GoldSword.Value {
		return 4, true
	}
	if typeId == constants.WoodenPickaxe.Value || typeId == constants.GoldPickaxe.Value {
		return 2, true
	}

	if typeId == constants.StoneSword.Value {
		return 6, true
	}

	if typeId == constants.IronSword.Value {
		return 8, true
	}

	if typeId == constants.DiamondSword.Value {
		return 10, true
	}

	if typeId == constants.StoneAxe.Value {
		return 4, true
	}

	if typeId == constants.IronAxe.Value {
		return 5, true
	}

	if typeId == constants.DiamondAxe.Value {
		return 6, true
	}

	if typeId == constants.StonePickaxe.Value {
		return 3, true
	}

	if typeId == constants.IronPickaxe.Value {
		return 4, true
	}

	if typeId == constants.DiamondPickaxe.Value {
		return 5, true
	}

	if typeId == constants.StoneShovel.Value {
		return 2, true
	}

	if typeId == constants.IronShovel.Value {
		return 3, true
	}

	if typeId == constants.DiamondShovel.Value {
		return 4, true
	}

	return 1, false
}

// helmet, chestplate, leggings, boots
var armorProtection = [4]int{3, 8, 6, 3}

func dmgReduced(world *level.World, pl *player.Player, items []inventory.Item, dmg int16) int16 {
	for slot := 5; slot <= 8; slot++ {
		if items[slot].TypeId == -1 {
			continue
		}
		items[slot].Metadata++
		SendSetSlot(pl.Connection, 0, int16(slot), items[slot])
		if crafting.Durability(items[slot].TypeId) <= items[slot].Metadata {
			items[slot] = inventory.EmptyItem()
			SendSetSlot(pl.Connection, 0, int16(slot), inventory.EmptyItem())
			sendSetEquipment(world, int16(slot), -1, pl.GetEntityId())
		}
	}

	total, remaining, max := 0, 0, 0
	for i, prot := range armorProtection {
		item := items[5+i]
		if item.TypeId == -1 {
			continue
		}
		d := int(crafting.Durability(item.TypeId))
		total += prot
		max += d
		remaining += d - int(item.Metadata)
	}
	armor := 0
	if max > 0 {
		armor = (total-1)*remaining/max + 1
	}
	scaled := int(dmg)*(25-armor) + pl.DmgCarry
	pl.DmgCarry = scaled % 25
	return int16(scaled / 25)
}

const playerMaxHurtTime = 20

const (
	knockbackVelocityDampening = 0.5
	knockbackHorizontal        = 0.4
	knockbackVertical          = 0.4
)

func applyKnockback(w *level.World, attacker, victim constants.Entity) {
	aX, _, aZ := attacker.GetPosition()
	viX, _, viZ := victim.GetPosition()
	dx := aX - viX
	dz := aZ - viZ
	dist := math.Sqrt(dx*dx + dz*dz)

	if dist < 1e-4 {
		dx = (rand.Float64() - rand.Float64()) * 0.01
		dz = (rand.Float64() - rand.Float64()) * 0.01
		dist = math.Sqrt(dx*dx + dz*dz)
	}
	dx /= dist
	dz /= dist

	vX, vY, vZ := victim.GetVelocity()
	vX *= knockbackVelocityDampening
	vZ *= knockbackVelocityDampening
	vX -= dx * knockbackHorizontal
	vZ -= dz * knockbackHorizontal
	vY = math.Min(vY+knockbackVertical, knockbackVertical)

	ev := packets.EntityVelocityPacket{
		EntityId: victim.GetEntityId(),
		Vx:       vX,
		Vy:       vY,
		Vz:       vZ,
	}

	if mob, ok := victim.(*entities.Mob); ok {
		mob.ApplyKnockback(vX, vY, vZ)
	}

	if vPl, ok := victim.(*player.Player); ok {
		vPl.MovementState.VelocityChanged = true
		vPl.MovementState.UntrackVelocityIn = 60
		vPl.MovementState.VelocityX = vX
		vPl.MovementState.VelocityY = vY
		vPl.MovementState.VelocityZ = vZ

		vPl.Connection.Write(ev.Serialize())
	}
}

func handleInteractWithEntityPacket(p packets.InteractWithEntityPacket, pl *player.Player, world *level.World, tracker *entities.EntityTracker) {
	player := pl
	other, ok := world.Entities[p.EntityId]
	if !ok || p.EntityId == pl.GetEntityId() {
		return
	}

	if p.Attack {
		// turn-based combat: hitting a mob is a turn in a fight (sneak + hit: a heavy attack); no PvP
		if victim, ok := world.Players[other.GetEntityId()]; ok {
			pvpOff(pl, victim)
			return
		}
		if mob, ok := other.(*entities.Mob); ok && turnBased {
			combat.playerAttacks(pl, mob, pl.IsSneaking, 0)
			return
		}
		oldHP := other.GetHP()
		// already dead: don't drop loot / broadcast death again
		if oldHP <= 0 {
			return
		}
		if victim, ok := world.Players[other.GetEntityId()]; ok && (victim.IsCreative || victim.AuthPending) {
			return
		}
		item := pl.Inventory.Items[pl.HotbarSlot]
		dmg := int16(1)
		given := false
		if item.TypeId != -1 {
			dmg, given = dmgGiven(item.TypeId)
			if given {
				item.Metadata++
				SendSetSlot(pl.Connection, 0, pl.HotbarSlot, item)
				if crafting.Durability(item.TypeId) <= item.Metadata {
					item = inventory.EmptyItem()
					SendSetSlot(pl.Connection, 0, pl.HotbarSlot, item)
				}
				pl.Inventory.Items[pl.HotbarSlot] = item
			}
		}
		if mob, ok := other.(*entities.Mob); ok {
			if _, fresh := mob.Hurt(world, dmg); fresh {
				applyKnockback(world, pl, mob)
			}
			mob.SetTargetForced(pl.GetEntityId())
			return
		}

		if other.GetEntityType() == constants.Player {
			otherPlayer := world.Players[other.GetEntityId()]
			dmg = dmgReduced(world, otherPlayer, otherPlayer.Inventory.Items, dmg)
			SendSetHealth(otherPlayer.Connection, uint16(oldHP-dmg))
			otherPlayer.MovementState.IsHurt = true
		}

		newHP := oldHP - dmg
		other.SetHP(newHP)

		eType := other.GetEntityType()
		if eType == constants.Player {
			applyKnockback(world, pl, other)
		}

		if eType == constants.Ridable {
			r, _ := other.(*entities.RideableEntity)
			r.MovementState.IsHurt = true
		}

		if newHP <= 0 {
			if other.GetEntityType() == constants.Player {
				cMsgPkt := packets.ChatMessagePacket{
					Message: other.GetName() + " was killed by " + player.Username,
				}
				world.BroadcastPacket(cMsgPkt.Serialize())
				world.RelayEvent(other.GetName(), cMsgPkt.Message)

				killPlayer(world, world.Players[other.GetEntityId()])
			}

			if other.GetEntityType() == constants.Ridable {
				// log.Println("Killing Ridable")
				ridable, _ := other.(*entities.RideableEntity)
				if ridable.ObjectType == constants.ObjectBoat {
					ridable.ShouldDespawn = true
					x, y, z := other.GetPosition()
					world.DropItemFromMinedBlock(x, y, z, constants.Boat.Value, 0, 1, other.GetDim(), 5)

				}
				if ridable.ObjectType == constants.ObjectMinecart {
					ridable.ShouldDespawn = true
					x, y, z := other.GetPosition()
					world.DropItemFromMinedBlock(x, y, z, constants.Minecart.Value, 0, 1, other.GetDim(), 5)
				}
			}
		}
		return
	}

	pl.MovementState.ArmSwing = true
	if mob, ok := other.(*entities.Mob); ok {
		if pl.Inventory.Items[pl.HotbarSlot].TypeId == constants.Shears.Value && mob.Shear(world) {
			damageHeldItemOnDig(pl)
		}
		return
	}
	if other.GetEntityType() == constants.Ridable {
		ridable, _ := other.(*entities.RideableEntity)
		if pl.IsRiding != -1 {
			pl.OnGround = true
			pl.IsRiding = -1
			tracker.SendToViewersAndSelf(world, pl.GetEntityId(), packets.PlayerEntityMetadataPacketRiding(pl, false))
			tracker.SendToViewersAndSelf(world, pl.GetEntityId(), packets.NewAddPassengerPacket(pl.GetEntityId(), -1))
			ridable.PassengerEntityId = -1
			pl.Immune = 75
			// log.Printf("%s got off", pl.Username)
		} else {
			tracker.SendToViewersAndSelf(world, pl.GetEntityId(), packets.PlayerEntityMetadataPacketRiding(pl, true))
			tracker.SendToViewersAndSelf(world, pl.GetEntityId(), packets.NewAddPassengerPacket(pl.GetEntityId(), other.GetEntityId()))
			pl.IsRiding = other.GetEntityId()
			ridable.PassengerEntityId = pl.GetEntityId()
			pl.Lx = pl.X
			pl.Ly = pl.Y
			pl.Lz = pl.Z
			pl.OnGround = false
			// log.Printf("%s got on", pl.Username)

		}
	}
}

func handlePlayerActionPacket(p packets.PlayerActionPacket, pl *player.Player, world *level.World) {
	if p.ActionId == 1 {
		pl.MovementState.SneakChanged = true
		pl.IsSneaking = true
		if pl.Skywalk {
			updateSkywalk(world, pl)
		}
	}
	if p.ActionId == 2 {
		pl.MovementState.SneakChanged = true
		pl.IsSneaking = false
	}
	if p.ActionId == 3 {
		// log.Println("Clicked Leave Bed Button")
		world.RemoveSleeper(pl)
		p := packets.AnimationPacket{PlayerId: pl.GetEntityId(), Animation: 3}
		pl.Connection.Write(p.Serialize())
		pl.MovementState.GotUp = true
	}
}

func HurtPlayer(world *level.World, pl *player.Player, attacker constants.Entity, dmg int16) int16 {
	cause := "an explosion"
	if killer, ok := attacker.(*player.Player); ok {
		cause = killer.Username
	} else if attacker != nil {
		cause = "a " + attacker.GetName()
	}
	return damagePlayer(world, pl, attacker, dmg, cause)
}

func damagePlayer(world *level.World, pl *player.Player, attacker constants.Entity, dmg int16, cause string) int16 {
	if pl.HP <= 0 || pl.IsCreative || pl.AuthPending || dmg <= 0 {
		return pl.HP
	}
	fresh := true
	if pl.HurtTime > playerMaxHurtTime/2 {
		if dmg <= pl.LastDamage {
			return pl.HP
		}
		dmg, pl.LastDamage = dmg-pl.LastDamage, dmg
		fresh = false
	} else {
		pl.LastDamage = dmg
		pl.HurtTime = playerMaxHurtTime
	}
	dmg = dmgReduced(world, pl, pl.Inventory.Items, dmg)
	pl.SetHP(max(pl.HP-dmg, 0))
	SendSetHealth(pl.Connection, uint16(pl.HP))
	if fresh {
		pl.MovementState.IsHurt = true
		if attacker != nil {
			applyKnockback(world, attacker, pl)
		}
	}
	if pl.HP == 0 {
		msg := packets.ChatMessagePacket{Message: pl.GetName() + " was killed by " + cause}
		world.BroadcastPacket(msg.Serialize())
		world.RelayEvent(pl.GetName(), msg.Message)
		killPlayer(world, pl)
	}
	return pl.HP
}

func killPlayer(world *level.World, pl *player.Player) {
	pl.DespawnIn = 21
	DropInventory(world, &pl.Inventory, pl.X, pl.Y, pl.Z, pl.GetDim())
}

func AttackEntity(world *level.World, victim, attacker constants.Entity, dmg int16) bool {
	switch v := victim.(type) {
	case *entities.Mob:
		if pl, ok := attacker.(*player.Player); ok && turnBased { // a player's arrow: a turn in a fight, like a hit
			combat.playerAttacks(pl, v, false, dmg)
			return true
		}
		_, fresh := v.Hurt(world, dmg)
		if fresh && attacker != nil {
			applyKnockback(world, attacker, v)
		}
		return fresh
	case *player.Player:
		if v.HP <= 0 || v.IsCreative {
			return false
		}
		if pl, ok := attacker.(*player.Player); ok { // no PvP, bows included
			pvpOff(pl, v)
			return false
		}
		HurtPlayer(world, v, attacker, dmg)
		return true
	}
	return false
}
