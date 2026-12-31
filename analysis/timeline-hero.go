package analysis

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paralin/s2replay"
	"github.com/paralin/s2replay/protocol"
)

// The controller fields that hold the game's own running totals of a player.
const (
	heroDamageField      = "m_PlayerDataGlobal.m_iHeroDamage"
	heroHealingField     = "m_PlayerDataGlobal.m_iHeroHealing"
	selfHealingField     = "m_PlayerDataGlobal.m_iSelfHealing"
	objectiveDamageField = "m_PlayerDataGlobal.m_iObjectiveDamage"
)

// The controller's scoreboard fields, and whether its player is connected.
const (
	netWorthField  = "m_PlayerDataGlobal.m_iGoldNetWorth"
	soulsField     = "m_PlayerDataGlobal.m_iGold"
	levelField     = "m_PlayerDataGlobal.m_iLevel"
	lastHitsField  = "m_PlayerDataGlobal.m_iLastHits"
	deniesField    = "m_PlayerDataGlobal.m_iDenies"
	killsField     = "m_PlayerDataGlobal.m_iPlayerKills"
	assistsField   = "m_PlayerDataGlobal.m_iPlayerAssists"
	deathsField    = "m_PlayerDataGlobal.m_iDeaths"
	connectedField = "m_iConnected"
)

// playerConnected is the game's connection state of a player in the match.
const playerConnected = 0

// The pawn fields that bound its current stretch of combat, on the server
// clock.
const (
	combatStartField = "m_sInCombat.m_flStartTime"
	combatEndField   = "m_sInCombat.m_flEndTime"
)

// Fields of the ability entities that tell how the hero moves and shoots.
const (
	subclassField        = "m_nSubclassID"
	shotNumberField      = "m_nShotNumber"
	movementControlField = "m_flMovementControlActiveTime"
	groundDashField      = "m_GroundDashExecuteTime"
	airDashField         = "m_flAirDashCastTime"
	slidingField         = "m_bIsSliding"
	attachStateField     = "m_eAttachState"
)

// The movement abilities every hero has.
const (
	dashClass    = "CCitadel_Ability_Dash"
	slideClass   = "CCitadel_Ability_Slide"
	ziplineClass = "CCitadel_Ability_ZipLine"
)

// gunClass is the part of the class name every hero's gun has.
const gunClass = "PrimaryWeapon"

// maxControlSeconds is the longest an ability controls its hero's movement.
// Some abilities never clear the time their control started.
const maxControlSeconds = 10

// ziplineLatched is the attach state from which a hero rides a zipline.
const ziplineLatched = 2

// maxHeroAbilities is the most abilities and items read of a hero, and
// trainedAbilities the most of its own that a player trains. Most heroes have
// four, and one that changes form has a few more.
const (
	maxHeroAbilities = 64
	trainedAbilities = 8
)

// soulsCurrency is the game's number for souls among its currencies.
const soulsCurrency = 0

// bulletDamage is the game's type of damage dealt by a gun's bullets.
const bulletDamage = 1

// heroAbilityFields names the pawn's list of abilities and items.
var heroAbilityFields = func() (out [maxHeroAbilities]string) {
	for i := range out {
		out[i] = fmt.Sprintf("m_CCitadelAbilityComponent.m_vecAbilities.%04d", i)
	}
	return out
}()

// abilityLevelFields names the controller's record of how far each of the
// hero's own abilities is trained.
var abilityLevelFields = func() (out [trainedAbilities]struct{ id, info string }) {
	for i := range out {
		row := fmt.Sprintf("m_PlayerDataGlobal.m_vecAbilityUpgradeState.%04d.", i)
		out[i].id, out[i].info = row+"m_ItemID", row+"m_nUpgradeInfo"
	}
	return out
}()

// heroWatch is what the timeline remembers of a hero's entities between
// samples.
type heroWatch struct {
	// pawn is the hero's entity, or zero before it appears.
	pawn int32
	// abilities are the hero's ability and item entities, listed again every
	// objectScanSamples samples.
	abilities []watchedAbility
	// guns are the IDs of every gun the hero has held.
	guns []uint32
	// levels are the abilities' packed training records last seen, by ability.
	levels map[uint32]uint32
	// groundDash and airDash are the last dash of each kind, on the server
	// clock.
	groundDash, airDash float32
	// staminaAt and stamina are the last change to the hero's stamina: when, on
	// the server clock, and the bars they had.
	staminaAt, stamina float32
	// landed is the tick of the gun's last hit.
	landed uint32
	// shots and hits count the gun's shots and hits since the last sample, and
	// trackShots its shots since the last track sample.
	shots, hits, trackShots int32
	// move and inCombat are the hero's state at the last sample.
	move     TimelineMove
	inCombat bool
	// connected is whether the player was connected at the last sample.
	connected bool
	// held is the unspent souls after the last change.
	held int64
	// healing, selfHealing, damage and objective are the game's totals.
	healing, selfHealing, damage, objective int32
}

