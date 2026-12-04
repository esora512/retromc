package level

import (
	"fmt"
	"log"
	"math"
	"math/rand"
	"net"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/leNicDev/retromc/constants"
	"github.com/leNicDev/retromc/entities"
	"github.com/leNicDev/retromc/inventory"
	"github.com/leNicDev/retromc/player"
)

// VIEW_DISTANCE is the chunk radius sent to and kept loaded around each player.
// 10 matches the vanilla Beta 1.7.3 server.properties default.
const VIEW_DISTANCE = 10

// ChunkCoord is the map key for a chunk's position in the world.
type ChunkCoord struct {
	X, Z int32
}

func (c *ChunkCoord) String() string {
	return fmt.Sprintf("%d-%d", c.X, c.Z)
}

// BlockKey is the map key for a single block's world position.
type BlockKey struct {
	X   int32
	Y   byte
	Z   int32
	Dim int32
}

func (w *World) GetPlayerByUsername(name string) (*player.Player, bool) {
	for _, pl := range w.Players {
		if pl.Username == name {
			return pl, true
		}
	}
	return nil, false
}

func (w *World) SavePlayer(pl *player.Player) {
	if pl.Username == "" || pl.IsBot {
		return
	}
	if cur, ok := w.GetPlayerByUsername(pl.Username); ok && cur != pl {
		return
	}
	pData := ToPlayerData(pl)
	username := pl.Username
	go func() {
		unlock := w.LockSession(username)
		defer unlock()
		if saveErr := SavePlayerData(w.WorldDir, username, pData); saveErr != nil {
			log.Println("Failed to save inventory:", saveErr)
		}
	}()
}

func (w *World) SaveAllPlayersSync() error {
	for _, pl := range w.Players {
		if pl.Username == "" || pl.IsBot {
			continue
		}
		if err := SavePlayerData(w.WorldDir, pl.Username, ToPlayerData(pl)); err != nil {
			return fmt.Errorf("saving player %s: %w", pl.Username, err)
		}
	}
	return nil
}

func (w *World) IsNight() bool {
	timeTicks := w.TimeTick % 24000
	return timeTicks >= 12541 && timeTicks < 23458
}

func (w *World) SnapshotEntities() []constants.Entity {
	snapshot := make([]constants.Entity, 0, len(w.Entities))
	for _, e := range w.Entities {
		snapshot = append(snapshot, e)
	}
	return snapshot
}

