package analysis

import (
	"errors"
	"io"
	"math"
	"slices"

	"github.com/paralin/s2replay"
	"github.com/paralin/s2replay/protocol"
)

// timelineStep is the game time between timeline samples, in seconds.
const timelineStep = 0.5

// objectScanSamples is how many samples pass between scans of the entity table
// for map objects that appeared since the last scan.
const objectScanSamples = 20

// clockDriftSeconds is how far the match clock may drift from the samples
// before the timeline records a new clock entry.
const clockDriftSeconds = 0.25

// objectPathUnits is how far an object moves before its path records it.
const objectPathUnits = 100

// maxEntities is the size of the entity table the object scan walks.
const maxEntities = 8192

// entityTeamOffset converts the post-match record's team numbers, which start
// at 0, to the entities' team numbers, which start at 2.
const entityTeamOffset = 2

// steamID64Base converts a 64-bit Steam ID to its account ID.
const steamID64Base = 76561197960265728

// timelineObjectKinds maps the entity classes of tracked map objects to their
// kind.
var timelineObjectKinds = map[string]TimelineObjectKind{
	"CNPC_TrooperBoss":              TimelineObjectKind_TIMELINE_OBJECT_KIND_GUARDIAN,
	"CNPC_Boss_Tier2":               TimelineObjectKind_TIMELINE_OBJECT_KIND_WALKER,
	"CNPC_BarrackBoss":              TimelineObjectKind_TIMELINE_OBJECT_KIND_BASE_GUARDIAN,
	"CCitadel_Destroyable_Building": TimelineObjectKind_TIMELINE_OBJECT_KIND_SHRINE,
	"CNPC_Boss_Tier3":               TimelineObjectKind_TIMELINE_OBJECT_KIND_PATRON,
	"CNPC_MidBoss":                  TimelineObjectKind_TIMELINE_OBJECT_KIND_MID_BOSS,
	"CNPC_Neutral_SinnersSacrifice": TimelineObjectKind_TIMELINE_OBJECT_KIND_SINNERS_SACRIFICE,
	"CCitadelItemPickupIdol":        TimelineObjectKind_TIMELINE_OBJECT_KIND_URN,
	"CCitadelIdolReturnTrigger":     TimelineObjectKind_TIMELINE_OBJECT_KIND_URN_RETURN,
}

// timelineObjectiveKinds maps the parser's objective event kinds to the
// timeline's; other kinds, such as boss damage, which object health already
// records, are left out.
var timelineObjectiveKinds = map[string]TimelineObjectiveKind{
	"boss_killed":      TimelineObjectiveKind_TIMELINE_OBJECTIVE_KIND_BOSS_KILLED,
	"mid_boss_spawned": TimelineObjectiveKind_TIMELINE_OBJECTIVE_KIND_MID_BOSS_SPAWNED,
	"rejuv_status":     TimelineObjectiveKind_TIMELINE_OBJECTIVE_KIND_REJUVENATOR,
}

// damageTarget is the column a hero's damage to a non-hero counts toward.
type damageTarget int

const (
	// targetNone is damage the timeline does not count.
	targetNone damageTarget = iota
	// targetFarm is damage to troopers and neutral camps.
	targetFarm
	// targetObjective is damage to Guardians, Walkers, Base Guardians, Shrines
	// and the Patron.
	targetObjective
	// targetMidBoss is damage to the Mid-Boss.
	targetMidBoss
	// targetTrooperTaken is damage troopers dealt to the hero, the one column
	// counted on the victim's side.
	targetTrooperTaken
	// targetNeutral is damage to neutral camps, counted in targetFarm as well.
	targetNeutral
	// targetTrooperKill and targetNeutralKill count kills instead of damage.
	targetTrooperKill
	targetNeutralKill
)

// trooperClass and neutralClass are the game's target types of a lane
// trooper and a neutral camp creature, as damageTargetOf lists them.
const (
	trooperClass = 4
	neutralClass = 6
)

// damageTargetOf returns the column for a damage event's victim class. The
// values are the game's own target types, measured against entity classes: 4
// troopers, 5 Guardians, 6 neutral camps (inferred), 8 the Mid-Boss, 28
// Shrines, 29 Walkers, 30 Base Guardians and 31 the Patron. Other classes,
// such as 25 for soul orbs, are not counted.
func damageTargetOf(victimClass uint32) damageTarget {
	switch victimClass {
	case trooperClass, neutralClass:
		return targetFarm
	case 5, 28, 29, 30, 31:
		return targetObjective
	case 8:
		return targetMidBoss
	}
	return targetNone
}

// TimelineOptions selects what reading a timeline records beyond the half
// second columns, and whether it shows the timeline while it reads.
type TimelineOptions struct {
	// TrackStepSeconds is the game time between samples of each hero's track,
	// or 0 to record no tracks.
	TrackStepSeconds float64
	// SpanSeconds is the game time between calls of Span; 0 makes no calls.
	SpanSeconds float64
	// Span is called with the timeline so far each time another SpanSeconds of
	// the replay has been read, and may be nil. The timeline holds every record
	// and sample through the span's end. It changes when Span returns, so Span
	// copies what it keeps and writes nothing. An error ends the reading.
	Span func(tl *MatchTimeline) error
}

