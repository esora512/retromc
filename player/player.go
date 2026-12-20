package player

import (
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"fmt"
	"strings"

	"github.com/leNicDev/retromc/constants"
	"github.com/leNicDev/retromc/crafting"
	"github.com/leNicDev/retromc/inventory"
)

const (
	PLAYER_INVENTORY_SIZE = 45
)

type InventoryType int

type PlayerChest struct {
	X, Y, Z, Dim int32
}

type PlayerDispenser struct {
	X, Y, Z, Dim int32
}

type PlayerFurnace struct {
	X, Y, Z, Dim int32
}

const (
	PlayerInventory    InventoryType = 0
	WorkbenchInventory InventoryType = 1
	ChestInventory     InventoryType = 2
	DispenserInventory InventoryType = 3
	FurnaceInventory   InventoryType = 4
)

type SelectedItem struct {
	Selected     bool
	Item         inventory.Item
	Slot         int16
	ActionNumber int16
	RightClick   bool
}

func (si *SelectedItem) Print() {
	if !si.Selected {
		// log.Println("No item selected")
		return
	}
	// log.Printf("Item selected: %+v", si.Item)
}

func (si *SelectedItem) Clear() {
	si.Selected = false
	si.Item = inventory.Item{TypeId: -1, Count: 0, Metadata: 0}
	si.Slot = -1
	si.ActionNumber = -1
	si.RightClick = false
}

func (si *SelectedItem) SetItem(item inventory.Item, slot int16, actionNumber int16, rightClick bool) {
	si.Item = item
	si.Slot = slot
	si.ActionNumber = actionNumber
	si.RightClick = rightClick
	si.Selected = true
}

func (si *SelectedItem) SetItemV2(item inventory.Item, slot int16, actionNumber int16, rightClick bool) {
	si.Item.Count += item.Count
	si.Slot = slot
	si.ActionNumber = actionNumber
	si.RightClick = rightClick
	si.Selected = true
}

type ChunkCoord struct {
	X, Z int32
}

type ChunkAck struct {
	Id     int16
	Bytes  int
	SentAt time.Time
}

type ChunkSet map[ChunkCoord]struct{}

func (s ChunkSet) Has(x, z int32) bool {
	_, ok := s[ChunkCoord{X: x, Z: z}]
	return ok
}

func (s ChunkSet) Set(x, z int32) {
	s[ChunkCoord{X: x, Z: z}] = struct{}{}
}

func (pl *Player) GetLoggedIn() bool {
	return pl.LoggedIn
}

func (pl *Player) GetDim() int32 {
	return pl.Dimension
}

func (pl *Player) GetVelocity() (float64, float64, float64) {
	return pl.Vx, pl.Vy, pl.Vz
}

func (pl *Player) GetMovementState() *constants.MovementState {
	return &pl.MovementState
}

func (pl *Player) GetEntityType() constants.EntityType {
	return constants.Player
}

type Player struct {
	FallDistance float64
	Username     string
	EntityId     int
	Connection   net.Conn
	Inventory    inventory.Inventory
	SelectedItem SelectedItem
	HotbarSlot   int16
	HotbarLocked atomic.Bool // locked while a BlockPlacement is being processed

	// Last valid position, used for boundary rubber-banding.
	X, Y, Z              float64
	Vx, Vy, Vz           float64
	Lx, Ly, Lz           float64
	Stance               float64
	Yaw, Pitch           float32
	LYaw, LPitch         float32
	OnGround             bool
	Workbench            inventory.Workbench
	InventoryType        InventoryType
	Chest                PlayerChest
	Dispenser            PlayerDispenser
	Furnace              PlayerFurnace
	TimeStarted          bool
	LoggedIn             bool
	IsRiding             int32
	BelowZeroHeightCount int
	IsCreative           bool
	DebugBlock           bool
	FillSelect           bool
	FillCorners          [][3]int32
	FillDim              int32
	ServerId             string
	HandshakeName        string
	Offline              bool
	AuthPending          bool

	SentChunks           ChunkSet
	RequestedChunks      ChunkSet
	PendingChunks        ChunkSet
	ChunkBytesInFlight   int
	ChunkAcks            []ChunkAck
	NextChunkAck         int16
	LastChunkX           int32
	LastChunkZ           int32
	HasInitializedChunks bool
	Dimension            int32

	HP     int16
	Immune int64

	InvLocked     bool
	InvLockWindow byte
	InvLockAction int16

	HurtTime   int
	LastDamage int16
	DmgCarry   int

	DespawnIn     int
	IsDead        bool
	MovementState constants.MovementState

	LastUpdateX  float64
	LastUpdateZ  float64
	LastDim      int32
	SentChunksMu sync.Mutex

	IsSneaking bool

	ChainMiningEnabled bool

	BedX, BedZ int32
	BedY       byte

	HasBedSpawn          bool
	BedSpawnX, BedSpawnZ int32
	BedSpawnY            byte

	Transferring        bool
	AwaitingTeleportAck bool

	Skywalk               bool
	SkywalkFalling        bool
	SkywalkWaitForLanding bool
	SkywalkPrev           [3]float64
	SkywalkY              int32
	SkywalkDim            int32
	SkywalkCarpet         map[[4]int32]bool

	// IsBot marks a server-side helper bot (an addon's): it has no client behind its connection
	IsBot      bool
	CommandsAs string
	// LastAttacker: the entity that last hurt it (0: none yet), at world tick LastAttackedAt
	LastAttacker   int32
	LastAttackedAt int64
}

