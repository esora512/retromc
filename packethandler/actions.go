package packethandler

// What addons may do with a player that has no client behind it (a helper bot): the same actions a connected
// player's packets cause, and the small game rules they need, so an addon's player follows the server's rules.

import (
	"net"
	"time"

	"github.com/leNicDev/retromc/constants"
	"github.com/leNicDev/retromc/entities"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/packet/packets"
	"github.com/leNicDev/retromc/player"
)

// PlayerEyeHeight: how far above its feet a player's eyes are
const PlayerEyeHeight = playerEyeHeight

// Dig is pl digging, as its Player Digging packet would (status 0 starts, 2 finishes)
func Dig(w *level.World, pl *player.Player, p packets.MineBlockPacket) {
	handleMineBlockPacket(pl.Connection, p, w, pl)
}

// Place is pl placing what it holds, or using the block it points at, as its Player Block Placement packet would
func Place(w *level.World, pl *player.Player, p packets.PlaceBlockPacket) {
	handlePlaceBlockPacket(pl.Connection, p, w, pl)
}

// UseBed: pl lies down in the bed at p (false: it can't now)
func UseBed(w *level.World, pl *player.Player, bed *constants.WBlock, p packets.PlaceBlockPacket) bool {
	return interactWithBed(bed, w, pl, p)
}

// UseDoor opens or shuts the door at x, y, z for pl
func UseDoor(w *level.World, pl *player.Player, x, y, z, dim int32) {
	interactWithDoor(pl, w, x, y, z, dim)
}

// DoorOpen and DoorTop: what a door block's metadata says
func DoorOpen(meta byte) bool { return int(meta) < len(doorStates) && doorStates[meta].open }
func DoorTop(meta byte) bool  { return int(meta) < len(doorStates) && doorStates[meta].top }

// SendHeldItem shows everyone what pl now holds
func SendHeldItem(w *level.World, pl *player.Player) { sendEquipmentChangeForHotbarSlot(w, pl) }

// SendChestContents tells everyone who has the chest open what's in it now (source: who changed it, or nil)
func SendChestContents(w *level.World, source *player.Player, chest *inventory.Chest) {
	broadcastChestContents(w, source, chest)
}

// Knockback pushes victim away from attacker, as a hit does
func Knockback(w *level.World, attacker, victim constants.Entity) {
	applyKnockback(w, attacker, victim)
}

// WeaponDamage: what a hit with the item does (false: it's no weapon or tool, a hit does 1)
func WeaponDamage(itemId int16) (int16, bool) { return dmgGiven(itemId) }

// CanHarvest: whether breaking the block with held gives its drop
func CanHarvest(block byte, held inventory.Item) bool { return canHarvest(block, held) }

// DamagePlayer hurts pl (cause: for the death message); it returns its health after
func DamagePlayer(w *level.World, pl *player.Player, attacker constants.Entity, dmg int16, cause string) int16 {
	return damagePlayer(w, pl, attacker, dmg, cause)
}

// KillPlayer: pl dies, dropping what it carries
func KillPlayer(w *level.World, pl *player.Player) { killPlayer(w, pl) }

// SendMessage sends pl chat lines in the server's message colour
func SendMessage(pl *player.Player, lines ...string) { sendDebugMessage(pl, lines...) }

// ChatAllowed: pl may talk now (not muted, not spamming); MuteLeft: how long pl is still muted for
func ChatAllowed(w *level.World, pl *player.Player) bool      { return allowChat(pl, w) }
func MuteLeft(pl *player.Player, now time.Time) time.Duration { return muteRemaining(pl, now) }

func RunCommand(w *level.World, pl *player.Player, t *entities.EntityTracker, line string) {
	handleChatMessageInPacket(packets.ChatMessagePacket{Message: line}, pl, w, t)
}

// RemoteIP: the address a connection comes from, without the port
func RemoteIP(conn net.Conn) string { return remoteIP(conn) }