type World struct {
	// To avoid locking, all world state changing commands are handled by a single goroutine
	Commands chan func()

	regionFilesMu sync.Mutex
	regionFiles   map[string]*os.File

	Rand        *rand.Rand
	sessionMu   sync.Map
	blockQueue  map[[4]int32]QueueBlock
	oChunks     map[ChunkCoord]*Chunk
	nChunks     map[ChunkCoord]*Chunk
	sChunks     map[ChunkCoord]*Chunk
	Tick        int64
	TimeTick    int64
	Players     map[int32]*player.Player
	Entities    map[int32]constants.Entity
	EntityCount int32
	WorldType   WorldType
	Scheduler   BlockUpdateScheduler
	fluidFed    map[[4]int32]bool

	OnlineMode    bool
	accounts      map[string]*Account
	bannedPlayers map[string]bool
	bannedIPs     map[string]bool

	Speed      int64
	Frozen     bool
	Containers Containers
	WorldDir   string
	CommitHash string
	Seed       int64
	sleepers   map[int32]int

	chunkGenSem chan struct{}

	broadcastPositionAndRotation    func(w *World, c constants.Entity, prevX, prevY, prevZ, nextX, nextY, nextZ float64, yaw byte)
	newCollectItemPacket            func(itemId, collectorId int32) []byte
	sendSetSlot                     func(connection net.Conn, windowId byte, slot int16, item inventory.Item)
	sendContainerData               func(connection net.Conn, windowId byte, itemType, itemValue int16)
	broadcastEntityVelocity         func(w *World, entityId int32, vx, vy, vz float64)
	broadcastTeleport               func(w *World, c constants.Entity, cx, cy, cz float64, yaw byte)
	broadcastContainerData          func(w *World, windowId byte, itemType, itemValue int16)
	broadcastSetSlot                func(w *World, windowId byte, slot int16, item inventory.Item)
	broadcastMultiBlockChange       func(w *World, chunkX, chunkZ int32, numOfBlocks uint16, blockCoords []uint16, blockTypes, metadata []byte, dim int32)
	broadcastBlockChange            func(w *World, x, y, z int32, blockType, blockMeta byte, dim int32)
	broadcastTime                   func(w *World, tick int64)
	broadcastWorldMsg               func(w *World, msg string)
	broadcastMobPositionAndRotation func(w *World, m *entities.Mob, nX, nY, nZ, yaw, pitch float64)
	newEntityVelocityPacket         func(entityId int32, m constants.MovementState) []byte
	dropItemFromMinedBlock          func(world *World, x, y, z float64, blockItem int16, blockMeta byte, count byte, dim, delay int32)

	sendSetHealth func(conn net.Conn, hp uint16)
	hurtPlayer    func(w *World, pl *player.Player, attacker constants.Entity, dmg int16) int16
	attackEntity  func(w *World, victim, attacker constants.Entity, dmg int16) bool

	newPositionAndRotationOrTeleportPacket    func(e constants.Entity, m constants.MovementState) []byte
	newTeleportPacket                         func(e constants.Entity, m constants.MovementState) []byte
	newRotationPacket                         func(e constants.Entity, m constants.MovementState) []byte
	newPositionPacket                         func(e constants.Entity, m constants.MovementState) []byte
	newMobPositionAndRotationOrTeleportPacket func(e constants.Entity, m constants.MovementState) []byte

	newEntityEventPacket       func(eId int32, action byte) []byte
	newAnimationPacket         func(pId int32, anim byte) []byte
	newInteractWithBlockPacket func(eId int32, bedType byte, x int32, y byte, z int32) []byte

	spawnPlayer   func(pl *player.Player) []byte
	spawnObject   func(e constants.Entity) []byte
	spawnMob      func(m *entities.Mob) []byte
	spawnItem     func(d *entities.DroppedItem) []byte
	despawnEntity func(id int32) []byte
	setEquipment  func(pl *player.Player, v *player.Player)

	newEntityMetadataPacket func(e constants.Entity, m []byte) []byte

	triggerManualBackup func()

	chatRelay     func(name, msg string, event bool, online int)
	chatListeners []func(name, msg string, event bool)

	closeContainer func(w *World, pl *player.Player)

	lightSeeds      map[int32]*lightSeeds
	dirtyLight      []dirtyLight
	sendLightRegion func(w *World, c *Chunk, dim int32, x0, y0, z0, x1, y1, z1 int)
}

func (w *World) SetChatRelay(f func(name, msg string, event bool, online int)) {
	w.chatRelay = f
}

func (w *World) RelayChat(name, msg string) {
	w.HearChat(name, msg, false)
	if w.chatRelay != nil {
		w.chatRelay(name, msg, false, -1)
	}
}

func (w *World) RelayEvent(name, msg string) {
	w.HearChat(name, msg, true)
	if w.chatRelay != nil {
		w.chatRelay(name, msg, true, -1)
	}
}

func (w *World) RelayPresence(name, msg string, online int) {
	w.HearChat(name, msg, true)
	if w.chatRelay != nil {
		w.chatRelay(name, msg, true, online)
	}
}

// AddChatListener: f hears everything said in game (and joins, leaves, deaths), on the game loop
func (w *World) AddChatListener(f func(name, msg string, event bool)) {
	w.chatListeners = append(w.chatListeners, f)
}

// HearChat tells the chat listeners (only them: use it for chat that came from the relay itself, e.g. Discord)
func (w *World) HearChat(name, msg string, event bool) {
	for _, f := range w.chatListeners {
		f(name, msg, event)
	}
}

func (w *World) SetTriggerManualBackup(f func()) {
	w.triggerManualBackup = f
}

func (w *World) HasManualBackup() bool {
	return w.triggerManualBackup != nil
}

func (w *World) TriggerManualBackup() {
	if w.triggerManualBackup != nil {
		w.triggerManualBackup()
	}
}