func (pl *Player) GoToBed(x int32, y byte, z int32) {
	pl.MovementState.WentToBed = true
	pl.BedX, pl.BedY, pl.BedZ = x, y, z
	if pl.Dimension == 0 {
		pl.HasBedSpawn = true
		pl.BedSpawnX, pl.BedSpawnY, pl.BedSpawnZ = x, y, z
	}
}

func (pl *Player) SneakingMetadata() []byte {
	var flags byte = 0x00
	if pl.IsSneaking {
		flags = 0x02
	}
	metadataType := byte(0)                       // 0 = byte type
	metadataIndex := byte(0)                      // 0 = entity flags field
	header := (metadataType << 5) | metadataIndex // encode type and index into single byte

	// S->C: Contains byte of id flag with value 0x02 if sneaking, 0x00 if not sneaking
	return []byte{
		header,
		flags, // 0x02 = sneaking, 0x00 = not sneaking
		0x7F,  // end of metadata
	}
}

func (pl *Player) SetHP(hp int16) {
	pl.HP = hp
}

func (pl *Player) GetHP() int16 {
	return pl.HP
}

const (
	SpawnX      = 0.0
	SpawnY      = 70.0
	SpawnZ      = 0.0
	SpawnStance = SpawnY + 2
)

func NewPlayer(conn net.Conn) *Player {
	return &Player{
		Connection: conn,
		Inventory:  inventory.NewInventory(PLAYER_INVENTORY_SIZE),
		SelectedItem: SelectedItem{
			Selected: false,
			Item: inventory.Item{
				TypeId: -1,
				Count:  0,
			},
			Slot:         -1,
			ActionNumber: -1,
		},
		X:                    SpawnX,
		Y:                    SpawnY,
		Z:                    SpawnZ,
		Vx:                   0,
		Vy:                   0,
		Vz:                   0,
		Stance:               SpawnStance,
		Workbench:            *inventory.NewWorkbench(),
		InventoryType:        PlayerInventory,
		Chest:                PlayerChest{X: 0, Y: 0, Z: 0},
		Dispenser:            PlayerDispenser{X: 0, Y: 0, Z: 0},
		Furnace:              PlayerFurnace{X: 0, Y: 0, Z: 0},
		HotbarSlot:           36,
		IsRiding:             -1,
		BelowZeroHeightCount: 0,
		LYaw:                 0,
		LPitch:               0,
		IsCreative:           false,
		SentChunks:           make(ChunkSet),
		DebugBlock:           false,
		HP:                   20,
		Dimension:            0,
		Immune:               200,
		DespawnIn:            -1,
		ChainMiningEnabled:   true,
	}
}

func (pl *Player) SetPosition(x, y, z float64) {
	pl.X, pl.Y, pl.Z = x, y, z
}

func (pl *Player) GetEntityId() int32 {
	return int32(pl.EntityId)
}

func (pl *Player) GetName() string {
	return pl.Username
}

func (pl *Player) GetPosition() (float64, float64, float64) {
	return pl.X, pl.Y, pl.Z
}

func (pl *Player) Despawn() bool {
	if pl.DespawnIn < 0 {
		return false
	}

	if pl.DespawnIn == 0 {
		pl.DespawnIn = -1
		return true
	}

	pl.DespawnIn -= 1
	return false
}

func (pl *Player) GivePlayer(input string) {
	args := strings.Split(input, " ")
	var amountInt int
	log.Printf("GIVE: %s /give %s", pl.Username, input)
	if len(args) < 1 {
		return
	}
	if len(args) >= 2 {
		_, err := fmt.Sscanf(args[1], "%d", &amountInt)
		if err != nil || amountInt <= 0 || amountInt > 64 {
			return
		}
	}
	name := args[0]
	give := func(typeId int16, meta uint16) {
		if amountInt == 0 {
			amountInt = inventory.MaxStack(typeId)
		}
		pl.Inventory.AddItem(typeId, meta, byte(amountInt))
	}
	block := constants.GetBlockByName(name)
	if block.Value != -1 {
		give(block.Value, block.Meta)
		return
	}
	item := constants.GetItemByName(name)
	if item.Value != -1 {
		if crafting.HasDurability(item.Value) {
			item.Meta = 0
		}
		give(item.Value, item.Meta)
		return
	}
}