// BuildMatchTimeline reads a replay from the parser's current position to its
// end and reduces it to a timeline.
func BuildMatchTimeline(p *s2replay.Parser) (*MatchTimeline, error) {
	return ReadMatchTimeline(p, TimelineOptions{})
}

// ReadMatchTimeline reads a replay from the parser's current position to its
// end and reduces it to a timeline, as the options select. The last span may
// be shorter than the rest and is not passed to Span.
func ReadMatchTimeline(p *s2replay.Parser, opts TimelineOptions) (*MatchTimeline, error) {
	// Read the replay, showing the timeline at each span's end.
	b := newTimelineBuilder(p, opts)
	spans := 0
	for {
		ev, err := p.NextEvent()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		b.accept(ev)
		for opts.Span != nil && opts.SpanSeconds > 0 && float64(spans+1)*opts.SpanSeconds < ev.GameTime {
			spans++
			if err := opts.Span(b.publish()); err != nil {
				return nil, err
			}
		}
	}
	return b.finish(), nil
}

// newTimelineBuilder starts an empty timeline of the parser's replay.
func newTimelineBuilder(p *s2replay.Parser, opts TimelineOptions) *timelineBuilder {
	return &timelineBuilder{
		parser:  p,
		out:     &MatchTimeline{StepSeconds: timelineStep, TrackStepSeconds: max(opts.TrackStepSeconds, 0)},
		byCtrl:  make(map[int32]*timelinePlayer),
		byPawn:  make(map[int32]*timelinePlayer),
		objects: make(map[int32]*timelineObject),
		wounded: make(map[int32]woundedFarm),
		rules:   -1,
	}
}

// timelineBuilder accumulates a timeline from a replay's events.
type timelineBuilder struct {
	// parser is the replay, read for map object samples.
	parser *s2replay.Parser
	// out is the timeline under construction; its player list is filled at
	// the end.
	out *MatchTimeline
	// players lists every controller seen, in order of first appearance.
	players []*timelinePlayer
	// byCtrl and byPawn find a player by controller and hero entity.
	byCtrl, byPawn map[int32]*timelinePlayer
	// objects holds the tracked map objects still alive, by entity.
	objects map[int32]*timelineObject
	// allObjects lists every tracked map object, in order of first sighting.
	allObjects []*timelineObject
	// samples is the number of samples taken, and trackSamples the number of
	// track samples.
	samples      int
	trackSamples int
	// rules is the game rules entity, or -1 until a scan finds it.
	rules int32
	// hits, casts and purchases hold events by player until the player list
	// is final.
	hits  []timelineHit
	casts []timelineCast
	// abilityCasts hold every ability use until the player list is final.
	abilityCasts []timelineAbilityCast
	purchases    []timelinePurchase
	// melees and parries hold the melee attacks and parries until the player
	// list is final; fighting watches each hero's melee and parry ability
	// entities, read once a tick, and fightTick is the tick last read.
	melees  []timelineMelee
	parries []timelineParry
	stuns   []timelineStun
	// projectiles holds the projectiles until the player list is final, and
	// flying finds each one in flight by its entity incarnation.
	projectiles []timelineProjectile
	flying      map[[2]int32]*TimelineProjectile
	// incomes, dashes, levels and stamina hold the soul changes, dashes, trained
	// abilities and stamina changes until the player list is final.
	incomes []timelineIncome
	dashes  []timelineDash
	levels  []timelineLevel
	stamina []timelineStamina
	// wounded holds who last damaged each trooper and camp creature that still
	// lives, by its entity.
	wounded   map[int32]woundedFarm
	fighting  []*fightWatch
	fightTick uint32
	// published counts the events of each kind, and the objects, that out
	// already lists for the players it names.
	published timelinePublished
}

// timelinePublished counts the records already resolved into the output.
type timelinePublished struct {
	hits, casts, abilityCasts, purchases, objects, melees, parries, stuns, projectiles, incomes, dashes, levels, stamina int
}

// timelinePlayer is a controller and its hero's latest state.
type timelinePlayer struct {
	// row is the player's output record.
	row *TimelinePlayer
	// controller is the controller entity.
	controller int32
	// netWorth is the controller's latest net worth, and stats its latest
	// scoreboard.
	netWorth int32
	stats    s2replay.ControllerSample
	// frame is the hero's latest state; seen is false until the hero appears.
	frame timelineFrame
	seen  bool
	// index is the player's index in the output, assigned at the end.
	index uint32
	// stun is the hero's stun span while it lasts, nil when not stunned.
	stun *TimelineStun
	// watch is what the entities of the hero last showed.
	watch heroWatch
}

// timelineFrame is one hero's state.
type timelineFrame struct {
	x, y, z, health, maxHealth, yaw, speed float32
	// cameraYaw and cameraPitch are the camera's angles.
	cameraYaw, cameraPitch float32
	alive                  bool
}

// timelineHit, timelineCast and timelinePurchase are events waiting for their
// players' output indexes.
type timelineHit struct {
	attacker, victim *timelinePlayer
	hit              *TimelineHit
}