func (w *World) SetNewInteractWithBlockPacket(f func(eId int32, bedType byte, x int32, y byte, z int32) []byte) {
	w.newInteractWithBlockPacket = f
}

func (w *World) NewInteractWithBlockPacket(pl *player.Player, bedType byte) []byte {
	return w.newInteractWithBlockPacket(pl.GetEntityId(), bedType, pl.BedX, pl.BedY, pl.BedZ)
}

func (w *World) SetNewEntityMetadataPacket(f func(e constants.Entity, m []byte) []byte) {
	w.newEntityMetadataPacket = f
}

func (w *World) NewEntityMetadataPacket(e constants.Entity, m []byte) []byte {
	return w.newEntityMetadataPacket(e, m)
}

func (w *World) NewAnimationPacket(pl *player.Player, anim byte) []byte {
	return w.newAnimationPacket(pl.GetEntityId(), anim)
}

func (w *World) SetNewAnimationPacket(f func(pId int32, anim byte) []byte) {
	w.newAnimationPacket = f
}

func (w *World) NewEntityEventPacket(e constants.Entity, action byte) []byte {
	return w.newEntityEventPacket(e.GetEntityId(), action)
}

func (w *World) SetNewEntityEventPacket(f func(eId int32, action byte) []byte) {
	w.newEntityEventPacket = f
}

func (w *World) SpawnPlayerPacket(t constants.Entity) []byte {
	pl, _ := t.(*player.Player)
	return w.spawnPlayer(pl)
}

func (w *World) SpawnObjectPacket(t constants.Entity) []byte {
	return w.spawnObject(t)
}

func (w *World) SpawnMobPacket(t constants.Entity) []byte {
	m, _ := t.(*entities.Mob)
	return w.spawnMob(m)
}

func (w *World) SpawnItemPacket(t constants.Entity) []byte {
	d, _ := t.(*entities.DroppedItem)
	return w.spawnItem(d)
}

func (w *World) NewPositionAndRotationOrTeleportPacket(t constants.Entity, m constants.MovementState) []byte {
	return w.newPositionAndRotationOrTeleportPacket(t, m)
}

func (w *World) NewPositionPacket(t constants.Entity, m constants.MovementState) []byte {
	return w.newPositionPacket(t, m)
}

func (w *World) NewMobPositionAndRotationOrTeleportPacket(t constants.Entity, m constants.MovementState) []byte {
	return w.newMobPositionAndRotationOrTeleportPacket(t, m)
}

func (w *World) NewEntityVelocityPacket(eId int32, m constants.MovementState) []byte {
	return w.newEntityVelocityPacket(eId, m)
}

func (w *World) NewRotationPacket(t constants.Entity, m constants.MovementState) []byte {
	return w.newRotationPacket(t, m)
}

func (w *World) NewTeleportPacket(t constants.Entity, m constants.MovementState) []byte {
	return w.newTeleportPacket(t, m)
}

func (w *World) SetEquipment(pl, v *player.Player) {
	w.setEquipment(pl, v)
}

func (w *World) DespawnEntity(id int32) []byte {
	return w.despawnEntity(id)
}

func (w *World) GetPlayers() map[int32]*player.Player {
	return w.Players
}

func (w *World) SetSpawnPlayer(f func(pl *player.Player) []byte) {
	w.spawnPlayer = f
}

func (w *World) SetSpawnObject(f func(e constants.Entity) []byte) {
	w.spawnObject = f
}

func (w *World) SetSpawnMob(f func(m *entities.Mob) []byte) {
	w.spawnMob = f
}

func (w *World) SetSpawnItem(f func(m *entities.DroppedItem) []byte) {
	w.spawnItem = f
}

func (w *World) SetDespawnEntity(f func(id int32) []byte) {
	w.despawnEntity = f
}

func (w *World) SetSendEquipment(f func(pl *player.Player, v *player.Player)) {
	w.setEquipment = f
}

func (w *World) SetNewMobPositionAndRotationOrTeleportPacket(f func(e constants.Entity, m constants.MovementState) []byte) {
	w.newMobPositionAndRotationOrTeleportPacket = f
}

func (w *World) SetNewRotationPacket(f func(e constants.Entity, m constants.MovementState) []byte) {
	w.newRotationPacket = f
}

