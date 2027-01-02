package s2replay

import (
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/paralin/s2replay/protocol"
)

const (
	entityHandleMask    uint64 = (1 << 14) - 1
	invalidEntityHandle uint32 = 16777215
)

// Entity is the parser-owned current state for one networked entity.
type Entity struct {
	// index is the networked entity index.
	index int32
	// serial is the entity generation counter used in handles.
	serial int32
	// class is the entity's class; nil before class info arrives.
	class *entityClass
	// active indicates whether the entity exists in the current snapshot.
	active bool
	// state holds the decoded field values with the tick each was last written.
	state *fieldState
}

// EntitySample is a typed snapshot of one entity's state at a tick, consumed
// by downstream event code.
type EntitySample struct {
	// CameraAngles is the client camera orientation, distinct from aim-facing angles.
	CameraAngles [3]float32 `json:"camera_angles"`
	// CameraAnglesTicks identifies the last update of each camera component.
	CameraAnglesTicks [3]uint32 `json:"camera_angles_ticks"`
	// CameraAnglesSourceFields names the recorded fields for each component.
	CameraAnglesSourceFields [3]string `json:"camera_angles_source_fields"`
	// HasCameraAngles distinguishes observed zero components from missing evidence.
	HasCameraAngles [3]bool `json:"has_camera_angles"`

	// LifeState is the native lifecycle state; zero means alive, independently of health.
	LifeState uint32 `json:"life_state,omitempty"`
	// LifeStateTick identifies the last recorded lifecycle update.
	LifeStateTick uint32 `json:"life_state_tick,omitempty"`
	// HasLifeState distinguishes a recorded alive state from absent evidence.
	HasLifeState bool `json:"has_life_state,omitempty"`

	Tick                 uint32   `json:"tick"`
	GameTime             float64  `json:"game_time"`
	Entity               int32    `json:"entity"`
	EntitySerial         int32    `json:"entity_serial,omitempty"`
	ClassID              int32    `json:"class_id"`
	ClassName            string   `json:"class_name"`
	Health               float32  `json:"health"`
	MaxHealth            float32  `json:"max_health"`
	Shield               float32  `json:"shield"`
	MaxShield            float32  `json:"max_shield"`
	HealthTick           uint32   `json:"health_tick,omitempty"`
	MaxHealthTick        uint32   `json:"max_health_tick,omitempty"`
	ShieldTick           uint32   `json:"shield_tick,omitempty"`
	MaxShieldTick        uint32   `json:"max_shield_tick,omitempty"`
	PositionX            float32  `json:"position_x"`
	PositionY            float32  `json:"position_y"`
	PositionZ            float32  `json:"position_z"`
	PositionXTick        uint32   `json:"position_x_tick,omitempty"`
	PositionYTick        uint32   `json:"position_y_tick,omitempty"`
	PositionZTick        uint32   `json:"position_z_tick,omitempty"`
	PositionXSourceField string   `json:"position_x_source_field,omitempty"`
	PositionYSourceField string   `json:"position_y_source_field,omitempty"`
	PositionZSourceField string   `json:"position_z_source_field,omitempty"`
	FacingXSourceField   string   `json:"facing_x_source_field,omitempty"`
	FacingYSourceField   string   `json:"facing_y_source_field,omitempty"`
	FacingZSourceField   string   `json:"facing_z_source_field,omitempty"`
	VelocityXSourceField string   `json:"velocity_x_source_field,omitempty"`
	VelocityYSourceField string   `json:"velocity_y_source_field,omitempty"`
	VelocityZSourceField string   `json:"velocity_z_source_field,omitempty"`
	FacingX              float32  `json:"facing_x,omitempty"`
	FacingY              float32  `json:"facing_y,omitempty"`
	FacingZ              float32  `json:"facing_z,omitempty"`
	VelocityX            float32  `json:"velocity_x,omitempty"`
	VelocityY            float32  `json:"velocity_y,omitempty"`
	VelocityZ            float32  `json:"velocity_z,omitempty"`
	FacingXTick          uint32   `json:"facing_x_tick,omitempty"`
	FacingYTick          uint32   `json:"facing_y_tick,omitempty"`
	FacingZTick          uint32   `json:"facing_z_tick,omitempty"`
	VelocityXTick        uint32   `json:"velocity_x_tick,omitempty"`
	VelocityYTick        uint32   `json:"velocity_y_tick,omitempty"`
	VelocityZTick        uint32   `json:"velocity_z_tick,omitempty"`
	HasFacing            bool     `json:"has_facing,omitempty"`
	HasFacingX           bool     `json:"has_facing_x,omitempty"`
	HasFacingY           bool     `json:"has_facing_y,omitempty"`
	HasFacingZ           bool     `json:"has_facing_z,omitempty"`
	HasVelocity          bool     `json:"has_velocity,omitempty"`
	HasVelocityX         bool     `json:"has_velocity_x,omitempty"`
	HasVelocityY         bool     `json:"has_velocity_y,omitempty"`
	HasVelocityZ         bool     `json:"has_velocity_z,omitempty"`
	HeroID               uint32   `json:"hero_id,omitempty"`
	HeroIDTick           uint32   `json:"hero_id_tick,omitempty"`
	Team                 int32    `json:"team,omitempty"`
	TeamTick             uint32   `json:"team_tick,omitempty"`
	HasHealth            bool     `json:"has_health"`
	HasShield            bool     `json:"has_shield"`
	HasPosition          bool     `json:"has_position"`
	HasHeroID            bool     `json:"has_hero_id"`
	HasTeam              bool     `json:"has_team"`
	InvalidFields        []string `json:"invalid_fields,omitempty"`

	// PlayerSlot is the replay-local lobby slot attributed by the parser when
	// known; negative means unattributed.
	PlayerSlot int32 `json:"player_slot,omitempty"`

	// Level is the observed hero level with its source tick.
	Level     uint32 `json:"level,omitempty"`
	LevelTick uint32 `json:"level_tick,omitempty"`
	HasLevel  bool   `json:"has_level,omitempty"`

	// SubclassID identifies the concrete VData definition behind generic classes.
	SubclassID     uint32 `json:"subclass_id,omitempty"`
	SubclassIDTick uint32 `json:"subclass_id_tick,omitempty"`
	HasSubclassID  bool   `json:"has_subclass_id,omitempty"`

	// AbilitySlot and UpgradeInfo retain equipment placement and the packed engine upgrade state.
	AbilitySlot     uint32 `json:"ability_slot,omitempty"`
	AbilitySlotTick uint32 `json:"ability_slot_tick,omitempty"`
	HasAbilitySlot  bool   `json:"has_ability_slot,omitempty"`
	UpgradeInfo     uint32 `json:"upgrade_info,omitempty"`
	UpgradeInfoTick uint32 `json:"upgrade_info_tick,omitempty"`
	HasUpgradeInfo  bool   `json:"has_upgrade_info,omitempty"`

	// OwnerEntity and OwnerEntitySerial identify the generation in m_hOwnerEntity.
	OwnerEntitySerial int32  `json:"owner_entity_serial,omitempty"`
	OwnerEntity       int32  `json:"owner_entity,omitempty"`
	OwnerEntityTick   uint32 `json:"owner_entity_tick,omitempty"`
	HasOwnerEntity    bool   `json:"has_owner_entity,omitempty"`

	// PawnEntity and PawnEntitySerial identify the controller hero pawn generation.
	PawnEntitySerial int32  `json:"pawn_entity_serial,omitempty"`
	PawnEntity       int32  `json:"pawn_entity,omitempty"`
	PawnEntityTick   uint32 `json:"pawn_entity_tick,omitempty"`
	HasPawnEntity    bool   `json:"has_pawn_entity,omitempty"`

	// NetWorth is the controller scoreboard net worth.
	NetWorth     int32  `json:"net_worth,omitempty"`
	NetWorthTick uint32 `json:"net_worth_tick,omitempty"`
	HasNetWorth  bool   `json:"has_net_worth,omitempty"`

	// Souls is the controller's unspent souls.
	Souls     int32  `json:"souls,omitempty"`
	SoulsTick uint32 `json:"souls_tick,omitempty"`
	HasSouls  bool   `json:"has_souls,omitempty"`

	// Lane is the controller's original lane assignment, numbered as
	// troopers' m_iLane.
	Lane     int32  `json:"lane,omitempty"`
	LaneTick uint32 `json:"lane_tick,omitempty"`
	HasLane  bool   `json:"has_lane,omitempty"`

	// RemainingCharges is the ability charge count.
	RemainingCharges     int32  `json:"remaining_charges,omitempty"`
	RemainingChargesTick uint32 `json:"remaining_charges_tick,omitempty"`
	HasRemainingCharges  bool   `json:"has_remaining_charges,omitempty"`

	// StaminaLatchTime is the observed stamina interpolation anchor in server seconds.
	StaminaLatchTime float32 `json:"stamina_latch_time,omitempty"`
	// StaminaLatchTimeTick identifies the source update for StaminaLatchTime.
	StaminaLatchTimeTick uint32 `json:"stamina_latch_time_tick,omitempty"`
	// HasStaminaLatchTime distinguishes observed zero from unavailable evidence.
	HasStaminaLatchTime bool `json:"has_stamina_latch_time,omitempty"`
	// StaminaLatchValue is the stamina value at StaminaLatchTime, not current stamina.
	StaminaLatchValue float32 `json:"stamina_latch_value,omitempty"`
	// StaminaLatchValueTick identifies the source update for StaminaLatchValue.
	StaminaLatchValueTick uint32 `json:"stamina_latch_value_tick,omitempty"`
	// HasStaminaLatchValue distinguishes observed zero from unavailable evidence.
	HasStaminaLatchValue bool `json:"has_stamina_latch_value,omitempty"`

	// CooldownStart records the start of the active cooldown interval in server seconds.
	CooldownStart float32 `json:"cooldown_start,omitempty"`
	// CooldownStartTick identifies the last replay update for CooldownStart.
	CooldownStartTick uint32 `json:"cooldown_start_tick,omitempty"`
	// HasCooldownStart distinguishes an observed zero from an absent timer.
	HasCooldownStart bool `json:"has_cooldown_start,omitempty"`

	// ChargeRechargeStart records the start of the charge recovery interval in server seconds.
	ChargeRechargeStart float32 `json:"charge_recharge_start,omitempty"`
	// ChargeRechargeStartTick identifies the last replay update for ChargeRechargeStart.
	ChargeRechargeStartTick uint32 `json:"charge_recharge_start_tick,omitempty"`
	// HasChargeRechargeStart distinguishes an observed zero from an absent timer.
	HasChargeRechargeStart bool `json:"has_charge_recharge_start,omitempty"`

	// ChargeRechargeEnd records the end of the charge recovery interval in server seconds.
	ChargeRechargeEnd float32 `json:"charge_recharge_end,omitempty"`
	// ChargeRechargeEndTick identifies the last replay update for ChargeRechargeEnd.
	ChargeRechargeEndTick uint32 `json:"charge_recharge_end_tick,omitempty"`
	// HasChargeRechargeEnd distinguishes an observed zero from an absent timer.
	HasChargeRechargeEnd bool `json:"has_charge_recharge_end,omitempty"`

	// CooldownEnd is the ability cooldown end time in game seconds.
	CooldownEnd     float32 `json:"cooldown_end,omitempty"`
	CooldownEndTick uint32  `json:"cooldown_end_tick,omitempty"`
	HasCooldownEnd  bool    `json:"has_cooldown_end,omitempty"`

	// Scoreboard components observed on the controller at sample time.
	Deaths         int32  `json:"deaths,omitempty"`
	DeathsTick     uint32 `json:"deaths_tick,omitempty"`
	HasDeaths      bool   `json:"has_deaths,omitempty"`
	LastHits       int32  `json:"last_hits,omitempty"`
	LastHitsTick   uint32 `json:"last_hits_tick,omitempty"`
	HasLastHits    bool   `json:"has_last_hits,omitempty"`
	Denies         int32  `json:"denies,omitempty"`
	DeniesTick     uint32 `json:"denies_tick,omitempty"`
	HasDenies      bool   `json:"has_denies,omitempty"`
	KillStreak     int32  `json:"kill_streak,omitempty"`
	KillStreakTick uint32 `json:"kill_streak_tick,omitempty"`
	HasKillStreak  bool   `json:"has_kill_streak,omitempty"`
	HeroDamage     int32  `json:"hero_damage,omitempty"`
	HeroDamageTick uint32 `json:"hero_damage_tick,omitempty"`
	HasHeroDamage  bool   `json:"has_hero_damage,omitempty"`
	// Grounded and Crouching retain observed movement state, including false.
	Grounded  bool `json:"grounded"`
	Crouching bool `json:"crouching"`
	// HasGrounded and HasCrouching distinguish observations from absent fields.
	HasGrounded  bool `json:"has_grounded,omitempty"`
	HasCrouching bool `json:"has_crouching,omitempty"`
}