type timelineCast struct {
	player *timelinePlayer
	cast   *TimelineCast
}

type timelineAbilityCast struct {
	player *timelinePlayer
	cast   *TimelineAbilityCast
}

type timelinePurchase struct {
	player   *timelinePlayer
	purchase *TimelinePurchase
}

type timelineMelee struct {
	player *timelinePlayer
	melee  *TimelineMelee
}

type timelineParry struct {
	player *timelinePlayer
	parry  *TimelineParry
}

type timelineStun struct {
	player *timelinePlayer
	stun   *TimelineStun
}

type timelineProjectile struct {
	player     *timelinePlayer
	projectile *TimelineProjectile
}

// fightWatch is one hero's melee or parry ability entity. The replay shows
// each melee attack as a new attack time on the melee entity, with the
// attack's kind beside it, and each won parry as a success end time after the
// parry's own start; the melee hit messages go only to the attacker's client
// and are not in the replay.
type fightWatch struct {
	entity int32
	player *timelinePlayer
	// triggered is the melee entity's last attack time, on the server clock.
	triggered float32
	// open is the parry still within parryWindow of its start, with its start
	// on the server clock and the game time its window closes; nil when none.
	open       *TimelineParry
	openStart  float32
	openClosed float64
}

// stateMask is the hero's first word of enabled modifier states, and
// stunnedState its MODIFIER_STATE_STUNNED bit.
const (
	stateMask    = "m_pModifierProp.m_bvEnabledStateMask.0000"
	stunnedState = 1 << 20
)

// The melee and parry ability classes every hero has, and how long after a
// parry starts a success still counts for it: the game's parry window is
// under a second.
const (
	meleeClass  = "CCitadel_Ability_HoldMelee"
	parryClass  = "CCitadel_Ability_MeleeParry"
	parryWindow = 1.5
)

// timelineObject is a tracked map object and the entity serial that
// identifies its incarnation.
type timelineObject struct {
	row    *TimelineObject
	entity int32
	serial int32
}

// accept folds one event into the timeline, then samples up to its time.
func (b *timelineBuilder) accept(ev s2replay.Event) {
	// Take the track samples due before the event, from the state at them.
	t := ev.GameTime
	b.out.DurationSeconds = max(b.out.DurationSeconds, t)
	if step := b.out.TrackStepSeconds; step > 0 {
		for float64(b.trackSamples)*step < t {
			b.trackSamples++
			b.fillTracks()
		}
	}

	// Read the watched melee and parry entities once a tick.
	if ev.Tick != b.fightTick {
		b.fightTick = ev.Tick
		b.readFighting(t)
		b.readStuns(t)
	}

	// Fold the event into the timeline.
	switch ev.Type {
	case s2replay.EventControllerSample:
		b.acceptController(ev)
	case s2replay.EventEntitySample:
		b.acceptPawn(t, ev.EntitySample)
	case s2replay.EventDamage:
		b.acceptDamage(t, ev.Tick, ev.Damage)
	case s2replay.EventImportantAbilityUsed:
		// Attribute the cast to the hero whose handle it carries.
		u := ev.ImportantAbilityUsed
		if pl := b.byPawn[int32(u.Caster&0x3fff)]; pl != nil {
			b.casts = append(b.casts, timelineCast{pl, &TimelineCast{Seconds: t, Ability: u.AbilityName}})
		}
	case s2replay.EventAbilityCast:
		b.acceptAbilityCast(t, ev.Entity, ev.AbilityCast)
	case s2replay.EventTrooperSample:
		b.acceptTrooper(t, ev.EntitySample)
	case s2replay.EventProjectileSample:
		b.acceptProjectile(t, ev.EntitySample)
	case s2replay.EventPurchase:
		b.acceptPurchase(t, ev.Purchase)
	case s2replay.EventCurrency:
		b.acceptCurrency(t, ev.Currency)
	case s2replay.EventObjective:
		o := ev.Objective
		if kind, ok := timelineObjectiveKinds[o.Kind]; ok {
			event := &TimelineObjective{Seconds: t, Kind: kind, Team: o.ObjectiveTeam, Detail: o.ObjectiveID}
			if kind == TimelineObjectiveKind_TIMELINE_OBJECTIVE_KIND_REJUVENATOR {
				event.HolderTeam = o.EntityType
			}
			b.out.Objectives = append(b.out.Objectives, event)
		}
	case s2replay.EventPostMatch:
		// The post-match record numbers teams from 0, entities from 2.
		if ev.PostMatch != nil {
			b.out.WinningTeam = ev.PostMatch.WinningTeam + entityTeamOffset
		}
	}

	// Take the samples due at the event's time.
	for float64(b.samples)*timelineStep <= t {
		b.sample()
	}
}

