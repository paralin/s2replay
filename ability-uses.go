package s2replay

import (
	"encoding/binary"
	"slices"
	"strings"
)

// Some uses shorten their own cooldown at once, as Guardian Ward does by 30
// seconds on an ally, so the cooldown is first seen with a start in the past,
// which is how a cooldown shortened later looks too. The game tells the two
// apart: it announces the use in the tick of the cooldown.

// abilityUse names a use by the entity of the hero and the ability's ID.
type abilityUse struct {
	caster  int32
	ability uint32
}

// tickUses holds one tick's announced uses and its cooldowns with a moved
// start, since either may be decoded first.
type tickUses struct {
	tick      uint32
	announced []abilityUse
	moved     []Event
}

// at forgets the uses of another tick.
func (u *tickUses) at(tick uint32) {
	if u.tick != tick {
		u.tick, u.announced, u.moved = tick, u.announced[:0], u.moved[:0]
	}
}

// holdMovedCast emits the cast of a cooldown with a moved start when the game
// announced the use, and otherwise holds it for the rest of its tick.
func (p *Parser) holdMovedCast(event Event) {
	cast := event.AbilityCast
	if cast.OwnerEntity < 0 || !cast.HasSubclassID {
		return
	}
	p.uses.at(cast.Tick)
	if slices.Contains(p.uses.announced, abilityUse{cast.OwnerEntity, cast.SubclassID}) {
		p.emitMovedCast(event)
		return
	}
	p.uses.moved = append(p.uses.moved, event)
}

// announceUse emits the held cast that an announced use belongs to, and
// remembers the use for a cooldown decoded after it.
func (p *Parser) announceUse(tick uint32, use abilityUse) {
	p.uses.at(normalizedTick(tick))
	p.uses.announced = append(p.uses.announced, use)
	p.uses.moved = slices.DeleteFunc(p.uses.moved, func(event Event) bool {
		if (abilityUse{event.AbilityCast.OwnerEntity, event.AbilityCast.SubclassID}) != use {
			return false
		}
		p.emitMovedCast(event)
		return true
	})
}

// emitMovedCast emits a cast whose cooldown runs from now, so its length is
// what is left of it.
func (p *Parser) emitMovedCast(event Event) {
	if now, ok := p.simulationTime(); ok {
		event.AbilityCast.CooldownStart = float32(now)
	}
	p.pendingEvents = append(p.pendingEvents, event)
}

// stringToken returns the ID the engine gives a name: MurmurHash2 of its lower
// case under the engine's seed.
func stringToken(name string) uint32 {
	const mix = 0x5bd1e995
	data := []byte(strings.ToLower(name))
	hash := 0x31415926 ^ uint32(len(data))

	// Mix in four bytes at a time.
	for ; len(data) >= 4; data = data[4:] {
		k := binary.LittleEndian.Uint32(data) * mix
		hash = hash*mix ^ (k^k>>24)*mix
	}

	// Mix in the rest, and finish.
	if len(data) != 0 {
		var rest [4]byte
		copy(rest[:], data)
		hash = (hash ^ binary.LittleEndian.Uint32(rest[:])) * mix
	}
	hash = (hash ^ hash>>13) * mix
	return hash ^ hash>>15
}