func (w *World) SetNewPositionPacket(f func(e constants.Entity, m constants.MovementState) []byte) {
	w.newPositionPacket = f
}

func (w *World) SetNewTeleportPacket(f func(e constants.Entity, m constants.MovementState) []byte) {
	w.newTeleportPacket = f
}

func (w *World) SetNewPositionAndRotationOrTeleportPacket(f func(e constants.Entity, m constants.MovementState) []byte) {
	w.newPositionAndRotationOrTeleportPacket = f
}

func (w *World) SetDropItemFromMinedBlock(f func(world *World, x, y, z float64, blockItem int16, blockMeta byte, count byte, dim, delay int32)) {
	w.dropItemFromMinedBlock = f
}

func (w *World) DropItemFromMinedBlock(x, y, z float64, blockItem int16, blockMeta byte, count byte, dim, delay int32) {
	w.dropItemFromMinedBlock(w, x, y, z, blockItem, blockMeta, count, dim, delay)
}

func (w *World) SetNewEntityVelocityPacket(f func(entityId int32, m constants.MovementState) []byte) {
	w.newEntityVelocityPacket = f
}

func (w *World) SendSetHealth(conn net.Conn, health uint16) {
	w.sendSetHealth(conn, health)
}

func (w *World) GetEntity(id int32) (constants.Entity, bool) {
	if e, ok := w.Entities[id]; ok {
		return e, ok
	}
	return nil, false
}

func (w *World) BroadcastWorldMsg(msg string) {
	w.broadcastWorldMsg(w, msg)
}

func (w *World) BroadcastTime(tick int64) {
	w.broadcastTime(w, tick)
}

func (w *World) BroadcastBlockChange(x, y, z int32, blockType, blockMeta byte, dim int32) {
	w.broadcastBlockChange(w, x, y, z, blockType, blockMeta, dim)
}

func (w *World) BroadcastMultiBlockChange(chunkX, chunkZ int32, numOfBlocks uint16, blockCoords []uint16, blockTypes, metadata []byte, dim int32) {
	w.broadcastMultiBlockChange(w, chunkX, chunkZ, numOfBlocks, blockCoords, blockTypes, metadata, dim)
}

func (w *World) BroadcastContainerData(windowId byte, itemType, itemValue int16) {
	w.broadcastContainerData(w, windowId, itemType, itemValue)
}

func (w *World) BroadcastSetSlot(windowId byte, slot int16, item inventory.Item) {
	w.broadcastSetSlot(w, windowId, slot, item)
}

func (w *World) NewCollectItemPacket(itemId, collectorId int32) []byte {
	return w.newCollectItemPacket(itemId, collectorId)
}

func (w *World) SendSetSlot(connection net.Conn, windowId byte, slot int16, item inventory.Item) {
	w.sendSetSlot(connection, windowId, slot, item)
}

func (w *World) SetCollectItem(f func(itemId, collectorId int32) []byte) {
	w.newCollectItemPacket = f
}

func (w *World) SetSendSetSlot(f func(connection net.Conn, windowId byte, slot int16, item inventory.Item)) {
	w.sendSetSlot = f
}

func (w *World) SendContainerData(connection net.Conn, windowId byte, itemType, itemValue int16) {
	w.sendContainerData(connection, windowId, itemType, itemValue)
}

func (w *World) SetSendContainerData(f func(connection net.Conn, windowId byte, itemType, itemValue int16)) {
	w.sendContainerData = f
}

func (w *World) SetBroadcastContainerData(f func(w *World, windowId byte, itemType, itemValue int16)) {
	w.broadcastContainerData = f
}

func (w *World) SetBroadcastSetSlot(f func(w *World, windowId byte, slot int16, item inventory.Item)) {
	w.broadcastSetSlot = f
}

func (w *World) SetBroadcastBlockChange(f func(w *World, x, y, z int32, blockType, blockMeta byte, dim int32)) {
	w.broadcastBlockChange = f
}

func (w *World) SetBroadcastMultiBlockChange(f func(world *World, chunkX, chunkZ int32, numOfBlocks uint16, blockCoords []uint16, blockTypes, metadata []byte, dim int32)) {
	w.broadcastMultiBlockChange = f
}