// fillTracks appends each seen hero's latest state to its track until the
// track reaches the track sample count.
func (b *timelineBuilder) fillTracks() {
	for _, pl := range b.players {
		// A hero not yet seen is backfilled when it appears.
		if !pl.seen {
			continue
		}
		if pl.row.Track == nil {
			pl.row.Track = &TimelineTrack{}
		}
		b.countShots(pl)
		for tr, f := pl.row.Track, &pl.frame; len(tr.X) < b.trackSamples; {
			tr.Shots = append(tr.Shots, pl.watch.trackShots)
			pl.watch.trackShots = 0
			tr.X, tr.Y, tr.Z = append(tr.X, f.x), append(tr.Y, f.y), append(tr.Z, f.z)
			tr.Yaw, tr.Pitch = append(tr.Yaw, f.cameraYaw), append(tr.Pitch, f.cameraPitch)
		}
	}
}

// player returns the player for a controller, adding one on first sight.
func (b *timelineBuilder) player(controller int32) *timelinePlayer {
	pl := b.byCtrl[controller]
	if pl == nil {
		pl = &timelinePlayer{row: &TimelinePlayer{Slot: -1}, controller: controller}
		b.byCtrl[controller] = pl
		b.players = append(b.players, pl)
	}
	return pl
}

// acceptController records a controller's identity and net worth.
func (b *timelineBuilder) acceptController(ev s2replay.Event) {
	c := ev.ControllerSample
	pl := b.player(c.Entity)
	if c.SteamID != 0 {
		pl.row.AccountId = uint32(c.SteamID - steamID64Base)
	}
	if c.PlayerName != "" {
		pl.row.Name = c.PlayerName
	}
	if ev.PlayerSlot >= 0 {
		pl.row.Slot = ev.PlayerSlot
	}
	pl.netWorth = c.NetWorth
	pl.stats = *c
}

// quietAbilityClasses lists the exact class names of the movement and melee
// every hero has, and of one hero's bench swing. Ability casts leave them out.
// A hero's own dash or jump has a class of its own and counts. Keep QUIET_CLASSES in analysis/timeline/watch.blood matching this list.
var quietAbilityClasses = []string{
	"CCitadel_Ability_Dash",
	"CCitadel_Ability_Jump",
	"CCitadel_Ability_Slide",
	"CCitadel_Ability_Melee_Base",
	"CCitadel_Ability_MeleeParry",
	"CCitadel_Ability_HoldMelee",
	"CCitadel_Ability_ZipLine",
	"CCitadel_Ability_ZipLine_Boost",
	"CCitadel_Ability_Mantle",
	"CCitadel_Ability_Sprint",
	"CCitadel_Ability_ClimbRope",
	"CCitadel_Ability_Climb_Rope",
	"CCitadel_Ability_Baba_BenchMelee",
}

// isQuietAbilityClass reports whether className is a shared movement or melee
// ability that ability casts and movement checks skip.
func isQuietAbilityClass(className string) bool {
	return slices.Contains(quietAbilityClasses, className)
}

// acceptAbilityCast records an ability or item use by the hero that owns it,
// and starts watching a hero's melee and parry entities.
func (b *timelineBuilder) acceptAbilityCast(t float64, entity int32, c *s2replay.AbilityCastEvent) {
	pl := b.byPawn[c.OwnerEntity]
	if pl == nil {
		return
	}
	b.acceptFighting(t, entity, pl, c)
	if isQuietAbilityClass(c.ClassName) {
		return
	}
	cast := &TimelineAbilityCast{Seconds: t, ClassName: c.ClassName, AbilityId: c.SubclassID}
	// Select between normal cooldown and charge recharge, converting unpaused
	// game time to match time.
	gameTimeS := float64(c.CooldownStart)
	var hasCharges bool
	var charges int32
	var rechargeStart, rechargeEnd float32
	if b.parser != nil {
		if gt, ok := b.parser.UnpausedGameTime(); ok {
			gameTimeS = gt
		}
		if e := b.parser.FindEntity(entity); e != nil {
			hasCharges = b.parser.AbilityHasCharges(e)
			charges, _ = e.Int32("m_iRemainingCharges")
			rechargeStart, _ = e.Float32("m_flChargeRechargeStart")
			rechargeEnd, _ = e.Float32("m_flChargeRechargeEnd")
		}
	}
	if _, _, matchEnd, ok := s2replay.AbilityCooldownEndMatchTime(
		t, gameTimeS, hasCharges, charges, c.CooldownStart, c.CooldownEnd, rechargeStart, rechargeEnd,
	); ok {
		cast.CooldownEnd = matchEnd
	}
	b.abilityCasts = append(b.abilityCasts, timelineAbilityCast{pl, cast})
}

// acceptFighting watches a hero's melee entity from its first use, and opens
// a parry record for each parry use, whose result readFighting reads.
func (b *timelineBuilder) acceptFighting(t float64, entity int32, pl *timelinePlayer, c *s2replay.AbilityCastEvent) {
	// Only the melee and parry abilities.
	if c.ClassName != meleeClass && c.ClassName != parryClass {
		return
	}
	i := slices.IndexFunc(b.fighting, func(w *fightWatch) bool { return w.entity == entity })
	if i < 0 {
		i = len(b.fighting)
		b.fighting = append(b.fighting, &fightWatch{entity: entity, player: pl})
	}
	w := b.fighting[i]

	// The melee entity names the hero's melee hits; a parry opens its record.
	if c.ClassName == meleeClass {
		pl.row.MeleeAbilityId = c.SubclassID
		b.readFighting(t)
		return
	}
	w.open = &TimelineParry{Seconds: t}
	w.openStart, w.openClosed = c.CooldownStart, t+parryWindow
	b.parries = append(b.parries, timelineParry{pl, w.open})
}