// watchedAbility is one ability or item entity of a hero.
type watchedAbility struct {
	// handle finds the entity while it lasts, and class is its class.
	handle uint64
	class  string
	// gun is whether it counts shots, and shot the last count.
	gun  bool
	shot uint32
	// quiet is whether it is one of the movement and melee abilities every
	// hero has.
	quiet bool
}

// timelineIncome, timelineDash, timelineLevel and timelineStamina are events waiting for their
// players' output indexes.
type timelineIncome struct {
	player *timelinePlayer
	income *TimelineIncome
}

type timelineDash struct {
	player *timelinePlayer
	dash   *TimelineDash
}

type timelineLevel struct {
	player *timelinePlayer
	level  *TimelineAbilityLevel
}

type timelineStamina struct {
	player  *timelinePlayer
	stamina *TimelineStamina
}

// acceptCurrency records a change to a player's souls. The game names the
// player by engine slot, the controller's entity index minus one.
func (b *timelineBuilder) acceptCurrency(t float64, c *protocol.CCitadelUserMessage_CurrencyChanged) {
	// Find whose souls changed.
	if c.GetCurrencyType() != soulsCurrency || c.GetDelta() == 0 {
		return
	}
	pl := b.byCtrl[c.GetUserid()+1]
	if c.GetUserid() < 0 {
		pl = b.paidPlayer(c)
	}
	if pl == nil {
		return
	}

	// Keep what they hold now, which names the player of a later change.
	pl.watch.held = int64(c.GetNewValue())
	b.incomes = append(b.incomes, timelineIncome{pl, &TimelineIncome{Seconds: t, Source: c.GetCurrencySource(), Amount: c.GetDelta()}})
}

// paidPlayer finds the player of a change the game names nobody for: the only
// one whose souls it takes to the value it reports. It returns nil when none
// or several fit.
func (b *timelineBuilder) paidPlayer(c *protocol.CCitadelUserMessage_CurrencyChanged) *timelinePlayer {
	var paid *timelinePlayer
	for _, pl := range b.players {
		if pl.watch.held+int64(c.GetDelta()) != int64(c.GetNewValue()) {
			continue
		}
		if paid != nil {
			return nil
		}
		paid = pl
	}
	return paid
}

// acceptBullet counts a hit of a hero's gun. Bullets that land in one tick,
// such as a shotgun's pellets or one bullet through two enemies, count once.
func (b *timelineBuilder) acceptBullet(attacker *timelinePlayer, tick uint32, d *s2replay.DamageEvent) {
	if attacker.firedGun(d) && attacker.watch.landed != tick {
		attacker.watch.landed = tick
		attacker.watch.hits++
	}
}

// firedGun reports whether a hit came from one of the hero's guns rather than
// an ability that shoots bullets.
func (pl *timelinePlayer) firedGun(d *s2replay.DamageEvent) bool {
	return d.CitadelDamageType == bulletDamage && slices.Contains(pl.watch.guns, d.AbilityID)
}

// serverNow returns the server clock that entity times are on, and false
// before the game rules show it.
func (b *timelineBuilder) serverNow() (float64, bool) {
	rules := b.parser.FindEntity(b.rules)
	if b.rules < 0 || rules == nil {
		return 0, false
	}
	match, err := s2replay.MatchClock(rules, b.parser.Clock())
	start, ok := rules.Float32("m_pGameRules.m_flGameStartTime")
	return match + float64(start), err == nil && ok
}

// readHeroes reads each hero's totals, abilities and movement for sample k at
// game time t.
func (b *timelineBuilder) readHeroes(k int, t float64) {
	now, clocked := b.serverNow()
	for _, pl := range b.players {
		b.readTotals(pl, t)

		// Read the hero itself once it exists.
		if pawn := b.parser.FindEntity(pl.watch.pawn); pl.watch.pawn != 0 && pawn != nil {
			if k%objectScanSamples == 0 || len(pl.watch.abilities) == 0 {
				b.listAbilities(pl, pawn)
			}
			start, _ := pawn.Float32(combatStartField)
			end, _ := pawn.Float32(combatEndField)
			pl.watch.inCombat = clocked && float64(start) <= now && now < float64(end)
		}
		b.readAbilities(pl, t, now, clocked)
	}
}