func (w *World) SetBroadcastTime(f func(w *World, tick int64)) {
	w.broadcastTime = f
}

func (w *World) SetBroadcastWorldMsg(f func(w *World, msg string)) {
	w.broadcastWorldMsg = f
}

func (w *World) SetSendSetHealth(f func(connection net.Conn, health uint16)) {
	w.sendSetHealth = f
}

func (w *World) SetHurtPlayer(f func(w *World, pl *player.Player, attacker constants.Entity, dmg int16) int16) {
	w.hurtPlayer = f
}

func (w *World) HurtPlayer(pl *player.Player, attacker constants.Entity, dmg int16) int16 {
	return w.hurtPlayer(w, pl, attacker, dmg)
}

func (w *World) SetAttackEntity(f func(w *World, victim, attacker constants.Entity, dmg int16) bool) {
	w.attackEntity = f
}

func (w *World) AttackEntity(victim, attacker constants.Entity, dmg int16) bool {
	return w.attackEntity(w, victim, attacker, dmg)
}

// Schedule world state changes
func (w *World) Enqueue(fn func()) {
	w.Commands <- fn
}

// Runs world state changing commands
func (w *World) RunCommands() {
	for fn := range w.Commands {
		runCommand(fn)
	}
}

func runCommand(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("recovered from panic in game loop command: %v\n%s", r, debug.Stack())
		}
	}()
	fn()
}