// ControllerSample is one periodic snapshot of a player controller entity:
// the live scoreboard the game itself maintains.
type ControllerSample struct {
	Tick               uint32  `json:"tick"`
	GameTime           float64 `json:"game_time"`
	Entity             int32   `json:"entity"`
	ClassID            int32   `json:"class_id"`
	ClassName          string  `json:"class_name"`
	SteamID            uint64  `json:"steam_id"`
	PlayerName         string  `json:"player_name"`
	NetWorth           int32   `json:"net_worth"`
	HeroDamage         int32   `json:"hero_damage"`
	HeroHealing        int32   `json:"hero_healing"`
	CreepGold          int32   `json:"creep_gold"`
	CreepGoldKill      int32   `json:"creep_gold_kill"`
	CreepGoldNeutral   int32   `json:"creep_gold_neutral"`
	CreepGoldAirOrb    int32   `json:"creep_gold_air_orb"`
	CreepGoldGroundOrb int32   `json:"creep_gold_ground_orb"`
	CreepGoldDeny      int32   `json:"creep_gold_deny"`
	CreepGoldSoloBonus int32   `json:"creep_gold_solo_bonus"`
	// Souls is the unspent souls the player holds.
	Souls int32 `json:"souls"`
	// Level is the hero level, which the souls earned set.
	Level int32 `json:"level"`
	// LastHits and Denies count troopers the player killed and denied.
	LastHits int32 `json:"last_hits"`
	Denies   int32 `json:"denies"`
	// Kills, Assists and Deaths are the scoreboard counts against heroes.
	Kills   int32 `json:"kills"`
	Assists int32 `json:"assists"`
	Deaths  int32 `json:"deaths"`
}

// ObjectiveEvent is one map-objective lifecycle observation: mid boss spawn,
// boss damage, boss kill, or rejuvenator pickup.
type ObjectiveEvent struct {
	Kind            string  `json:"kind"`
	ObjectiveTeam   int32   `json:"objective_team"`
	ObjectiveID     int32   `json:"objective_id"`
	KillingTeam     int32   `json:"killing_team"`
	EntityType      int32   `json:"entity_type"`
	BossesRemaining int32   `json:"bosses_remaining"`
	GameTimeF       float32 `json:"game_time_f"`
}

// newEntity constructs an active entity with empty field state.
func newEntity(index, serial int32, class *entityClass) *Entity {
	return &Entity{
		index:  index,
		serial: serial,
		class:  class,
		active: true,
		state:  newFieldState(),
	}
}

// Index returns the networked entity index.
func (e *Entity) Index() int32 { return e.index }

// Active reports whether the entity belongs to the parser's current frame. It
// turns false when the entity is deleted, leaves the frame, or is replaced by
// another at its index. A caller that keeps an entity checks it before each read.
func (e *Entity) Active() bool { return e.active }

// ClassID returns the entity class id.
func (e *Entity) ClassID() int32 { return e.class.id }

// ClassName returns the entity class name.
func (e *Entity) ClassName() string { return e.class.name }

// Get returns the current decoded field value for name.
func (e *Entity) Get(name string) any {
	v, _, _ := e.fieldValue(name)
	return v
}

// Float32 returns the current field value as a float32 when possible.
func (e *Entity) Float32(name string) (float32, bool) {
	return asFloat32(e.Get(name))
}

// asFloat32 converts a decoded numeric field value to float32.
func asFloat32(v any) (float32, bool) {
	switch v := v.(type) {
	case float32:
		return v, true
	case float64:
		return float32(v), true
	case int8:
		return float32(v), true
	case int64:
		return float32(v), true
	case uint32:
		return float32(v), true
	case uint64:
		return float32(v), true
	case int32:
		return float32(v), true
	case uint16:
		return float32(v), true
	case int16:
		return float32(v), true
	case uint8:
		return float32(v), true
	}
	return 0, false
}

// String returns the current field value as a string when present.
func (e *Entity) String(name string) (string, bool) {
	v, ok := e.Get(name).(string)
	return v, ok
}

// Bool returns the current field value as a bool when present.
func (e *Entity) Bool(name string) (bool, bool) {
	v, ok := e.Get(name).(bool)
	return v, ok
}

// UInt32 returns the current field value as a uint32 when it fits.
func (e *Entity) UInt32(name string) (uint32, bool) {
	return asUint32(e.Get(name))
}

// asUint32 converts a decoded field value to uint32 when it fits.
func asUint32(v any) (uint32, bool) {
	switch v := v.(type) {
	case uint32:
		return v, true
	case int32:
		if v >= 0 {
			return uint32(v), true
		}
	case uint64:
		if v <= uint64(^uint32(0)) {
			return uint32(v), true
		}
	case int64:
		if v >= 0 && v <= int64(^uint32(0)) {
			return uint32(v), true
		}
	case float32:
		if v >= 0 && v <= float32(^uint32(0)) {
			return uint32(v), true
		}
	}
	return 0, false
}

// Int32 returns the current field value as an int32 when it can be represented
// without changing sign.
func (e *Entity) Int32(name string) (int32, bool) {
	return asInt32(e.Get(name))
}

// asInt32 converts a decoded field value to int32 when it keeps its sign.
func asInt32(v any) (int32, bool) {
	switch v := v.(type) {
	case int32:
		return v, true
	case uint32:
		if v <= uint32(^uint32(0)>>1) {
			return int32(v), true
		}
	case uint64:
		if v <= uint64(^uint32(0)>>1) {
			return int32(v), true
		}
	}
	return 0, false
}