// readTotals reads the game's own totals of a player, and how far their
// abilities are trained.
func (b *timelineBuilder) readTotals(pl *timelinePlayer, t float64) {
	// Read the totals.
	e, w := b.parser.FindEntity(pl.controller), &pl.watch
	if e == nil {
		return
	}
	state, ok := e.Int32(connectedField)
	w.connected = ok && state == playerConnected

	// The controller's sample events are thinned, so the last change of a burst
	// would wait for the next one. The entity holds it now.
	s := &pl.stats
	for _, total := range [...]struct {
		field string
		value *int32
	}{
		{heroDamageField, &w.damage},
		{heroHealingField, &w.healing},
		{selfHealingField, &w.selfHealing},
		{objectiveDamageField, &w.objective},
		{netWorthField, &pl.netWorth},
		{soulsField, &s.Souls},
		{levelField, &s.Level},
		{lastHitsField, &s.LastHits},
		{deniesField, &s.Denies},
		{killsField, &s.Kills},
		{assistsField, &s.Assists},
		{deathsField, &s.Deaths},
	} {
		if v, ok := e.Int32(total.field); ok {
			*total.value = v
		}
	}

	// Note each ability trained since the last sample.
	for _, field := range abilityLevelFields {
		id, _ := e.UInt32(field.id)
		info, _ := e.UInt32(field.info)
		if id == 0 || w.levels[id] == info {
			continue
		}
		if w.levels == nil {
			w.levels = make(map[uint32]uint32)
		}
		w.levels[id] = info
		b.levels = append(b.levels, timelineLevel{pl, &TimelineAbilityLevel{Seconds: t, AbilityId: id, UpgradeInfo: info}})
	}
}

// woundedFarm is a damaged trooper or camp creature: the hero who dealt its
// latest damage, or nil when anything else did.
type woundedFarm struct {
	attacker *timelinePlayer
	neutral  bool
}

// countFarmKills counts the troopers and camp creatures that died since the
// last sample toward the hero who dealt their last damage.
func (b *timelineBuilder) countFarmKills(t float64) {
	for entity, w := range b.wounded {
		// A dead one is out of health, or already removed.
		if e := b.parser.FindEntity(entity); e != nil && e.Active() {
			if health, ok := e.Int32("m_iHealth"); !ok || health > 0 {
				continue
			}
		}
		delete(b.wounded, entity)
		if w.attacker == nil {
			continue
		}
		target := targetTrooperKill
		if w.neutral {
			target = targetNeutralKill
		}
		w.attacker.addDamage(target, t, 1)
	}
}

// listAbilities lists the hero's ability and item entities, keeping the shot
// count of a gun already watched.
func (b *timelineBuilder) listAbilities(pl *timelinePlayer, pawn *s2replay.Entity) {
	// Index the ones already watched.
	known := make(map[uint64]watchedAbility, len(pl.watch.abilities))
	for _, a := range pl.watch.abilities {
		known[a.handle] = a
	}

	// List what the hero holds now.
	pl.watch.abilities = pl.watch.abilities[:0]
	for _, field := range heroAbilityFields {
		handle, ok := pawn.UInt32(field)
		if !ok {
			break
		}
		if a, ok := known[uint64(handle)]; ok && a.gun {
			pl.watch.abilities = append(pl.watch.abilities, a)
			continue
		}
		e := b.parser.FindEntityByHandle(uint64(handle))
		if e == nil {
			continue
		}

		// Tell the guns and the abilities every hero has from the rest.
		a := watchedAbility{handle: uint64(handle), class: e.ClassName()}
		if _, fired := e.UInt32(shotNumberField); fired || strings.Contains(a.class, gunClass) {
			// A shot count shows once the gun has fired, so it counts from zero.
			a.gun = true
			if id, _ := e.UInt32(subclassField); id != 0 && !slices.Contains(pl.watch.guns, id) {
				pl.watch.guns = append(pl.watch.guns, id)
			}
		}
		a.quiet = slices.ContainsFunc(quietAbilityClasses, func(part string) bool { return strings.Contains(a.class, part) })
		pl.watch.abilities = append(pl.watch.abilities, a)
	}
}