// readFighting records each melee attack started since the last read, and
// settles each open parry: won once the parry entity's success end passes
// the parry's start, lost once its window closes.
func (b *timelineBuilder) readFighting(t float64) {
	for _, w := range b.fighting {
		e := b.parser.FindEntity(w.entity)
		if e == nil {
			continue
		}

		// A new attack time is a new melee attack, of the kind it shows.
		if at, ok := e.Float32("m_flAttackTriggeredTime"); ok && at > w.triggered {
			w.triggered = at
			kind, _ := e.UInt32("m_eCurrentAttackType")
			b.melees = append(b.melees, timelineMelee{w.player, &TimelineMelee{Seconds: t, Kind: TimelineMeleeKind(kind)}})
		}

		// A parry's success shows as a success end after its start.
		if w.open == nil {
			continue
		}
		if end, ok := e.Float32("m_flParrySuccessEndTime"); ok && end > w.openStart {
			w.open.Parried = true
			w.open = nil
		} else if t > w.openClosed {
			w.open = nil
		}
	}
}

// readStuns opens a stun span when a hero's stunned state turns on, and
// closes it when the state turns off.
func (b *timelineBuilder) readStuns(t float64) {
	for _, pl := range b.players {
		e := b.parser.FindEntity(pl.watch.pawn)
		if pl.watch.pawn == 0 || e == nil {
			continue
		}
		mask, _ := e.UInt32(stateMask)
		switch stunned := mask&stunnedState != 0; {
		case stunned && pl.stun == nil:
			pl.stun = &TimelineStun{Seconds: t, EndSeconds: t}
			b.stuns = append(b.stuns, timelineStun{pl, pl.stun})
		case stunned:
			pl.stun.EndSeconds = t
		case pl.stun != nil:
			pl.stun.EndSeconds = t
			pl.stun = nil
		}
	}
}

// acceptProjectile records a projectile's position, opening its record on
// first sight when a hero's pawn owns it; a projectile no hero owns, such as
// a trooper's, is left out.
func (b *timelineBuilder) acceptProjectile(t float64, s *s2replay.EntitySample) {
	// The projectile's record, opened on first sight.
	if s == nil || !s.HasPosition {
		return
	}
	key := [2]int32{s.Entity, s.EntitySerial}
	p := b.flying[key]
	if p == nil {
		pl := b.byPawn[s.OwnerEntity]
		if !s.HasOwnerEntity || pl == nil {
			return
		}
		if b.flying == nil {
			b.flying = make(map[[2]int32]*TimelineProjectile)
		}
		p = &TimelineProjectile{ClassName: s.ClassName}
		b.flying[key] = p
		b.projectiles = append(b.projectiles, timelineProjectile{pl, p})
	}

	// Its place now.
	p.Seconds = append(p.Seconds, t)
	p.X, p.Y, p.Z = append(p.X, s.PositionX), append(p.Y, s.PositionY), append(p.Z, s.PositionZ)
}

// acceptTrooper records a lane trooper's position.
func (b *timelineBuilder) acceptTrooper(t float64, s *s2replay.EntitySample) {
	if s == nil || !s.HasPosition {
		return
	}
	b.out.Troopers = append(b.out.Troopers, &TimelineTrooper{
		Seconds: t, Entity: uint32(s.Entity), Serial: s.EntitySerial, Team: s.Team, X: s.PositionX, Y: s.PositionY,
	})
}

// acceptPurchase records an item bought or sold. Each trade arrives twice,
// as an abilities change and as a purchase notification, so only the
// abilities change counts; its other kinds, such as an ability upgrade, are
// not trades. Both messages name the buyer by engine player slot, the
// controller's entity index minus one, not by lobby slot.
func (b *timelineBuilder) acceptPurchase(t float64, pu *s2replay.PurchaseEvent) {
	sell := pu.Change == protocol.CCitadelUserMsg_AbilitiesChanged_ESold.String()
	if pu.Source != "abilities_changed" || (!sell && pu.Change != protocol.CCitadelUserMsg_AbilitiesChanged_EPurchased.String()) {
		return
	}
	if pl := b.byCtrl[pu.PlayerSlot+1]; pl != nil && pu.PlayerSlot >= 0 {
		b.purchases = append(b.purchases, timelinePurchase{pl, &TimelinePurchase{Seconds: t, ItemId: pu.AbilityID, Sell: sell}})
	}
}