// Field keys sample and the event detectors read, in the order each read
// tries them.
var (
	lifeStateField               = newFieldKey("m_lifeState")
	healthFields                 = fieldKeys("m_iHealth", "m_iCurrentHealth", "m_flHealth", "m_CCitadelHealthComponent.m_iHealth")
	maxHealthFields              = fieldKeys("m_iMaxHealth", "m_flMaxHealth", "m_CCitadelHealthComponent.m_iMaxHealth")
	controllerHealthField        = newFieldKey("m_PlayerDataGlobal.m_iHealth")
	controllerMaxHealthField     = newFieldKey("m_PlayerDataGlobal.m_iHealthMax")
	controllerAliveField         = newFieldKey("m_PlayerDataGlobal.m_bAlive")
	shieldFields                 = fieldKeys("m_iShield", "m_flShield", "m_CCitadelHealthComponent.m_iShield")
	maxShieldFields              = fieldKeys("m_iMaxShield", "m_flMaxShield", "m_CCitadelHealthComponent.m_iMaxShield")
	heroIDFields                 = fieldKeys("m_CCitadelHeroComponent.m_spawnedHero.m_nHeroID", "m_CCitadelHeroComponent.m_loadingHero.m_nHeroID")
	teamNumField                 = newFieldKey("m_iTeamNum")
	subclassIDField              = newFieldKey("m_nSubclassID")
	abilitySlotField             = newFieldKey("m_eAbilitySlot")
	upgradeInfoField             = newFieldKey("m_nUpgradeInfo")
	levelFields                  = fieldKeys("m_nLevel", "m_PlayerDataGlobal.m_iLevel")
	ownerEntityField             = newFieldKey("m_hOwnerEntity")
	heroPawnFields               = fieldKeys("m_hHeroPawn", "m_hPawn")
	goldNetWorthField            = newFieldKey("m_PlayerDataGlobal.m_iGoldNetWorth")
	goldField                    = newFieldKey("m_PlayerDataGlobal.m_iGold")
	originalLaneAssignmentFields = fieldKeys("m_nOriginalLaneAssignment", "m_nAssignedLane")
	remainingChargesField        = newFieldKey("m_iRemainingCharges")
	latchTimeField               = newFieldKey("m_CCitadelAbilityComponent.m_ResourceStamina.m_flLatchTime")
	latchValueField              = newFieldKey("m_CCitadelAbilityComponent.m_ResourceStamina.m_flLatchValue")
	cooldownStartField           = newFieldKey("m_flCooldownStart")
	chargeRechargeStartField     = newFieldKey("m_flChargeRechargeStart")
	chargeRechargeEndField       = newFieldKey("m_flChargeRechargeEnd")
	cooldownEndField             = newFieldKey("m_flCooldownEnd")
	deathsField                  = newFieldKey("m_PlayerDataGlobal.m_iDeaths")
	lastHitsField                = newFieldKey("m_PlayerDataGlobal.m_iLastHits")
	deniesField                  = newFieldKey("m_PlayerDataGlobal.m_iDenies")
	killStreakField              = newFieldKey("m_PlayerDataGlobal.m_iKillStreak")
	heroDamageField              = newFieldKey("m_PlayerDataGlobal.m_iHeroDamage")
	playerSlotFields             = fieldKeys("m_iPlayerSlot", "m_nPlayerSlot", "m_iPlayerID", "m_nPlayerID", "m_iPlayerIndex", "m_nPlayerIndex", "m_unLobbyPlayerSlot")
	groundEntityField            = newFieldKey("m_hGroundEntity")
	duckedField                  = newFieldKey("m_pMovementServices.m_bDucked")
	steamIDField                 = newFieldKey("m_steamID")
	playerNameField              = newFieldKey("m_iszPlayerName")
	lobbyPlayerSlotField         = newFieldKey("m_unLobbyPlayerSlot")
	jumpedField                  = newFieldKey("m_bJumped")
	desiredAirJumpCountField     = newFieldKey("m_nDesiredAirJumpCount")
	executedAirJumpCountField    = newFieldKey("m_nExecutedAirJumpCount")
	consecutiveAirJumpsField     = newFieldKey("m_nConsecutiveAirJumps")
	consecutiveWallJumpsField    = newFieldKey("m_nConsecutiveWallJumps")
	canDashJumpField             = newFieldKey("m_bCanDashJump")
	inSlideJumpField             = newFieldKey("m_bInSlideJump")
	castCompletedTimeField       = newFieldKey("m_flCastCompletedTime")
	clientCameraFields           = fieldKeys("m_angClientCamera")
	clientCameraAxisFields       = fieldKeys("m_angClientCamera.m_x", "m_angClientCamera.m_y", "m_angClientCamera.m_z")
	eyeAnglesFields              = fieldKeys("m_angEyeAngles", "CBodyComponent.m_skeletonInstance.m_angRotation")
	eyeAngleAxisFields           = fieldKeys("m_angEyeAngles.m_x", "m_angEyeAngles.m_y", "m_angEyeAngles.m_z")
	velocityFields               = fieldKeys("m_vecVelocity")
	velocityAxisFields           = fieldKeys("m_vecVelocity.m_vecX", "m_vecVelocity.m_vecY", "m_vecVelocity.m_vecZ")
	playerIDFields               = fieldKeys("m_iPlayerSlot", "m_nPlayerSlot", "m_iPlayerID", "m_nPlayerID", "m_iPlayerIndex", "m_nPlayerIndex")
)

// bodyOrigins are the fields that hold an entity's origin. Modern flattened
// serializers nest it under the skeleton instance; older replays expose it
// directly on CBodyComponent.
var bodyOrigins = []string{
	"CBodyComponent.m_skeletonInstance.m_vecOrigin",
	"m_CBodyComponent.m_skeletonInstance.m_vecOrigin",
	"CBodyComponent",
	"m_CBodyComponent",
}

// bodyCellFields and bodyVecFields list, for each axis, the cell and in-cell
// offset field of every body origin, in bodyOrigins order.
var bodyCellFields, bodyVecFields = bodyAxisFields()

func bodyAxisFields() (cells, vecs [3][]fieldKey) {
	for i, axis := range [3]string{"X", "Y", "Z"} {
		for _, base := range bodyOrigins {
			cells[i] = append(cells[i], newFieldKey(base+".m_cell"+axis))
			vecs[i] = append(vecs[i], newFieldKey(base+".m_vec"+axis))
		}
	}
	return cells, vecs
}

// positionSources holds every "cell+offset" source field name sample can
// report, so building a sample allocates no string.
var positionSources = func() map[[2]string]string {
	m := make(map[[2]string]string)
	for axis := range 3 {
		for _, cell := range bodyCellFields[axis] {
			for _, vec := range bodyVecFields[axis] {
				m[[2]string{cell.name, vec.name}] = cell.name + "+" + vec.name
			}
		}
	}
	return m
}()

// positionSourceField names the cell and offset fields one position axis came from.
func positionSourceField(cell, vec string) string {
	if name, ok := positionSources[[2]string{cell, vec}]; ok {
		return name
	}
	return cell + "+" + vec
}

// sample builds a typed snapshot of the entity's current state at a tick.
func (e *Entity) sample(tick uint32, gameTime float64, maxCoord float32) (EntitySample, bool) {
	return e.sampleWithBounds(tick, gameTime, [3]float32{maxCoord, maxCoord, maxCoord})
}