// countShots counts the shots the hero's guns fired since the last look.
func (b *timelineBuilder) countShots(pl *timelinePlayer) {
	w := &pl.watch
	for i := range w.abilities {
		a := &w.abilities[i]
		if !a.gun {
			continue
		}
		e := b.parser.FindEntityByHandle(a.handle)
		if e == nil {
			continue
		}

		// The count starts again from zero when the gun is given anew.
		shot, _ := e.UInt32(shotNumberField)
		if shot > a.shot {
			w.shots += int32(shot - a.shot)
			w.trackShots += int32(shot - a.shot)
		}
		a.shot = shot
	}
}

// readAbilities counts the hero's shots, notes their dashes, and reads how
// they move.
func (b *timelineBuilder) readAbilities(pl *timelinePlayer, t, now float64, clocked bool) {
	b.countShots(pl)
	w := &pl.watch
	w.move = TimelineMove_TIMELINE_MOVE_NORMAL
	for _, a := range w.abilities {
		e := b.parser.FindEntityByHandle(a.handle)
		if a.gun || e == nil {
			continue
		}

		// Read what the other abilities do to the hero's movement.
		switch a.class {
		case dashClass:
			ground, _ := e.Float32(groundDashField)
			air, _ := e.Float32(airDashField)
			b.acceptDash(pl, TimelineDashKind_TIMELINE_DASH_KIND_GROUND, ground, &w.groundDash, t, now, clocked)
			b.acceptDash(pl, TimelineDashKind_TIMELINE_DASH_KIND_AIR, air, &w.airDash, t, now, clocked)
		case slideClass:
			if sliding, _ := e.Bool(slidingField); sliding && w.move != TimelineMove_TIMELINE_MOVE_ZIPLINE {
				w.move = TimelineMove_TIMELINE_MOVE_SLIDE
			}
		case ziplineClass:
			if state, _ := e.UInt32(attachStateField); state >= ziplineLatched {
				w.move = TimelineMove_TIMELINE_MOVE_ZIPLINE
			}
		default:
			at, _ := e.Float32(movementControlField)
			if age := now - float64(at); !a.quiet && clocked && at > 0 && age <= maxControlSeconds && w.move == TimelineMove_TIMELINE_MOVE_NORMAL {
				w.move = TimelineMove_TIMELINE_MOVE_ABILITY
			}
		}
	}
}

// acceptDash records a dash whose start on the server clock differs from the
// last one's, unless it is older than the sample could have missed.
func (b *timelineBuilder) acceptDash(pl *timelinePlayer, kind TimelineDashKind, at float32, last *float32, t, now float64, clocked bool) {
	if at == *last {
		return
	}
	*last = at
	if age := now - float64(at); clocked && at > 0 && age >= 0 && age < 2*timelineStep {
		b.dashes = append(b.dashes, timelineDash{pl, &TimelineDash{Seconds: t - age, Kind: kind}})
	}
}

// staminaChanged reports whether a sample shows a change to the hero's stamina
// that no earlier one did.
func (w *heroWatch) staminaChanged(s *s2replay.EntitySample) bool {
	if !s.HasStaminaLatchTime || !s.HasStaminaLatchValue || s.StaminaLatchTime == w.staminaAt && s.StaminaLatchValue == w.stamina {
		return false
	}
	w.staminaAt, w.stamina = s.StaminaLatchTime, s.StaminaLatchValue
	return true
}

// acceptStamina records the last change to a hero's stamina, which the hero's
// entity stamps with its own time on the server clock.
func (b *timelineBuilder) acceptStamina(pl *timelinePlayer, t, now float64, clocked bool) {
	if w := &pl.watch; clocked && w.staminaAt > 0 {
		age := max(now-float64(w.staminaAt), 0)
		b.stamina = append(b.stamina, timelineStamina{pl, &TimelineStamina{Seconds: max(t-age, 0), Bars: w.stamina}})
	}
}

// appendHero appends the hero's watched state to its columns, giving a sample
// the shots and hits since the last one.
func (pl *timelinePlayer) appendHero() {
	r, w := pl.row, &pl.watch
	r.HeroDamageTotal = append(r.HeroDamageTotal, w.damage)
	r.HeroHealing = append(r.HeroHealing, w.healing)
	r.SelfHealing = append(r.SelfHealing, w.selfHealing)
	r.ObjectiveDamageTotal = append(r.ObjectiveDamageTotal, w.objective)
	r.Shots = append(r.Shots, w.shots)
	r.BulletHits = append(r.BulletHits, w.hits)
	r.InCombat = append(r.InCombat, w.inCombat)
	r.Move = append(r.Move, w.move)
	r.Connected = append(r.Connected, w.connected)
	w.shots, w.hits = 0, 0
}