// acceptPawn records a hero's latest state.
func (b *timelineBuilder) acceptPawn(t float64, s *s2replay.EntitySample) {
	// Find the hero's player.
	if s.ClassName != "CCitadelPlayerPawn" || !s.HasOwnerEntity {
		return
	}
	pl := b.player(s.OwnerEntity)
	b.byPawn[s.Entity] = pl
	pl.watch.pawn = s.Entity
	if pl.watch.staminaChanged(s) {
		now, clocked := b.serverNow()
		b.acceptStamina(pl, t, now, clocked)
	}
	if s.HasHeroID && s.HeroID != 0 {
		pl.row.HeroId = s.HeroID
	}
	if s.HasTeam && s.Team != 0 {
		pl.row.Team = s.Team
	}

	// Update the fields the sample carries.
	f := &pl.frame
	pl.seen = true
	if s.HasPosition {
		f.x, f.y, f.z = s.PositionX, s.PositionY, s.PositionZ
	}
	if s.HasHealth {
		f.health, f.maxHealth = s.Health, s.MaxHealth
	}
	f.alive = (!s.HasLifeState || s.LifeState == 0) && !(s.HasHealth && s.MaxHealth > 0 && s.Health <= 0)
	if !f.alive {
		f.health = 0
	}
	if s.HasFacing {
		f.yaw = s.FacingY
	} else if s.HasCameraAngles[1] {
		f.yaw = s.CameraAngles[1]
	}
	if s.HasCameraAngles[0] && s.HasCameraAngles[1] {
		f.cameraPitch, f.cameraYaw = s.CameraAngles[0], s.CameraAngles[1]
	} else if s.HasFacing {
		f.cameraPitch, f.cameraYaw = s.FacingX, s.FacingY
	}
	if s.HasVelocity {
		f.speed = float32(math.Hypot(float64(s.VelocityX), float64(s.VelocityY)))
	}
}

// acceptDamage records hero to hero damage between enemies and a hero's
// damage to farm and objectives.
func (b *timelineBuilder) acceptDamage(t float64, tick uint32, d *s2replay.DamageEvent) {
	attacker, victim := b.byPawn[d.Attacker], b.byPawn[d.Victim]
	if d.VictimClass == trooperClass || d.VictimClass == neutralClass {
		b.wounded[d.Victim] = woundedFarm{attacker, d.VictimClass == neutralClass}
	}
	switch {
	case attacker == nil:
		if victim != nil && d.AttackerClass == trooperClass {
			victim.addDamage(targetTrooperTaken, t, d.HealthLost+int32(d.DamageAbsorbed))
		}
	case victim != nil:
		if attacker.row.GetTeam() != victim.row.GetTeam() {
			b.hits = append(b.hits, timelineHit{attacker, victim, &TimelineHit{
				Seconds: t, Amount: d.HealthLost + int32(d.DamageAbsorbed), AbilityId: d.AbilityID,
				CritDamage: d.CritDamage, HitGroup: d.HitgroupID, Gun: attacker.firedGun(d), DamageType: d.CitadelDamageType,
				Absorbed: int32(d.DamageAbsorbed),
			}})
			b.acceptBullet(attacker, tick, d)
		}
	default:
		b.acceptBullet(attacker, tick, d)
		attacker.addDamage(damageTargetOf(d.VictimClass), t, d.Damage)
		if d.VictimClass == neutralClass {
			attacker.addDamage(targetNeutral, t, d.Damage)
		}
	}
}

// addDamage adds an amount at game time t to the player's damage column for a
// target, and ignores a target without a column.
func (pl *timelinePlayer) addDamage(target damageTarget, t float64, amount int32) {
	column := pl.damage(target)
	if column == nil {
		return
	}
	k := int(t / timelineStep)
	for len(*column) <= k {
		*column = append(*column, 0)
	}
	(*column)[k] += amount
}

// damage returns the player's damage column for a target, or nil.
func (pl *timelinePlayer) damage(target damageTarget) *[]int32 {
	switch target {
	case targetFarm:
		return &pl.row.FarmDamage
	case targetObjective:
		return &pl.row.ObjectiveDamage
	case targetMidBoss:
		return &pl.row.MidBossDamage
	case targetTrooperTaken:
		return &pl.row.TrooperDamageTaken
	case targetNeutral:
		return &pl.row.NeutralDamage
	case targetTrooperKill:
		return &pl.row.TrooperKills
	case targetNeutralKill:
		return &pl.row.NeutralKills
	}
	return nil
}

// sample takes the next sample of every hero and map object.
func (b *timelineBuilder) sample() {
	k := b.samples
	b.samples++
	b.sampleObjects(k)
	b.countFarmKills(float64(k) * timelineStep)
	b.readHeroes(k, float64(k)*timelineStep)
	for _, pl := range b.players {
		// A hero not yet seen is backfilled when it appears.
		if !pl.seen {
			continue
		}
		for len(pl.row.X) < b.samples {
			pl.appendFrame()
		}
	}
}