// sampleWithBounds builds a typed snapshot using per-axis coordinate bounds.
func (e *Entity) sampleWithBounds(tick uint32, gameTime float64, maxCoords [3]float32) (EntitySample, bool) {
	s := EntitySample{
		Tick:         tick,
		GameTime:     gameTime,
		Entity:       e.index,
		EntitySerial: e.serial,
		ClassID:      e.class.id,
		ClassName:    e.class.name,
		PlayerSlot:   -1,
	}

	// Preserve lifecycle separately because dead entities can retain positive health.
	s.LifeState, s.LifeStateTick, s.HasLifeState = firstUInt32AtAny(e, lifeStateField)
	s.Health, s.HealthTick, s.HasHealth = firstFloat32AtAny(e, healthFields...)
	s.MaxHealth, s.MaxHealthTick, _ = firstFloat32AtAny(e, maxHealthFields...)
	s.Shield, s.ShieldTick, s.HasShield = firstFloat32AtAny(e, shieldFields...)
	s.MaxShield, s.MaxShieldTick, _ = firstFloat32AtAny(e, maxShieldFields...)
	s.HeroID, s.HeroIDTick, s.HasHeroID = firstUInt32AtAny(e, heroIDFields...)
	s.Team, s.TeamTick, s.HasTeam = firstInt32AtAny(e, teamNumField)
	s.CameraAngles, s.CameraAnglesTicks, s.CameraAnglesSourceFields, s.HasCameraAngles = e.vector3(
		clientCameraFields,
		clientCameraAxisFields,
	)
	if facing, ticks, fields, present := e.vector3(eyeAnglesFields, eyeAngleAxisFields); present[0] || present[1] || present[2] {
		s.FacingX, s.FacingY, s.FacingZ = facing[0], facing[1], facing[2]
		s.FacingXTick, s.FacingYTick, s.FacingZTick = ticks[0], ticks[1], ticks[2]
		s.FacingXSourceField, s.FacingYSourceField, s.FacingZSourceField = fields[0], fields[1], fields[2]
		s.HasFacingX, s.HasFacingY, s.HasFacingZ = present[0], present[1], present[2]
		s.HasFacing = present[0] && present[1] && present[2]
	}
	if velocity, ticks, fields, present := e.vector3(velocityFields, velocityAxisFields); present[0] || present[1] || present[2] {
		s.VelocityX, s.VelocityY, s.VelocityZ = velocity[0], velocity[1], velocity[2]
		s.VelocityXTick, s.VelocityYTick, s.VelocityZTick = ticks[0], ticks[1], ticks[2]
		s.VelocityXSourceField, s.VelocityYSourceField, s.VelocityZSourceField = fields[0], fields[1], fields[2]
		s.HasVelocityX, s.HasVelocityY, s.HasVelocityZ = present[0], present[1], present[2]
		s.HasVelocity = present[0] && present[1] && present[2]
	}
	if ground, ok := asUint32(e.keyed(groundEntityField)); ok {
		s.Grounded = validEntityHandle(ground)
		s.HasGrounded = true
	}
	if crouching, ok := e.keyed(duckedField).(bool); ok {
		s.Crouching = crouching
		s.HasCrouching = true
	}
	x, xTick, xField, okX := firstFloat32At(e, bodyCellFields[0]...)
	y, yTick, yField, okY := firstFloat32At(e, bodyCellFields[1]...)
	z, zTick, zField, okZ := firstFloat32At(e, bodyCellFields[2]...)
	vx, vxTick, vxField, vxOK := firstFloat32At(e, bodyVecFields[0]...)
	vy, vyTick, vyField, vyOK := firstFloat32At(e, bodyVecFields[1]...)
	vz, vzTick, vzField, vzOK := firstFloat32At(e, bodyVecFields[2]...)
	if okX && okY && okZ && vxOK && vyOK && vzOK {
		s.PositionX = deadlockCoordFromCell(x, vx, maxCoords[0])
		s.PositionY = deadlockCoordFromCell(y, vy, maxCoords[1])
		s.PositionZ = deadlockCoordFromCell(z, vz, maxCoords[2])
		s.PositionXTick = minTick(xTick, vxTick)
		s.PositionYTick = minTick(yTick, vyTick)
		s.PositionZTick = minTick(zTick, vzTick)
		s.PositionXSourceField = positionSourceField(xField, vxField)
		s.PositionYSourceField = positionSourceField(yField, vyField)
		s.PositionZSourceField = positionSourceField(zField, vzField)
		s.HasPosition = true
	}
	s.SubclassID, s.SubclassIDTick, s.HasSubclassID = firstUInt32AtAny(e, subclassIDField)
	s.AbilitySlot, s.AbilitySlotTick, s.HasAbilitySlot = firstUInt32AtAny(e, abilitySlotField)
	s.UpgradeInfo, s.UpgradeInfoTick, s.HasUpgradeInfo = firstUInt32AtAny(e, upgradeInfoField)
	s.Level, s.LevelTick, s.HasLevel = firstUInt32AtAny(e, levelFields...)
	if handle, handleTick, ok := firstUInt32AtAny(e, ownerEntityField); ok && validEntityHandle(handle) {
		s.OwnerEntity = int32(handle & uint32(entityHandleMask))
		s.OwnerEntitySerial = int32(handle >> 14)
		s.OwnerEntityTick = handleTick
		s.HasOwnerEntity = true
	}
	if handle, handleTick, ok := firstUInt32AtAny(e, heroPawnFields...); ok && validEntityHandle(handle) {
		s.PawnEntity = int32(handle & uint32(entityHandleMask))
		s.PawnEntitySerial = int32(handle >> 14)
		s.PawnEntityTick = handleTick
		s.HasPawnEntity = true
	}
	if value, valueTick, ok := firstInt32AtAny(e, goldNetWorthField); ok {
		s.NetWorth, s.NetWorthTick, s.HasNetWorth = value, valueTick, true
	}
	if value, valueTick, ok := firstInt32AtAny(e, goldField); ok {
		s.Souls, s.SoulsTick, s.HasSouls = value, valueTick, true
	}
	// The game clears the assigned lane once laning ends; the original
	// assignment keeps the lane the hero started in.
	if value, valueTick, ok := firstInt32AtAny(e, originalLaneAssignmentFields...); ok {
		s.Lane, s.LaneTick, s.HasLane = value, valueTick, true
	}
	if value, valueTick, ok := firstInt32AtAny(e, remainingChargesField); ok {
		s.RemainingCharges, s.RemainingChargesTick, s.HasRemainingCharges = value, valueTick, true
	}
	if value, valueTick, _, ok := firstFloat32At(e, latchTimeField); ok {
		s.StaminaLatchTime, s.StaminaLatchTimeTick, s.HasStaminaLatchTime = value, valueTick, true
	}
	if value, valueTick, _, ok := firstFloat32At(e, latchValueField); ok {
		s.StaminaLatchValue, s.StaminaLatchValueTick, s.HasStaminaLatchValue = value, valueTick, true
	}
	if value, valueTick, _, ok := firstFloat32At(e, cooldownStartField); ok {
		s.CooldownStart, s.CooldownStartTick, s.HasCooldownStart = value, valueTick, true
	}
	if value, valueTick, _, ok := firstFloat32At(e, chargeRechargeStartField); ok {
		s.ChargeRechargeStart, s.ChargeRechargeStartTick, s.HasChargeRechargeStart = value, valueTick, true
	}
	if value, valueTick, _, ok := firstFloat32At(e, chargeRechargeEndField); ok {
		s.ChargeRechargeEnd, s.ChargeRechargeEndTick, s.HasChargeRechargeEnd = value, valueTick, true
	}
	if value, valueTick, _, ok := firstFloat32At(e, cooldownEndField); ok {
		s.CooldownEnd, s.CooldownEndTick, s.HasCooldownEnd = value, valueTick, true
	}
	if value, valueTick, ok := firstInt32AtAny(e, deathsField); ok {
		s.Deaths, s.DeathsTick, s.HasDeaths = value, valueTick, true
	}
	if value, valueTick, ok := firstInt32AtAny(e, lastHitsField); ok {
		s.LastHits, s.LastHitsTick, s.HasLastHits = value, valueTick, true
	}
	if value, valueTick, ok := firstInt32AtAny(e, deniesField); ok {
		s.Denies, s.DeniesTick, s.HasDenies = value, valueTick, true
	}
	if value, valueTick, ok := firstInt32AtAny(e, killStreakField); ok {
		s.KillStreak, s.KillStreakTick, s.HasKillStreak = value, valueTick, true
	}
	if value, valueTick, ok := firstInt32AtAny(e, heroDamageField); ok {
		s.HeroDamage, s.HeroDamageTick, s.HasHeroDamage = value, valueTick, true
	}
	if slot, _, ok := firstInt32AtAny(e, playerSlotFields...); ok && slot >= 0 {
		s.PlayerSlot = slot
	}
	hasSignal := s.HasCameraAngles[0] || s.HasCameraAngles[1] || s.HasCameraAngles[2] ||
		s.HasHealth || s.HasShield || s.HasPosition || s.HasFacing ||
		s.HasVelocity ||
		s.HasFacingX || s.HasFacingY || s.HasFacingZ ||
		s.HasVelocityX || s.HasVelocityY || s.HasVelocityZ
	return s, hasSignal || s.HasGrounded || s.HasCrouching
}

// fieldValue returns a field value with the tick it was last updated.
func (e *Entity) fieldValue(name string) (any, uint32, bool) {
	if e.class == nil {
		return nil, 0, false
	}
	fp, ok := e.class.pathForName(name)
	if !ok {
		return nil, 0, false
	}
	return e.valueAt(&fp)
}

// keyValue is fieldValue for a registered key, resolved without hashing.
func (e *Entity) keyValue(k fieldKey) (any, uint32, bool) {
	if e.class == nil {
		return nil, 0, false
	}
	np := e.class.pathForKey(k)
	if !np.found {
		return nil, 0, false
	}
	return e.valueAt(&np.path)
}

// keyed returns a key's current value, or nil when it is unset.
func (e *Entity) keyed(k fieldKey) any {
	v, _, _ := e.keyValue(k)
	return v
}

// valueAt reads the set, non-nil value at fp with its tick.
func (e *Entity) valueAt(fp *fieldPath) (any, uint32, bool) {
	v, tick, ok := e.state.get(fp)
	if !ok || v == nil {
		return nil, 0, false
	}
	return v, tick, true
}

// vector3 reads a 3-component value, preferring a single vector field and
// falling back to per-component fields.
func (e *Entity) vector3(vectorKeys, componentKeys []fieldKey) ([3]float32, [3]uint32, [3]string, [3]bool) {
	var values [3]float32
	var ticks [3]uint32
	var fields [3]string
	var present [3]bool
	for _, k := range vectorKeys {
		if v, tick, ok := e.keyValue(k); ok {
			if vector, ok := v.([]float32); ok && len(vector) >= 3 {
				copy(values[:], vector[:3])
				ticks = [3]uint32{tick, tick, tick}
				fields = [3]string{k.name, k.name, k.name}
				present = [3]bool{true, true, true}
				return values, ticks, fields, present
			}
		}
	}
	if len(componentKeys) != 3 {
		return values, ticks, fields, present
	}
	for i, k := range componentKeys {
		v, tick, ok := e.keyValue(k)
		value, valueOK := asFloat32(v)
		if ok && valueOK {
			values[i], ticks[i], fields[i], present[i] = value, tick, k.name, true
		}
	}
	return values, ticks, fields, present
}

// firstFloat32At returns the first readable float field among keys with its tick and source name.
func firstFloat32At(e *Entity, keys ...fieldKey) (float32, uint32, string, bool) {
	for _, k := range keys {
		v, tick, ok := e.keyValue(k)
		if !ok {
			continue
		}
		if value, ok := asFloat32(v); ok {
			return value, tick, k.name, true
		}
	}
	return 0, 0, "", false
}

// minTick returns the earlier of two ticks.
func minTick(a, b uint32) uint32 {
	if a < b {
		return a
	}
	return b
}

// firstFloat32AtAny returns the first readable float field among keys with its tick.
func firstFloat32AtAny(e *Entity, keys ...fieldKey) (float32, uint32, bool) {
	for _, k := range keys {
		if value, tick, _, ok := firstFloat32At(e, k); ok {
			return value, tick, true
		}
	}
	return 0, 0, false
}

// firstUInt32AtAny returns the first uint32-convertible field among keys with its tick.
func firstUInt32AtAny(e *Entity, keys ...fieldKey) (uint32, uint32, bool) {
	for _, k := range keys {
		v, tick, ok := e.keyValue(k)
		if !ok {
			continue
		}
		converted, ok := asUint32(v)
		if ok {
			return converted, tick, true
		}
	}
	return 0, 0, false
}

// firstInt32AtAny returns the first int32-convertible field among keys with its tick.
func firstInt32AtAny(e *Entity, keys ...fieldKey) (int32, uint32, bool) {
	for _, k := range keys {
		v, tick, ok := e.keyValue(k)
		if !ok {
			continue
		}
		converted, ok := asInt32(v)
		if ok {
			return converted, tick, true
		}
	}
	return 0, 0, false
}

// deadlockDefaultOriginCell is the default world origin cell when neither
// ServerInfo.max_coord nor CWorld provides one.
const deadlockDefaultOriginCell int32 = 64

// deadlockDefaultMaxCoord is the world coordinate bound used when a replay
// lacks a server-announced value (cell 64 * 512 = 32768).
const deadlockDefaultMaxCoord float32 = float32(deadlockDefaultOriginCell * 512)