func (w *World) LockSession(username string) func() {
	muIface, _ := w.sessionMu.LoadOrStore(username, &sync.Mutex{})
	mu := muIface.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func NewWorld(commitHash string, seed int64, worldType WorldType) *World {
	return &World{
		Commands:    make(chan func(), 1024),
		Seed:        seed,
		CommitHash:  commitHash,
		WorldDir:    "saves",
		WorldType:   worldType,
		oChunks:     make(map[ChunkCoord]*Chunk),
		nChunks:     make(map[ChunkCoord]*Chunk),
		sChunks:     make(map[ChunkCoord]*Chunk),
		EntityCount: 0,
		Players:     make(map[int32]*player.Player),
		Entities:    make(map[int32]constants.Entity),
		Speed:       1,
		Containers: Containers{
			Chests:     make(map[BlockKey]*inventory.Chest),
			Dispensers: make(map[BlockKey]*inventory.Dispenser),
			Furnaces:   make(map[BlockKey]*inventory.Furnace),
			Signs:      make(map[BlockKey][4]string),
		},
		Scheduler:   NewBlockUpdateScheduler(),
		blockQueue:  make(map[[4]int32]QueueBlock),
		sleepers:    make(map[int32]int),
		Rand:        rand.New(rand.NewSource(time.Now().UnixNano())),
		chunkGenSem: make(chan struct{}, maxConcurrentChunkGen),
		lightSeeds:  make(map[int32]*lightSeeds),
	}
}

func (w *World) AddSleeper(pl *player.Player) {
	w.sleepers[pl.GetEntityId()] = 0
}

func (w *World) RemoveSleeper(pl *player.Player) {
	delete(w.sleepers, pl.GetEntityId())
}

func (w *World) Sleep() {
	for k := range w.sleepers {
		w.sleepers[k] += 1
	}
}

func (w *World) SleepThroughNight() {
	var wokeUp bool
	for k, s := range w.sleepers {
		if s > 30 {
			toNextDay := 24000 - (w.TimeTick % 24000)
			w.TimeTick += toNextDay
			w.FastForwardFurnaces(int(toNextDay))
			pl, ok := w.GetPlayer(k)
			if !ok {
				continue
			}
			pl.MovementState.GotUp = true
			pl.Connection.Write(w.NewAnimationPacket(pl, 3))
			wokeUp = true
			w.BroadcastWorldMsg("Sleeping through the night...")
			break
		}
	}
	if wokeUp {
		clear(w.sleepers)
	}
}

func (w *World) DebugEntities() {
	for i, e := range w.Entities {
		x, y, z := e.GetPosition()
		log.Printf("%d : x=%f, y=%f, z=%f", i, math.Round(x), math.Round(y), math.Round(z))
	}
}

func (w *World) GetFirstPlayerByName(name string) *player.Player {
	for _, p := range w.Players {
		if p.Username == name {
			return p
		}
	}
	return nil
}

func (w *World) AddDroppedItem(x, y, z float64, itemId int32, amount byte, meta uint16, pickupDelay, dim int32, velX, velY, velZ float64) int32 {
	entityId := w.NextEntityId()
	d := &entities.DroppedItem{EntityId: entityId,
		ItemId:   itemId,
		Amount:   amount,
		Metadata: meta,
		X:        x, Y: y, Z: z,
		PickupDelay: pickupDelay,
		VelX:        velX, VelY: velY, VelZ: velZ,
		DespawnIn:   -1,
		CollectorId: -1,
		Dim:         dim,
	}
	d.InitSyncState()
	w.Entities[entityId] = d
	return entityId
}

func printCallStack() {
	const depth = 32

	pcs := make([]uintptr, depth)
	n := runtime.Callers(2, pcs)

	frames := runtime.CallersFrames(pcs[:n])

	var callers []string

	for {
		frame, more := frames.Next()

		name := frame.Function

		if idx := strings.LastIndex(name, "."); idx != -1 {
			name = name[idx+1:]
		}

		callers = append(callers, name)

		if !more {
			break
		}
	}

	// log.Printf("%s", strings.Join(callers, " <-- "))
}

// SetBlock updates a single block in the world using world-space coordinates.
func (w *World) SetBlock(worldX int32, worldY byte, worldZ int32, block constants.WBlock, dim int32) {
	if int(worldY) >= CHUNK_SIZE_Y || w.IsClaimed(worldX, int32(worldY), worldZ, dim) {
		return
	}
	cx := WorldToChunkCoord(worldX)
	cz := WorldToChunkCoord(worldZ)
	chunk := w.GetOrCreateChunk(cx, cz, dim)
	chunk.HasChanged = true
	lx := WorldToLocalCoord(worldX)
	lz := WorldToLocalCoord(worldZ)
	old := chunk.GetBlock(lx, int(worldY), lz)
	chunk.SetBlock(lx, int(worldY), lz, block)
	w.queueLight(chunk, worldX, int(worldY), worldZ, dim, old.TypeId, block.TypeId)
}

func (w *World) GetBlock(worldX int32, worldY byte, worldZ int32, dim int32) constants.WBlock {
	if int(worldY) >= CHUNK_SIZE_Y {
		return constants.NewAirBlock()
	}
	cx := WorldToChunkCoord(worldX)
	cz := WorldToChunkCoord(worldZ)
	chunk := w.GetOrCreateChunk(cx, cz, dim)

	lx := WorldToLocalCoord(worldX)
	lz := WorldToLocalCoord(worldZ)
	return chunk.GetBlock(lx, int(worldY), lz)
}

func (w *World) NextEntityId() int32 {
	w.EntityCount++
	return w.EntityCount
}

func (w *World) AddPlayer(p *player.Player) {
	p.EntityId = int(w.NextEntityId())
	w.Players[int32(p.EntityId)] = p
	w.Entities[int32(p.EntityId)] = p
}

func (w *World) AddRidable(entityId, ownerEntityId int32, x, y, z, vx, vy, vz float64, objectType byte, dim int32) {
	r := entities.RideableEntity{
		EntityId:      entityId,
		OwnerEntityId: ownerEntityId,
		X:             x,
		Y:             y,
		Z:             z,
		VelocityX:     vx,
		VelocityY:     vy,
		VelocityZ:     vz,
		ObjectType:    objectType,
		HP:            4,
		Dimension:     dim,
		ShouldDespawn: false,
	}
	w.Entities[int32(entityId)] = &r
}

func (w *World) AddEntity(e constants.Entity) {
	w.Entities[e.GetEntityId()] = e
}

func (w *World) RemovePlayer(p *player.Player) {
	delete(w.Players, int32(p.EntityId))
	delete(w.Entities, int32(p.EntityId))
}

func (w *World) HasPlayer(p *player.Player) bool {
	cur, ok := w.Players[int32(p.EntityId)]
	return ok && cur == p
}

func (w *World) RemoveEntity(entityId int32) {
	delete(w.Entities, entityId)
}

func (w *World) AdvanceTime() {
	w.TimeTick += 1
	w.BroadcastTime(w.TimeTick)
}

func (w *World) GetPlayer(pId int32) (*player.Player, bool) {
	pl, ok := w.Players[pId]
	return pl, ok
}

// BroadcastPacket sends raw pre-serialized packet data to all logged-in players.
func (w *World) BroadcastPacket(data []byte) {
	for _, pl := range w.Players {
		if pl.LoggedIn {
			pl.Connection.Write(data)
		}
	}
}

func (w *World) BroadcastPacketInDim(dim int32, data []byte) {
	for _, pl := range w.Players {
		if pl.LoggedIn && pl.Dimension == dim {
			pl.Connection.Write(data)
		}
	}
}

func (w *World) ForEachPlayer(fn func(*player.Player)) {
	for _, pl := range w.Players {
		if pl.LoggedIn {
			fn(pl)
		}
	}
}

// OnlineCount counts the people online; bots don't count
func (w *World) OnlineCount() int {
	n := 0
	w.ForEachPlayer(func(pl *player.Player) {
		if !pl.IsBot {
			n++
		}
	})
	return n
}

type QueueBlock struct {
	X        int32
	Y        byte
	Z        int32
	TypeID   byte
	Metadata byte
	Dim      int32
}

func (w *World) SetBlockInQueue(x, y, z int32, block constants.WBlock, dim int32) {
	if y < 0 || y >= CHUNK_SIZE_Y {
		return
	}
	w.SetBlock(x, byte(y), z, block, dim)

	if w.blockQueue == nil {
		w.blockQueue = make(map[[4]int32]QueueBlock)
	}

	w.blockQueue[[4]int32{x, y, z, dim}] = QueueBlock{
		X:        x,
		Y:        byte(y),
		Z:        z,
		TypeID:   block.TypeId,
		Metadata: block.Metadata,
		Dim:      dim,
	}
}

func (w *World) FlushBlockQueue() {
	blocks := w.blockQueue
	w.blockQueue = nil
	for k, b := range blocks {
		cur := w.GetBlock(b.X, b.Y, b.Z, b.Dim)
		b.TypeID, b.Metadata = cur.TypeId, cur.Metadata
		blocks[k] = b
	}
	if len(blocks) <= 10 {
		for _, b := range blocks {
			w.BroadcastBlockChange(b.X, int32(b.Y), b.Z, b.TypeID, b.Metadata, b.Dim)
		}
		return
	}

	type chunkChange struct {
		coords []uint16
		types  []byte
		meta   []byte
	}

	changes := make(map[[3]int32]*chunkChange)

	for _, b := range blocks {
		chunkX := WorldToChunkCoord(b.X)
		chunkZ := WorldToChunkCoord(b.Z)

		key := [3]int32{chunkX, chunkZ, b.Dim}

		change, ok := changes[key]
		if !ok {
			change = &chunkChange{}
			changes[key] = change
		}

		coord := uint16((b.X&15)<<12 |
			(b.Z&15)<<8 |
			int32(b.Y))

		change.coords = append(change.coords, coord)
		change.types = append(change.types, b.TypeID)
		change.meta = append(change.meta, b.Metadata)
	}

	for chunk, change := range changes {
		w.BroadcastMultiBlockChange(chunk[0], chunk[1], uint16(len(change.coords)), change.coords, change.types, change.meta, chunk[2])
	}
}

func (w *World) SendNearby(source *player.Player, data []byte) {
	const distance = VIEW_DISTANCE * 4
	x1, _, z1 := source.GetPosition()
	dim1 := source.GetDim()

	for _, target := range w.Players {
		if source.GetEntityId() == target.GetEntityId() {
			continue
		}

		x2, _, z2 := target.GetPosition()
		dim2 := target.GetDim()
		sameDim := dim1 == dim2

		dx := math.Abs(x1 - x2)
		dz := math.Abs(z1 - z2)

		inRange := sameDim && dx <= distance && dz <= distance

		if inRange {
			target.Connection.Write(data)
		}
	}
}