// appendFrame appends the hero's latest state to its columns.
func (pl *timelinePlayer) appendFrame() {
	r, f := pl.row, &pl.frame
	r.X = append(r.X, f.x)
	r.Y = append(r.Y, f.y)
	r.Z = append(r.Z, f.z)
	r.Health = append(r.Health, f.health)
	r.MaxHealth = append(r.MaxHealth, f.maxHealth)
	r.Alive = append(r.Alive, f.alive)
	r.Yaw = append(r.Yaw, f.yaw)
	r.NetWorth = append(r.NetWorth, pl.netWorth)
	s := &pl.stats
	r.Souls = append(r.Souls, s.Souls)
	r.Level = append(r.Level, s.Level)
	r.LastHits = append(r.LastHits, s.LastHits)
	r.Denies = append(r.Denies, s.Denies)
	r.Kills = append(r.Kills, s.Kills)
	r.Assists = append(r.Assists, s.Assists)
	r.Deaths = append(r.Deaths, s.Deaths)
	r.Speed = append(r.Speed, f.speed)
	pl.appendHero()
}

// sampleClock records the match clock at sample k when it has drifted from
// the last entry, as it does at the match start and through a pause.
func (b *timelineBuilder) sampleClock(k int) {
	if b.rules < 0 {
		return
	}
	match, err := s2replay.MatchClock(b.parser.FindEntity(b.rules), b.parser.Clock())
	if err != nil {
		return
	}
	clock := b.out.Clock
	if n := len(clock); n != 0 {
		last := clock[n-1]
		predicted := last.GetMatchSeconds() + float64(k-int(last.GetSample()))*b.out.GetStepSeconds()
		if math.Abs(predicted-match) <= clockDriftSeconds {
			return
		}
	}
	b.out.Clock = append(clock, &TimelineClock{Sample: uint32(k), MatchSeconds: match})
}

// sampleObjects records each tracked object's changes and the match clock at
// sample k, and every objectScanSamples looks for objects that appeared.
func (b *timelineBuilder) sampleObjects(k int) {
	// Look for new objects and the game rules.
	if k%objectScanSamples == 0 {
		for e := range int32(maxEntities) {
			if b.objects[e] != nil {
				continue
			}
			en := b.parser.FindEntity(e)
			if en == nil {
				continue
			}
			if b.rules < 0 && en.ClassName() == "CCitadelGameRulesProxy" {
				b.rules = e
			}
			kind, ok := timelineObjectKinds[en.ClassName()]
			if !ok {
				continue
			}
			s, ok := b.parser.SampleEntity(en)
			if !ok || (s.HasLifeState && s.LifeState != 0) {
				continue
			}
			o := &timelineObject{entity: e, serial: s.EntitySerial, row: &TimelineObject{
				Kind: kind, Team: s.Team, X: s.PositionX, Y: s.PositionY, Z: s.PositionZ, MaxHealth: s.MaxHealth, FirstSample: uint32(k),
			}}
			b.objects[e] = o
			b.allObjects = append(b.allObjects, o)
		}
	}

	// Read the match clock.
	b.sampleClock(k)

	// Record each live object's health and moves, and retire the gone.
	for e, o := range b.objects {
		r := o.row
		s, ok := b.parser.SampleEntity(b.parser.FindEntity(e))
		if !ok || s.EntitySerial != o.serial || timelineObjectKinds[s.ClassName] != r.Kind || (s.HasLifeState && s.LifeState != 0) {
			r.GoneSample = uint32(k)
			delete(b.objects, e)
			continue
		}
		if s.HasHealth && (len(r.Health) == 0 || r.Health[len(r.Health)-1] != s.Health) {
			r.HealthSamples = append(r.HealthSamples, uint32(k))
			r.Health = append(r.Health, s.Health)
		}
		if s.HasPosition {
			x, y := r.X, r.Y
			if n := len(r.PathX); n > 0 {
				x, y = r.PathX[n-1], r.PathY[n-1]
			}
			if dx, dy := s.PositionX-x, s.PositionY-y; dx*dx+dy*dy > objectPathUnits*objectPathUnits {
				r.PathSamples = append(r.PathSamples, uint32(k))
				r.PathX = append(r.PathX, s.PositionX)
				r.PathY = append(r.PathY, s.PositionY)
			}
		}
	}
}

// finish completes the timeline at the replay's end.
func (b *timelineBuilder) finish() *MatchTimeline {
	if step := b.out.TrackStepSeconds; step > 0 {
		b.trackSamples = int(b.out.DurationSeconds/step) + 1
		b.fillTracks()
	}
	b.out.Troopers = trimIdleTimelineTroopers(b.out.Troopers)
	return b.publish()
}

// trimIdleTimelineTroopers drops trailing identical (X, Y) runs exceeding 6 s
// per (Entity, Serial) from lane trooper paths to remove empty zipline capsules.
func trimIdleTimelineTroopers(troopers []*TimelineTrooper) []*TimelineTrooper {
	if len(troopers) < 2 {
		return troopers
	}
	type key struct {
		entity uint32
		serial int32
	}
	type run struct {
		startIdx int
		startSec float64
		lastSec  float64
		x, y     float32
	}
	runs := make(map[key]*run)
	for i, tr := range troopers {
		k := key{entity: tr.Entity, serial: tr.Serial}
		r := runs[k]
		if r == nil || r.x != tr.X || r.y != tr.Y {
			runs[k] = &run{startIdx: i, startSec: tr.Seconds, lastSec: tr.Seconds, x: tr.X, y: tr.Y}
			continue
		}
		r.lastSec = tr.Seconds
	}
	var drop map[key]int
	for k, r := range runs {
		if r.lastSec-r.startSec > s2replay.TrooperIdleTrimSeconds {
			if drop == nil {
				drop = make(map[key]int)
			}
			drop[k] = r.startIdx
		}
	}
	if len(drop) == 0 {
		return troopers
	}
	kept := make([]*TimelineTrooper, 0, len(troopers))
	for i, tr := range troopers {
		if cut, ok := drop[key{entity: tr.Entity, serial: tr.Serial}]; ok && i >= cut {
			continue
		}
		kept = append(kept, tr)
	}
	return kept
}