// deadlockCoordFromCell converts a cell plus local offset into world
// coordinates, offset by the server-announced coordinate bound.
func deadlockCoordFromCell(cell, vec, maxCoord float32) float32 {
	return float32(int32(cell)*512-int32(maxCoord)) + vec
}

// coordBounds returns the per-axis coordinate bounds, preferring ServerInfo's
// max_coord, then CWorld's zero-offset origin cells, then the default cell 64.
func (p *Parser) coordBounds() [3]float32 {
	if p.serverMaxCoordSet && p.maxCoord > 0 {
		return [3]float32{p.maxCoord, p.maxCoord, p.maxCoord}
	}
	if p.hasOriginCells {
		return [3]float32{
			float32(p.originCells[0] * 512),
			float32(p.originCells[1] * 512),
			float32(p.originCells[2] * 512),
		}
	}
	if p.maxCoord > 0 {
		return [3]float32{p.maxCoord, p.maxCoord, p.maxCoord}
	}
	return [3]float32{deadlockDefaultMaxCoord, deadlockDefaultMaxCoord, deadlockDefaultMaxCoord}
}

// OriginCells returns the per-axis origin cell observed on CWorld (entity 0),
// if any.
func (p *Parser) OriginCells() ([3]int32, bool) {
	return p.originCells, p.hasOriginCells
}

// observeWorldOrigin captures CWorld's (entity 0) per-axis origin cell when
// its local offset vector is zero.
func (p *Parser) observeWorldOrigin(e *Entity) {
	if e == nil || e.index != 0 || e.class == nil || e.class.name != "CWorld" {
		return
	}
	cx, _, _, okX := firstFloat32At(e, bodyCellFields[0]...)
	cy, _, _, okY := firstFloat32At(e, bodyCellFields[1]...)
	cz, _, _, okZ := firstFloat32At(e, bodyCellFields[2]...)
	vx, _, _, vxOK := firstFloat32At(e, bodyVecFields[0]...)
	vy, _, _, vyOK := firstFloat32At(e, bodyVecFields[1]...)
	vz, _, _, vzOK := firstFloat32At(e, bodyVecFields[2]...)
	if !okX || !okY || !okZ || !vxOK || !vyOK || !vzOK {
		return
	}
	if vx == 0 && vy == 0 && vz == 0 {
		p.originCells = [3]int32{int32(cx), int32(cy), int32(cz)}
		p.hasOriginCells = true
	}
}

// FindEntity returns the current parser state for an entity index, or nil when absent.
func (p *Parser) FindEntity(index int32) *Entity {
	return p.entities[index]
}

// HeroHealth reads bonus-inclusive hero health from controller
// m_PlayerDataGlobal.{m_iHealth, m_iHealthMax, m_bAlive} with fallback to pawn
// health, zeroing health whenever m_bAlive == 0 or
// (pawn.m_iMaxHealth > 0 && pawn.m_iHealth <= 0).
func HeroHealth(pawn, controller *Entity) (health, maxHealth float32, alive, ok bool) {
	// Read pawn health for fallback and death detection.
	var pawnHealth, pawnMax float32
	var hasPawnHealth, hasPawnMax bool
	if pawn != nil {
		pawnHealth, _, hasPawnHealth = firstFloat32AtAny(pawn, healthFields...)
		pawnMax, _, hasPawnMax = firstFloat32AtAny(pawn, maxHealthFields...)
	}

	// Prefer controller m_PlayerDataGlobal health because pawn m_iMaxHealth
	// excludes bonus health from items and boons.
	hasCtrlAlive := false
	ctrlAlive := true
	if controller != nil {
		if ch, _, chOK := firstFloat32AtAny(controller, controllerHealthField); chOK {
			if cm, _, cmOK := firstFloat32AtAny(controller, controllerMaxHealthField); cmOK && cm > 0 {
				health, maxHealth, ok = ch, cm, true
			}
		}
		if v := controller.keyed(controllerAliveField); v != nil {
			switch a := v.(type) {
			case bool:
				ctrlAlive, hasCtrlAlive = a, true
			default:
				if u, uOK := asUint32(v); uOK {
					ctrlAlive, hasCtrlAlive = u != 0, true
				}
			}
		}
	}
	if !ok && hasPawnHealth {
		health, maxHealth, ok = pawnHealth, pawnMax, true
	}

	// Zero health on dead heroes because controller health can stay non-zero after death.
	dead := (hasCtrlAlive && !ctrlAlive) || (hasPawnMax && pawnMax > 0 && hasPawnHealth && pawnHealth <= 0)
	alive = !dead
	if dead {
		health = 0
		if !ok && hasPawnMax {
			maxHealth = pawnMax
			ok = true
		}
	}
	return health, maxHealth, alive, ok
}

// applyControllerHealth overrides a hero pawn sample's health and max health
// with its owner CCitadelPlayerController.m_PlayerDataGlobal values and applies
// death zeroing.
func (p *Parser) applyControllerHealth(e *Entity, s *EntitySample) {
	if e == nil || e.class == nil || e.class.name != "CCitadelPlayerPawn" {
		return
	}
	var ctrl *Entity
	if s.HasOwnerEntity {
		if owner := p.FindEntity(s.OwnerEntity); owner != nil && owner.active &&
			owner.serial == s.OwnerEntitySerial && owner.class != nil && isPlayerControllerClass(owner.class.name) {
			ctrl = owner
		}
	}
	health, maxHealth, _, ok := HeroHealth(e, ctrl)
	if !ok {
		return
	}
	s.Health = health
	s.MaxHealth = maxHealth
	s.HasHealth = true
	if ctrl != nil {
		if _, tick, has := firstFloat32AtAny(ctrl, controllerHealthField); has {
			s.HealthTick = tick
		}
		if _, tick, has := firstFloat32AtAny(ctrl, controllerMaxHealthField); has {
			s.MaxHealthTick = tick
		}
	}
}

// SampleEntity samples e at the parser's current tick, with the same fields
// and world coordinates as an entity sample event. Event streams emit samples
// only for heroes; this reads any entity, such as an objective, on demand. It
// reports false when e is nil, inactive, or has no class.
func (p *Parser) SampleEntity(e *Entity) (EntitySample, bool) {
	if e == nil || !e.active || e.class == nil {
		return EntitySample{}, false
	}
	s, ok := e.sampleWithBounds(p.clock.Tick(), p.clock.GameTime(), p.coordBounds())
	p.applyControllerHealth(e, &s)
	return s, ok
}

// validEntityHandle rejects both Source 2 invalid-handle sentinels.
func validEntityHandle(handle uint32) bool {
	return handle != invalidEntityHandle && handle != ^uint32(0)
}

// MatchesHandle reports whether a valid full handle names this exact snapshot
// entity incarnation, including its serial rather than only its index.
func (s EntitySample) MatchesHandle(handle uint32) bool {
	return validEntityHandle(handle) && s.Entity >= 0 && s.EntitySerial >= 0 &&
		int32(handle&uint32(entityHandleMask)) == s.Entity && int32(handle>>14) == s.EntitySerial
}

// FindEntityByHandle returns the current entity for a Source 2 entity handle.
func (p *Parser) FindEntityByHandle(handle uint64) *Entity {
	if handle > uint64(^uint32(0)) || !validEntityHandle(uint32(handle)) {
		return nil
	}
	e := p.FindEntity(int32(handle & entityHandleMask))
	if e == nil || e.serial != int32(handle>>14) {
		return nil
	}
	return e
}

// NextEntitySample returns the next typed hero/entity sample from packet entity
// updates.
func (p *Parser) NextEntitySample() (EntitySample, error) {
	for len(p.pendingSamples) == 0 {
		if _, err := p.NextMessage(); err != nil {
			return EntitySample{}, err
		}
	}
	s := p.pendingSamples[0]
	copy(p.pendingSamples, p.pendingSamples[1:])
	p.pendingSamples = p.pendingSamples[:len(p.pendingSamples)-1]
	sanitizeEntitySample(&s)
	return s, nil
}

// applyPacketEntities decodes a packet entities update and applies creates, updates, and deletes to parser state.
func (p *Parser) applyPacketEntities(tick uint32, msg *protocol.CSVCMsg_PacketEntities) error {
	buf := msg.GetEntityData()
	if len(buf) == 0 {
		buf = msg.GetSerializedEntities()
	}
	r := newPacketReader(buf)
	index := int32(-1)
	updates := int(msg.GetUpdatedEntries())
	for ; updates > 0; updates-- {
		off, err := r.readUBitVar()
		if err != nil {
			return err
		}
		index += int32(off) + 1
		cmd, err := r.readBits(2)
		if err != nil {
			return err
		}
		if cmd&1 == 0 {
			if cmd&2 != 0 {
				p.entityCreates++
				classID, err := r.readBits(p.classIDBits)
				if err != nil {
					return err
				}
				serial, err := r.readBits(17)
				if err != nil {
					return err
				}
				if _, err := r.readUvarint32(); err != nil {
					return err
				}
				class := p.classesByID[int32(classID)]
				if class == nil {
					return errUnknownEntityClass
				}
				// A full-packet resend with unchanged (index, class_id, serial)
				// continues the existing entity and preserves its field history.
				if old := p.entities[index]; old != nil && old.class != nil && old.class.id == int32(classID) && old.serial == int32(serial) {
					old.active = true
					if err := p.readFields(old, r, tick); err != nil {
						return err
					}
					p.observeWorldOrigin(old)
					p.appendEntitySample(tick, old)
					continue
				}
				// The game can replace an entity without deleting it first, so
				// tell a caller that still holds the old one.
				if old := p.entities[index]; old != nil {
					old.active = false
				}
				delete(p.entityPlayerSlots, index)
				e := newEntity(index, int32(serial), class)
				p.entities[index] = e
				if err := p.applyBaseline(e); err != nil {
					return err
				}
				if err := p.readFields(e, r, tick); err != nil {
					return err
				}
				p.observeWorldOrigin(e)
				p.appendEntitySample(tick, e)
				continue
			}
			e := p.entities[index]
			if e == nil {
				return packetEntityError{tick: tick, index: index, command: cmd, err: errUnknownEntity}
			}
			p.entityUpdates++
			if !e.active {
				e.active = true
			}
			if err := p.readFields(e, r, tick); err != nil {
				return err
			}
			p.observeWorldOrigin(e)
			p.appendEntitySample(tick, e)
			continue
		}
		p.entityLeaves++
		e := p.entities[index]
		if e == nil {
			if cmd&2 != 0 {
				p.entityDeletes++
			}
			continue
		}
		e.active = false
		if cmd&2 != 0 {
			p.entityDeletes++
			delete(p.entities, index)
			delete(p.entityPlayerSlots, index)
		}
	}
	return nil
}

