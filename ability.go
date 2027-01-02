package s2replay

import (
	"math/bits"
)

// AbilityRank decodes an ability's rank from m_nUpgradeInfo. The engine sets
// one additional bit from bit 16 upward per rank.
func AbilityRank(upgradeInfo uint32) int {
	return bits.OnesCount32((upgradeInfo >> 16) & 0xF)
}

// AbilityCooldownEndMatchTime selects between the normal cooldown interval
// (cooldownStart, cooldownEnd) and the charge-recharge interval
// (chargeRechargeStart, chargeRechargeEnd) when hasCharges && charges <= 0 &&
// chargeRechargeEnd > cooldownEnd, and converts the chosen unpaused game-time
// end timestamp to match time via matchTimeS + (end - gameTimeS).
func AbilityCooldownEndMatchTime(
	matchTimeS, gameTimeS float64,
	hasCharges bool, charges int32,
	cooldownStart, cooldownEnd, chargeRechargeStart, chargeRechargeEnd float32,
) (start, end float32, matchEndS float64, ok bool) {
	start, end = cooldownStart, cooldownEnd
	if hasCharges && charges <= 0 && chargeRechargeEnd > cooldownEnd {
		start, end = chargeRechargeStart, chargeRechargeEnd
	}
	if end <= start {
		return 0, 0, 0, false
	}
	return start, end, matchTimeS + (float64(end) - gameTimeS), true
}

// ResolveSignatureAbilities picks the four signature abilities (slots 0..=3)
// from a hero's candidate ability entities. When two entities collide on the
// same slot (such as a helper ability), the higher-rank entity wins, breaking
// ties by lower (older) entity index.
func ResolveSignatureAbilities(candidates []*Entity) [4]*Entity {
	var slots [4]*Entity
	var ranks [4]int
	for _, e := range candidates {
		if e == nil || !e.active {
			continue
		}
		slot, ok := asUint32(e.keyed(abilitySlotField))
		if !ok || slot > 3 {
			continue
		}
		upgradeInfo, _ := asUint32(e.keyed(upgradeInfoField))
		rank := AbilityRank(upgradeInfo)
		prev := slots[slot]
		if prev == nil || rank > ranks[slot] || (rank == ranks[slot] && e.index < prev.index) {
			slots[slot] = e
			ranks[slot] = rank
		}
	}
	return slots
}

// abilityVectorBases lists the SendTable paths that hold a hero pawn's ability handle array.
var abilityVectorBases = []string{
	"m_CCitadelAbilityComponent.m_vecAbilities",
	"m_vecAbilities",
}

// SignatureAbilities resolves the four signature ability entities (slots 0..=3)
// from a hero pawn's m_vecAbilities handle vector.
func (p *Parser) SignatureAbilities(pawn *Entity) [4]*Entity {
	if p == nil || pawn == nil || !pawn.active {
		return [4]*Entity{}
	}
	var candidates []*Entity
	for _, base := range abilityVectorBases {
		n, ok := pawn.UInt32(base)
		if !ok || n == 0 {
			continue
		}
		candidates = make([]*Entity, 0, n)
		for i := range int(n) {
			elemName := base + "." + padFieldIndex(i)
			handle, hOK := pawn.UInt32(elemName)
			if !hOK || !validEntityHandle(handle) {
				continue
			}
			ent := p.FindEntityByHandle(uint64(handle))
			if ent == nil {
				// Fall back to masked index when a handle omits serial bits.
				ent = p.FindEntity(int32(handle & uint32(entityHandleMask)))
			}
			if ent != nil && ent.active {
				candidates = append(candidates, ent)
			}
		}
		break
	}
	return ResolveSignatureAbilities(candidates)
}

// AbilityHasCharges reports whether an ability entity incarnation has ever
// exceeded zero remaining charges.
func (p *Parser) AbilityHasCharges(e *Entity) bool {
	if p == nil || e == nil {
		return false
	}
	_, seen := p.chargeLastSeen[entityEpoch{index: e.index, serial: e.serial}]
	return seen
}

// UnpausedGameTime returns the current unpaused game time in seconds when the
// server tick (or server_start_tick) and tick interval are known.
func (p *Parser) UnpausedGameTime() (float64, bool) {
	if p == nil || p.clock == nil || !p.clock.TickIntervalKnown() {
		return 0, false
	}
	paused := p.pausedTicks()
	if serverStart, ok := p.clock.ServerStartTick(); ok {
		return float64(UnpausedGameTick(p.clock.Tick(), serverStart, paused)) * p.clock.TickInterval(), true
	}
	if serverTick, _, ok := p.clock.ServerTick(); ok {
		return float64(int64(serverTick)-int64(paused)) * p.clock.TickInterval(), true
	}
	return 0, false
}