// publish brings the output up to the events read so far: it lists the players
// who controlled a hero, aligns their columns to the sample count, and
// resolves events to player indexes.
func (b *timelineBuilder) publish() *MatchTimeline {
	// Keep the hero players and align their columns.
	out := b.out
	out.TickInterval = b.parser.Clock().TickInterval()
	var players []*TimelinePlayer
	for _, pl := range b.players {
		if !pl.kept() {
			continue
		}
		pl.index = uint32(len(players))
		players = append(players, pl.row)
		for len(pl.row.X) < b.samples {
			pl.appendFrame()
		}
		for _, target := range []damageTarget{targetFarm, targetObjective, targetMidBoss, targetTrooperTaken, targetNeutral, targetTrooperKill, targetNeutralKill} {
			column := pl.damage(target)
			*column = append(*column, make([]int32, max(0, b.samples-len(*column)))...)[:b.samples]
		}
	}

	// Resolve every event again when the player list changed.
	done := &b.published
	if !slices.Equal(players, out.Players) {
		out.Players = players
		out.Hits, out.Casts, out.AbilityCasts, out.Purchases = nil, nil, nil, nil
		out.Melees, out.Parries, out.Stuns, out.Projectiles = nil, nil, nil, nil
		out.Incomes, out.Dashes, out.AbilityLevels, out.Stamina = nil, nil, nil, nil
		*done = timelinePublished{objects: done.objects}
	}

	// Resolve the new events of kept players.
	for _, h := range b.hits[done.hits:] {
		if h.attacker.kept() && h.victim.kept() {
			h.hit.Attacker, h.hit.Victim = h.attacker.index, h.victim.index
			out.Hits = append(out.Hits, h.hit)
		}
	}
	for _, c := range b.casts[done.casts:] {
		if c.player.kept() {
			c.cast.Player = c.player.index
			out.Casts = append(out.Casts, c.cast)
		}
	}
	for _, c := range b.abilityCasts[done.abilityCasts:] {
		if c.player.kept() {
			c.cast.Player = c.player.index
			out.AbilityCasts = append(out.AbilityCasts, c.cast)
		}
	}
	for _, pu := range b.purchases[done.purchases:] {
		if pu.player.kept() {
			pu.purchase.Player = pu.player.index
			out.Purchases = append(out.Purchases, pu.purchase)
		}
	}
	for _, m := range b.melees[done.melees:] {
		if m.player.kept() {
			m.melee.Player = m.player.index
			out.Melees = append(out.Melees, m.melee)
		}
	}
	for _, pa := range b.parries[done.parries:] {
		if pa.player.kept() {
			pa.parry.Player = pa.player.index
			out.Parries = append(out.Parries, pa.parry)
		}
	}
	for _, st := range b.stuns[done.stuns:] {
		if st.player.kept() {
			st.stun.Player = st.player.index
			out.Stuns = append(out.Stuns, st.stun)
		}
	}
	for _, pr := range b.projectiles[done.projectiles:] {
		if pr.player.kept() {
			pr.projectile.Player = pr.player.index
			out.Projectiles = append(out.Projectiles, pr.projectile)
		}
	}
	for _, in := range b.incomes[done.incomes:] {
		if in.player.kept() {
			in.income.Player = in.player.index
			out.Incomes = append(out.Incomes, in.income)
		}
	}
	for _, d := range b.dashes[done.dashes:] {
		if d.player.kept() {
			d.dash.Player = d.player.index
			out.Dashes = append(out.Dashes, d.dash)
		}
	}
	for _, l := range b.levels[done.levels:] {
		if l.player.kept() {
			l.level.Player = l.player.index
			out.AbilityLevels = append(out.AbilityLevels, l.level)
		}
	}
	for _, st := range b.stamina[done.stamina:] {
		if st.player.kept() {
			st.stamina.Player = st.player.index
			out.Stamina = append(out.Stamina, st.stamina)
		}
	}
	for _, o := range b.allObjects[done.objects:] {
		out.Objects = append(out.Objects, o.row)
	}
	*done = timelinePublished{len(b.hits), len(b.casts), len(b.abilityCasts), len(b.purchases), len(b.allObjects), len(b.melees), len(b.parries), len(b.stuns), len(b.projectiles), len(b.incomes), len(b.dashes), len(b.levels), len(b.stamina)}
	return out
}

// kept reports whether the player controlled a hero, so the timeline lists
// them.
func (pl *timelinePlayer) kept() bool { return pl.row.GetHeroId() != 0 && pl.seen }