// classBaseline is one class's instance baseline: the serialized field values
// every new entity of the class starts from, and their decoded form.
type classBaseline struct {
	// raw is the baseline as the instancebaseline string table carries it.
	raw []byte
	// class is the class state was decoded with.
	class *entityClass
	// state is raw decoded at tick 0, built by the class's first create.
	state *fieldState
}

// applyBaseline sets a new entity's fields to its class baseline. The first
// entity of a class decodes the baseline; later ones clone that decode, so a
// create costs one copy instead of a full field decode.
func (p *Parser) applyBaseline(e *Entity) error {
	b := p.classBaselines[e.class.id]
	if b == nil || len(b.raw) == 0 {
		return nil
	}
	if b.state != nil && b.class == e.class {
		e.state = b.state.clone()
		return nil
	}
	if err := p.readFields(e, newPacketReader(b.raw), 0); err != nil {
		return err
	}
	b.class, b.state = e.class, e.state.clone()
	return nil
}

// readFields decodes field paths from the reader and stores e's values with
// their tick. The paths decode into p.fieldPaths, which every update reuses.
func (p *Parser) readFields(e *Entity, r *packetReader, tick uint32) error {
	paths, err := readFieldPaths(r, p.fieldPaths)
	if err != nil {
		return entityDecodeError{entity: e, err: err}
	}
	p.fieldPaths = paths
	for _, fp := range paths {
		d, _ := e.class.decoder(fp)
		if d == nil {
			return entityDecodeError{entity: e, path: fp, field: e.class.fieldByPath(fp), rootField: e.class.rootField(fp), fieldName: e.class.fieldName(fp), err: errUnknownFieldPath}
		}
		v, err := d(r)
		if err != nil {
			return entityDecodeError{entity: e, path: fp, field: e.class.fieldByPath(fp), rootField: e.class.rootField(fp), fieldName: e.class.fieldName(fp), err: err}
		}
		e.state.set(fp, v, tick)
	}
	return nil
}

// entityDecodeError wraps an entity field decoding failure with debug context.
type entityDecodeError struct {
	entity    *Entity
	path      fieldPath
	field     *field
	rootField *field
	fieldName string
	err       error
}

// Error includes the entity and field context of the decode failure.
func (e entityDecodeError) Error() string {
	s := e.err.Error()
	if e.entity != nil {
		s += " entity=" + strconv.Itoa(int(e.entity.index))
		if e.entity.class != nil {
			s += " class=" + e.entity.class.name
		}
	}
	if e.path.last >= 0 {
		s += " path=" + e.path.String()
	}
	if e.fieldName != "" {
		s += " field=" + e.fieldName
	}
	if e.field != nil {
		s += " type=" + e.field.varType + " model=" + strconv.Itoa(e.field.model)
	}
	if e.rootField != nil && e.rootField != e.field {
		s += " root_type=" + e.rootField.varType + " root_model=" + strconv.Itoa(e.rootField.model)
		if e.rootField.serializerName != "" {
			s += " root_serializer=" + e.rootField.serializerName
		}
		if e.rootField.serializer != nil {
			s += " root_fields=" + strconv.Itoa(len(e.rootField.serializer.fields))
		}
	}
	return s
}

// Unwrap returns the underlying field decode error.
func (e entityDecodeError) Unwrap() error {
	return e.err
}

// packetEntityError wraps a packet entity failure with tick and index context.
type packetEntityError struct {
	tick    uint32
	index   int32
	command uint32
	err     error
}

// Error identifies the packet operation and entity that failed.
func (e packetEntityError) Error() string {
	return e.err.Error() +
		" tick=" + strconv.FormatUint(uint64(e.tick), 10) +
		" entity=" + strconv.Itoa(int(e.index)) +
		" command=" + strconv.FormatUint(uint64(e.command), 10)
}

// Unwrap returns the underlying packet entity error.
func (e packetEntityError) Unwrap() error {
	return e.err
}

// appendControllerSample emits a throttled controller scoreboard sample.
func (p *Parser) appendControllerSample(tick uint32, e *Entity) {
	// One sample per controller per second of game time keeps the stream
	// bounded while still resolving economy curves.
	if t, ok := p.lastControllerSample[e.index]; ok && tick-t < 64 {
		return
	}
	p.lastControllerSample[e.index] = tick
	cs := &ControllerSample{
		Tick:      normalizedTick(tick),
		GameTime:  p.clock.GameTime(),
		Entity:    e.index,
		ClassID:   e.class.id,
		ClassName: e.class.name,
	}
	if v, ok := e.keyed(steamIDField).(uint64); ok {
		cs.SteamID = v
	}
	cs.PlayerName, _ = e.keyed(playerNameField).(string)
	intFields := []struct {
		name string
		dst  *int32
	}{
		{"m_PlayerDataGlobal.m_iGoldNetWorth", &cs.NetWorth},
		{"m_PlayerDataGlobal.m_iHeroDamage", &cs.HeroDamage},
		{"m_PlayerDataGlobal.m_iHeroHealing", &cs.HeroHealing},
		{"m_PlayerDataGlobal.m_iCreepGold", &cs.CreepGold},
		{"m_PlayerDataGlobal.m_iCreepGoldKill", &cs.CreepGoldKill},
		{"m_PlayerDataGlobal.m_iCreepGoldNeutral", &cs.CreepGoldNeutral},
		{"m_PlayerDataGlobal.m_iCreepGoldAirOrb", &cs.CreepGoldAirOrb},
		{"m_PlayerDataGlobal.m_iCreepGoldGroundOrb", &cs.CreepGoldGroundOrb},
		{"m_PlayerDataGlobal.m_iCreepGoldDeny", &cs.CreepGoldDeny},
		{"m_PlayerDataGlobal.m_iCreepGoldSoloBonus", &cs.CreepGoldSoloBonus},
		{"m_PlayerDataGlobal.m_iGold", &cs.Souls},
		{"m_PlayerDataGlobal.m_iLevel", &cs.Level},
		{"m_PlayerDataGlobal.m_iLastHits", &cs.LastHits},
		{"m_PlayerDataGlobal.m_iDenies", &cs.Denies},
		{"m_PlayerDataGlobal.m_iPlayerKills", &cs.Kills},
		{"m_PlayerDataGlobal.m_iPlayerAssists", &cs.Assists},
		{"m_PlayerDataGlobal.m_iDeaths", &cs.Deaths},
	}
	for _, f := range intFields {
		v, ok := e.Int32(f.name)
		if ok {
			*f.dst = v
		}
	}
	slot, ok := asInt32(e.keyed(lobbyPlayerSlotField))
	if !ok {
		slot = -1
	}
	p.pendingEvents = append(p.pendingEvents, Event{
		Type:             EventControllerSample,
		Tick:             cs.Tick,
		GameTime:         cs.GameTime,
		Entity:           e.index,
		PlayerSlot:       slot,
		ControllerSample: cs,
	})
}

// isPlayerControllerClass reports whether a class name is a player controller.
func isPlayerControllerClass(name string) bool {
	return strings.Contains(name, "CitadelPlayerController")
}

// isItemClass reports whether a network class is a shop item's entity, whose
// active starts a cooldown as an ability's does. Item classes take several
// forms: CCitadel_Item_WarpStone, CItem_FleetfootBoots, CItemCapacitor and
// CCitadel_ArmorUpgrade_DebuffReducer, which is Dispel Magic. A pickup's class
// matches too, but no hero owns it, so its cooldowns make no cast.
func isItemClass(name string) bool {
	return strings.HasPrefix(name, "CItem") || strings.Contains(name, "Item") || strings.Contains(name, "Upgrade")
}

// appendEntitySample routes a fresh entity sample to the right event queue.
func (p *Parser) appendEntitySample(tick uint32, e *Entity) {
	if e == nil || e.class == nil || !e.active {
		return
	}
	p.updateEntityPlayerSlot(e)
	if p.worldSnapshotMode {
		return
	}
	if isPlayerControllerClass(e.class.name) {
		p.appendControllerSample(tick, e)
		return
	}
	if e.class.name == "CCitadel_Ability_Jump" {
		p.appendJumpStateEvent(tick, e)
		p.appendAbilityChargeEvent(tick, e)
		p.appendAbilityCastEvent(tick, e)
		return
	}
	if strings.Contains(e.class.name, "Ability") || isItemClass(e.class.name) {
		p.appendAbilityChargeEvent(tick, e)
		p.appendAbilityCastEvent(tick, e)
		return
	}
	if e.class.name == laneTrooperClass {
		p.appendTrooperSample(tick, e)
		return
	}
	if isProjectileClass(e.class.name) {
		p.appendProjectileSample(tick, e)
		return
	}
	if !isLikelyHeroClass(e.class.name) {
		return
	}
	if sample, ok := e.sampleWithBounds(tick, p.clock.GameTime(), p.coordBounds()); ok {
		p.applyControllerHealth(e, &sample)
		if !p.eventOnly {
			p.pendingSamples = append(p.pendingSamples, sample)
		}
		slot, ok := p.entityPlayerSlots[sample.Entity]
		if !ok {
			slot = -1
		}
		p.pendingEvents = append(p.pendingEvents, Event{
			Type:         EventEntitySample,
			Tick:         sample.Tick,
			GameTime:     sample.GameTime,
			Entity:       sample.Entity,
			EntitySerial: sample.EntitySerial,
			PlayerSlot:   slot,
			EntitySample: &sample,
		})
	}
}

// laneTrooperClass is the class of the troopers that walk the lanes.
const laneTrooperClass = "CNPC_Trooper"

// trooperSampleTicks is the minimum tick gap between samples of one trooper:
// four samples a second of game time at the 64 Hz tick rate.
const trooperSampleTicks = 16

// appendTrooperSample emits a throttled position sample for a lane trooper as
// a trooper_sample event, so a consumer can draw each wave without the per-tick
// stream that heroes get.
func (p *Parser) appendTrooperSample(tick uint32, e *Entity) {
	epoch := entityEpoch{index: e.index, serial: e.serial}
	if last, ok := p.trooperLastSample[epoch]; ok && tick-last < trooperSampleTicks {
		return
	}
	sample, ok := e.sampleWithBounds(tick, p.clock.GameTime(), p.coordBounds())
	if !ok || !sample.HasPosition {
		return
	}
	p.trooperLastSample[epoch] = tick
	p.pendingEvents = append(p.pendingEvents, Event{
		Type:         EventTrooperSample,
		Tick:         sample.Tick,
		GameTime:     sample.GameTime,
		Entity:       sample.Entity,
		EntitySerial: sample.EntitySerial,
		PlayerSlot:   -1,
		EntitySample: &sample,
	})
}

// isProjectileClass reports whether a class is a thrown or fired ability's
// projectile: the game's own CCitadelProjectile and CCitadelTrackedProjectile,
// and each hero's CProjectile_ classes. Item classes, whose names can mention
// projectiles, are routed as items before this is asked.
func isProjectileClass(name string) bool {
	return name == "CCitadelProjectile" || name == "CCitadelTrackedProjectile" || strings.HasPrefix(name, "CProjectile_")
}

// projectileSampleTicks is the minimum tick gap between samples of one
// projectile: eight samples a second, enough to draw a skillshot's line and
// a grenade's arc.
const projectileSampleTicks = 8

// appendProjectileSample emits a throttled position sample for a projectile in
// flight as a projectile_sample event.
func (p *Parser) appendProjectileSample(tick uint32, e *Entity) {
	epoch := entityEpoch{index: e.index, serial: e.serial}
	if last, ok := p.projectileLastSample[epoch]; ok && tick-last < projectileSampleTicks {
		return
	}
	sample, ok := e.sampleWithBounds(tick, p.clock.GameTime(), p.coordBounds())
	if !ok || !sample.HasPosition {
		return
	}
	p.projectileLastSample[epoch] = tick
	p.pendingEvents = append(p.pendingEvents, Event{
		Type:         EventProjectileSample,
		Tick:         sample.Tick,
		GameTime:     sample.GameTime,
		Entity:       sample.Entity,
		EntitySerial: sample.EntitySerial,
		PlayerSlot:   -1,
		EntitySample: &sample,
	})
}

// entityEpoch identifies one entity incarnation across index reuse.
type entityEpoch struct {
	index  int32
	serial int32
}

// jumpState retains measured values and presence for change detection.
type jumpState struct {
	jumped, hasJumped                               bool
	desiredAirJumpCount, executedAirJumpCount       int32
	consecutiveAirJumps, consecutiveWallJumps       int32
	hasDesiredAirJumpCount, hasExecutedAirJumpCount bool
	hasConsecutiveAirJumps, hasConsecutiveWallJumps bool
	canDashJump, hasCanDashJump                     bool
	inSlideJump, hasInSlideJump                     bool
}

// appendJumpStateEvent emits initial or changed jump state for one incarnation.
func (p *Parser) appendJumpStateEvent(tick uint32, e *Entity) {
	current := jumpState{}
	current.jumped, current.hasJumped = e.keyed(jumpedField).(bool)
	current.desiredAirJumpCount, current.hasDesiredAirJumpCount = asInt32(e.keyed(desiredAirJumpCountField))
	current.executedAirJumpCount, current.hasExecutedAirJumpCount = asInt32(e.keyed(executedAirJumpCountField))
	current.consecutiveAirJumps, current.hasConsecutiveAirJumps = asInt32(e.keyed(consecutiveAirJumpsField))
	current.consecutiveWallJumps, current.hasConsecutiveWallJumps = asInt32(e.keyed(consecutiveWallJumpsField))
	current.canDashJump, current.hasCanDashJump = e.keyed(canDashJumpField).(bool)
	current.inSlideJump, current.hasInSlideJump = e.keyed(inSlideJumpField).(bool)
	if !current.hasJumped && !current.hasDesiredAirJumpCount && !current.hasExecutedAirJumpCount &&
		!current.hasConsecutiveAirJumps && !current.hasConsecutiveWallJumps &&
		!current.hasCanDashJump && !current.hasInSlideJump {
		return
	}

	epoch := entityEpoch{index: e.index, serial: e.serial}
	if p.jumpLastSeen == nil {
		p.jumpLastSeen = make(map[entityEpoch]jumpState)
	}
	prior, seen := p.jumpLastSeen[epoch]
	if seen && prior == current {
		return
	}
	p.jumpLastSeen[epoch] = current

	slot := int32(-1)
	if ownerHandle, ok := asUint32(e.keyed(ownerEntityField)); ok {
		if owner := p.FindEntityByHandle(uint64(ownerHandle)); owner != nil && owner.active {
			if mapped, mappedOK := p.entityPlayerSlots[owner.index]; mappedOK {
				slot = mapped
			}
		}
	}
	p.pendingEvents = append(p.pendingEvents, Event{
		Type: EventJumpState, Tick: normalizedTick(tick), GameTime: p.clock.GameTime(),
		Entity: e.index, PlayerSlot: slot,
		JumpState: &JumpStateEvent{
			Tick: normalizedTick(tick), GameTime: p.clock.GameTime(), ClassName: e.class.name,
			InitialObservation: !seen,
			Jumped:             current.jumped, DesiredAirJumpCount: current.desiredAirJumpCount,
			ExecutedAirJumpCount: current.executedAirJumpCount,
			ConsecutiveAirJumps:  current.consecutiveAirJumps,
			ConsecutiveWallJumps: current.consecutiveWallJumps,
			CanDashJump:          current.canDashJump, InSlideJump: current.inSlideJump,
			HasJumped: current.hasJumped, HasDesiredAirJumpCount: current.hasDesiredAirJumpCount,
			HasExecutedAirJumpCount: current.hasExecutedAirJumpCount,
			HasConsecutiveAirJumps:  current.hasConsecutiveAirJumps,
			HasConsecutiveWallJumps: current.hasConsecutiveWallJumps,
			HasCanDashJump:          current.hasCanDashJump, HasInSlideJump: current.hasInSlideJump,
			ChangedJumped:               seen && (prior.jumped != current.jumped || prior.hasJumped != current.hasJumped),
			ChangedDesiredAirJumpCount:  seen && (prior.desiredAirJumpCount != current.desiredAirJumpCount || prior.hasDesiredAirJumpCount != current.hasDesiredAirJumpCount),
			ChangedExecutedAirJumpCount: seen && (prior.executedAirJumpCount != current.executedAirJumpCount || prior.hasExecutedAirJumpCount != current.hasExecutedAirJumpCount),
			ChangedConsecutiveAirJumps:  seen && (prior.consecutiveAirJumps != current.consecutiveAirJumps || prior.hasConsecutiveAirJumps != current.hasConsecutiveAirJumps),
			ChangedConsecutiveWallJumps: seen && (prior.consecutiveWallJumps != current.consecutiveWallJumps || prior.hasConsecutiveWallJumps != current.hasConsecutiveWallJumps),
			ChangedCanDashJump:          seen && (prior.canDashJump != current.canDashJump || prior.hasCanDashJump != current.hasCanDashJump),
			ChangedInSlideJump:          seen && (prior.inSlideJump != current.inSlideJump || prior.hasInSlideJump != current.hasInSlideJump),
		},
	})
}

// appendAbilityChargeEvent emits a charge-count event when an ability
// entity's m_iRemainingCharges differs from the last value seen for it.
// Dash charges are the primary consumer; any charged ability flows here.
func (p *Parser) appendAbilityChargeEvent(tick uint32, e *Entity) {
	charges, ok := asInt32(e.keyed(remainingChargesField))
	if !ok {
		return
	}
	epoch := entityEpoch{index: e.index, serial: e.serial}
	if p.chargeLastSeen == nil {
		p.chargeLastSeen = make(map[entityEpoch]int32)
	}
	last, seen := p.chargeLastSeen[epoch]
	// Non-charge abilities also send m_iRemainingCharges == 0; treat an ability
	// as charge-based only after its remaining charges have first exceeded 0.
	if !seen && charges <= 0 {
		return
	}
	if seen && last == charges {
		return
	}
	p.chargeLastSeen[epoch] = charges

	slot := int32(-1)
	if handle, ok := asUint32(e.keyed(ownerEntityField)); ok {
		if owner := p.FindEntityByHandle(uint64(handle)); owner != nil && owner.active {
			if mapped, mappedOk := p.entityPlayerSlots[owner.index]; mappedOk {
				slot = mapped
			}
		}
	}
	p.pendingEvents = append(p.pendingEvents, Event{
		Type:       EventAbilityCharges,
		Tick:       normalizedTick(tick),
		GameTime:   p.clock.GameTime(),
		Entity:     e.index,
		PlayerSlot: slot,
		AbilityCharges: &AbilityChargesEvent{
			Tick:             normalizedTick(tick),
			GameTime:         p.clock.GameTime(),
			ClassName:        e.class.name,
			RemainingCharges: charges,
		},
	})
}

// appendAbilityCastEvent emits one event each time an ability or item entity
// starts a new cooldown, which is when its owner used it. Cooldown start is the
// server time of the use. The game also moves the start of a cooldown that is
// already running when an effect shortens it, so a start that is not now is
// not a cast unless the game announces the ability's use in the same tick, and
// neither is a repeat of the same value.
func (p *Parser) appendAbilityCastEvent(tick uint32, e *Entity) {
	start, ok := asFloat32(e.keyed(cooldownStartField))
	if !ok || start <= 0 {
		return
	}
	epoch := entityEpoch{index: e.index, serial: e.serial}
	if last, seen := p.castLastSeen[epoch]; seen && last == start {
		return
	}
	p.castLastSeen[epoch] = start
	now := p.clock.GameTime()
	isNow := p.cooldownStartIsNow(start)

	cast := &AbilityCastEvent{
		Tick:          normalizedTick(tick),
		GameTime:      now,
		ClassName:     e.class.name,
		CooldownStart: start,
		OwnerEntity:   -1,
	}
	cast.CooldownEnd, _ = asFloat32(e.keyed(cooldownEndField))
	cast.CastCompletedTime, _ = asFloat32(e.keyed(castCompletedTimeField))
	cast.AbilitySlot, cast.HasAbilitySlot = asUint32(e.keyed(abilitySlotField))
	cast.SubclassID, cast.HasSubclassID = asUint32(e.keyed(subclassIDField))
	slot := int32(-1)
	if handle, ok := asUint32(e.keyed(ownerEntityField)); ok {
		if owner := p.FindEntityByHandle(uint64(handle)); owner != nil && owner.active {
			cast.OwnerEntity = owner.index
			if mapped, mappedOk := p.entityPlayerSlots[owner.index]; mappedOk {
				slot = mapped
			}
		}
	}
	event := Event{
		Type:        EventAbilityCast,
		Tick:        cast.Tick,
		GameTime:    cast.GameTime,
		Entity:      e.index,
		PlayerSlot:  slot,
		AbilityCast: cast,
	}
	if !isNow {
		p.holdMovedCast(event)
		return
	}
	p.pendingEvents = append(p.pendingEvents, event)
}

// castStartTolerance is how far, in seconds, a cooldown's start may stand from
// the server tick that reports it and still be a use. An update follows its
// use within a few ticks, and shortening a running cooldown moves its start by
// more.
const castStartTolerance = 0.1

// cooldownStartIsNow reports whether a cooldown start falls within
// castStartTolerance of the latest observed server tick. The game keeps
// cooldowns in simulation time, which stops while the match is paused and the
// server's ticks go on. Without an observed network tick it accepts the value.
func (p *Parser) cooldownStartIsNow(start float32) bool {
	now, known := p.simulationTime()
	return !known || math.Abs(now-float64(start)) <= castStartTolerance
}

// simulationTime returns the time of the latest observed server tick on the
// clock cooldowns run on, or false without one.
func (p *Parser) simulationTime() (float64, bool) {
	serverTick, _, known := p.clock.ServerTick()
	if !known || !p.clock.TickIntervalKnown() {
		return 0, false
	}
	return (float64(serverTick) - float64(p.pausedTicks())) * p.clock.TickInterval(), true
}

// pausedTicks returns how many server ticks the match has spent paused, or
// zero before the game rules exist.
func (p *Parser) pausedTicks() uint32 {
	// A full update replaces the rules, so look for them again once they go.
	rules := p.FindEntity(p.rulesIndex)
	if rules == nil || !rules.active || rules.class == nil || rules.class.name != "CCitadelGameRulesProxy" {
		if rules = p.GameRules(); rules == nil {
			return 0
		}
		p.rulesIndex = rules.index
	}
	paused, _ := rules.UInt32("m_pGameRules.m_nTotalPausedTicks")
	return paused
}

// updateEntityPlayerSlot maps an entity index to a player slot when the entity carries slot fields.
func (p *Parser) updateEntityPlayerSlot(e *Entity) {
	for _, k := range playerIDFields {
		slot, ok := asInt32(e.keyed(k))
		if ok && slot >= 0 {
			p.entityPlayerSlots[e.index] = slot
			return
		}
	}
	slot, ok := asInt32(e.keyed(lobbyPlayerSlotField))
	if !ok || slot < 0 {
		return
	}
	for _, k := range heroPawnFields {
		handle, ok := asUint32(e.keyed(k))
		if !ok {
			continue
		}
		if pawn := p.FindEntityByHandle(uint64(handle)); pawn != nil && pawn.active {
			p.entityPlayerSlots[pawn.index] = slot
			return
		}
	}
}

// isLikelyHeroClass reports whether a class name looks like a hero pawn.
func isLikelyHeroClass(name string) bool {
	return strings.Contains(name, "CitadelPlayerPawn") || strings.Contains(name, "Hero")
}

// WorldEntitySnapshot advances the parser through tick and samples every
// active entity once. A request older than the parser position is refused.
// It includes ability, projectile, and other ephemeral entities still active
// at the boundary; entities deleted before the boundary are absent. It
// consumes the parser and does not retain event records.
func (p *Parser) WorldEntitySnapshot(tick uint32) ([]EntitySample, error) {
	if tick == PreGameTick {
		return nil, errInvalidWorldSnapshotTick
	}
	if p.clock.Tick() > tick {
		return nil, errWorldSnapshotPastTick
	}
	savedPending := p.pending
	savedPendingSamples := p.pendingSamples
	savedPendingEvents := p.pendingEvents
	savedPendingModifiers := p.pendingModifiers
	p.pending, p.pendingSamples, p.pendingEvents, p.pendingModifiers = nil, nil, nil, nil
	p.worldSnapshotMode = true
	defer func() {
		p.worldSnapshotMode = false
		p.pending = savedPending
		p.pendingSamples = savedPendingSamples
		p.pendingEvents = savedPendingEvents
		p.pendingModifiers = savedPendingModifiers
	}()

	reached := p.clock.Tick() == tick
	for {
		previousTick := p.clock.Tick()
		command, err := p.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if command.Tick != PreGameTick && command.Tick > tick {
			p.lookahead = command
			p.clock.setTick(previousTick)
			break
		}
		if command.Tick == tick {
			reached = true
		}
		if err := p.queueCommandMessages(command); err != nil {
			return nil, err
		}
		for _, message := range p.pending {
			if message.err != nil {
				return nil, message.err
			}
		}
		p.pending, p.pendingSamples, p.pendingEvents, p.pendingModifiers = nil, nil, nil, nil
	}

	if !reached {
		return nil, &WorldSnapshotError{RequestedTick: tick, FinalTick: p.clock.Tick()}
	}
	return p.activeWorldEntitySamples(tick)
}

// activeWorldEntitySamples samples every active entity at a tick, sorted by entity.
func (p *Parser) activeWorldEntitySamples(tick uint32) ([]EntitySample, error) {
	activeCount := 0
	for _, entity := range p.entities {
		if entity != nil && entity.active && entity.class != nil {
			activeCount++
		}
	}
	out := make([]EntitySample, 0, activeCount)
	for _, entity := range p.entities {
		if entity == nil || !entity.active || entity.class == nil {
			continue
		}
		sample, _ := entity.sampleWithBounds(tick, float64(tick)*p.clock.TickInterval(), p.coordBounds())
		p.applyControllerHealth(entity, &sample)
		if err := validateWorldEntitySample(sample); err != nil {
			return nil, err
		}
		if slot, ok := p.entityPlayerSlots[sample.Entity]; ok {
			sample.PlayerSlot = slot
		}
		out = append(out, sample)
	}
	slices.SortFunc(out, func(a, b EntitySample) int {
		if a.Entity != b.Entity {
			if a.Entity < b.Entity {
				return -1
			}
			return 1
		}
		if a.EntitySerial != b.EntitySerial {
			if a.EntitySerial < b.EntitySerial {
				return -1
			}
			return 1
		}
		if a.ClassID < b.ClassID {
			return -1
		}
		if a.ClassID > b.ClassID {
			return 1
		}
		return 0
	})
	return out, nil
}

// validateWorldEntitySample rejects samples carrying non-finite values.
func validateWorldEntitySample(sample EntitySample) error {
	values := []struct {
		name  string
		value float64
	}{
		{"game_time", sample.GameTime},
		{"health", float64(sample.Health)},
		{"max_health", float64(sample.MaxHealth)},
		{"shield", float64(sample.Shield)},
		{"max_shield", float64(sample.MaxShield)},
		{"position_x", float64(sample.PositionX)},
		{"position_y", float64(sample.PositionY)},
		{"position_z", float64(sample.PositionZ)},
		{"camera_pitch", float64(sample.CameraAngles[0])},
		{"camera_yaw", float64(sample.CameraAngles[1])},
		{"camera_roll", float64(sample.CameraAngles[2])},
		{"facing_x", float64(sample.FacingX)},
		{"facing_y", float64(sample.FacingY)},
		{"facing_z", float64(sample.FacingZ)},
		{"velocity_x", float64(sample.VelocityX)},
		{"velocity_y", float64(sample.VelocityY)},
		{"velocity_z", float64(sample.VelocityZ)},
	}
	for _, value := range values {
		if math.IsNaN(value.value) || math.IsInf(value.value, 0) {
			return &WorldEntitySampleError{EntityID: sample.Entity, EntitySerial: sample.EntitySerial, Field: value.name}
		}
	}
	return nil
}

// SetEventMode configures unified event consumption without retaining duplicate
// samples or modifier transitions.
func (p *Parser) SetEventMode(enabled bool) { p.eventOnly = enabled }

// ReleasePendingQueues releases decoded queues while preserving entity delta state.
func (p *Parser) ReleasePendingQueues() {
	p.pending, p.pendingSamples, p.pendingEvents, p.pendingModifiers = nil, nil, nil, nil
}
