package s2replay

import (
	"testing"

	"github.com/paralin/s2replay/protocol"
)

func TestAppendAbilityChargeEventSeparatesEntityEpochs(t *testing.T) {
	p := &Parser{clock: &Clock{}, chargeLastSeen: make(map[entityEpoch]int32)}
	first := jumpTestEntity(20, 4, map[string]any{"m_iRemainingCharges": int32(2)})
	second := jumpTestEntity(20, 5, map[string]any{"m_iRemainingCharges": int32(2)})

	p.appendAbilityChargeEvent(10, first)
	p.appendAbilityChargeEvent(11, first)
	p.appendAbilityChargeEvent(12, second)
	if len(p.pendingEvents) != 2 {
		t.Fatalf("want one initial event per epoch, got %d", len(p.pendingEvents))
	}
	if p.pendingEvents[0].AbilityCharges.RemainingCharges != 2 ||
		p.pendingEvents[1].AbilityCharges.RemainingCharges != 2 {
		t.Fatalf("charge events: %+v", p.pendingEvents)
	}
}

func TestAppendAbilityChargeEventValidatesOwnerHandleSerial(t *testing.T) {
	owner := newEntity(7, 3, &entityClass{id: 2, name: "CCitadelPlayerPawn"})
	p := &Parser{
		clock: &Clock{}, entities: map[int32]*Entity{owner.index: owner},
		entityPlayerSlots: map[int32]int32{owner.index: 6},
		chargeLastSeen:    make(map[entityEpoch]int32),
	}
	validHandle := uint32(owner.serial<<14) | uint32(owner.index)
	valid := jumpTestEntity(20, 4, map[string]any{
		"m_iRemainingCharges": int32(2), "m_hOwnerEntity": validHandle,
	})
	p.appendAbilityChargeEvent(10, valid)
	if p.pendingEvents[0].PlayerSlot != 6 {
		t.Fatalf("valid owner slot: got %d", p.pendingEvents[0].PlayerSlot)
	}

	staleHandle := uint32(2<<14) | uint32(owner.index)
	stale := jumpTestEntity(21, 4, map[string]any{
		"m_iRemainingCharges": int32(2), "m_hOwnerEntity": staleHandle,
	})
	p.appendAbilityChargeEvent(11, stale)
	if p.pendingEvents[1].PlayerSlot != -1 {
		t.Fatalf("stale owner attributed to slot %d", p.pendingEvents[1].PlayerSlot)
	}
}

func TestAppendAbilityCastEventEmitsOncePerCooldownStart(t *testing.T) {
	owner := newEntity(7, 3, &entityClass{id: 2, name: "CCitadelPlayerPawn"})
	p := &Parser{
		clock: &Clock{}, entities: map[int32]*Entity{owner.index: owner},
		entityPlayerSlots: map[int32]int32{owner.index: 6},
		castLastSeen:      make(map[entityEpoch]float32),
	}
	handle := uint32(owner.serial<<14) | uint32(owner.index)
	ability := jumpTestEntity(20, 4, map[string]any{
		"m_flCooldownStart": float32(30), "m_hOwnerEntity": handle,
	})

	p.appendAbilityCastEvent(10, ability)
	p.appendAbilityCastEvent(11, ability)
	if len(p.pendingEvents) != 1 {
		t.Fatalf("want one cast for one cooldown start, got %d", len(p.pendingEvents))
	}
	ev := p.pendingEvents[0]
	if ev.AbilityCast.OwnerEntity != owner.index || ev.PlayerSlot != 6 {
		t.Fatalf("cast owner: %+v slot %d", ev.AbilityCast, ev.PlayerSlot)
	}

	// The framed binary form carries the cast and a hero sample's facing.
	pb := ev.ToProto()
	if pb.AbilityCast == nil || pb.AbilityCast.OwnerEntity != owner.index {
		t.Fatalf("cast lost in protobuf: %+v", pb.AbilityCast)
	}
	facing := Event{EntitySample: &EntitySample{FacingX: 5, FacingY: 90, HasFacing: true}}
	sampled := facing.ToProto()
	if !sampled.EntitySample.HasFacing || sampled.EntitySample.FacingY != 90 {
		t.Fatalf("facing lost in protobuf: %+v", sampled.EntitySample)
	}
}

func TestAppendEntitySampleCastsAnItemsActive(t *testing.T) {
	// A hero's item starts a cooldown: its entity class names an item, not an
	// ability, and its active is a cast all the same.
	owner := newEntity(7, 3, &entityClass{id: 2, name: "CCitadelPlayerPawn"})
	p := &Parser{
		clock: &Clock{}, entities: map[int32]*Entity{owner.index: owner},
		entityPlayerSlots: map[int32]int32{owner.index: 6},
		castLastSeen:      make(map[entityEpoch]float32),
		chargeLastSeen:    make(map[entityEpoch]int32),
	}
	handle := uint32(owner.serial<<14) | uint32(owner.index)
	for at, class := range []string{"CCitadel_Item_WarpStone", "CItem_FleetfootBoots", "CItemCapacitor", "CCitadel_ArmorUpgrade_DebuffReducer"} {
		item := jumpTestEntity(int32(20+at), 4, map[string]any{
			"m_flCooldownStart": float32(30), "m_hOwnerEntity": handle,
		})
		item.class.name = class
		item.active = true
		p.appendEntitySample(uint32(10+at), item)
	}
	if len(p.pendingEvents) != 4 {
		t.Fatalf("want one cast per item, got %+v", p.pendingEvents)
	}
}

// TestAppendAbilityCastEventIgnoresAMovedCooldown checks that a cooldown whose
// start the game moves while it runs is not a cast, and that a cast after a
// pause, when server ticks run ahead of cooldown time, still is.
func TestAppendAbilityCastEventIgnoresAMovedCooldown(t *testing.T) {
	// Put the parser 20 paused seconds past the simulation time.
	const second = 64
	rules := jumpTestEntity(1, 1, map[string]any{"m_pGameRules.m_nTotalPausedTicks": uint32(20 * second)})
	rules.class.name = "CCitadelGameRulesProxy"
	rules.active = true
	p := &Parser{
		clock: newClock(), entities: map[int32]*Entity{rules.index: rules},
		entityPlayerSlots: make(map[int32]int32), castLastSeen: make(map[entityEpoch]float32),
	}
	p.clock.SetInterval(1.0 / second)

	// Use the ability at 30 s, shorten its cooldown at 35 s, and use it again
	// at 50 s, each as the server's tick reports it.
	for _, update := range []struct {
		at, start float32
		casts     int
	}{{30, 30, 1}, {35, 26, 1}, {50, 50, 2}} {
		tick := uint32((update.at + 20) * second)
		p.clock.observeServerTick(tick, tick)
		p.appendAbilityCastEvent(tick, jumpTestEntity(20, 4, map[string]any{"m_flCooldownStart": update.start}))
		if len(p.pendingEvents) != update.casts {
			t.Errorf("at %v s: %d casts, want %d", update.at, len(p.pendingEvents), update.casts)
		}
	}
}

// TestMovedCooldownIsACastWhenAnnounced checks that a use which shortens its own
// cooldown is a cast in the tick the game announces it, whichever of the two is
// decoded first, and that another ability's announcement or tick is not enough.
func TestMovedCooldownIsACastWhenAnnounced(t *testing.T) {
	const second = 64
	owner := newEntity(7, 3, &entityClass{id: 2, name: "CCitadelPlayerPawn"})
	owner.active = true
	handle := uint32(owner.serial<<14) | uint32(owner.index)
	for _, c := range []struct {
		name          string
		ability       string
		first         bool
		announcedLate uint32
		casts         int
	}{
		{"announced before the cooldown", "upgrade_guardian_ward", true, 0, 1},
		{"announced after it", "upgrade_guardian_ward", false, 0, 1},
		{"another ability", "upgrade_divine_barrier", false, 0, 0},
		{"another tick", "upgrade_guardian_ward", false, 1, 0},
	} {
		p := &Parser{
			clock: newClock(), entities: map[int32]*Entity{owner.index: owner},
			entityPlayerSlots: make(map[int32]int32), castLastSeen: make(map[entityEpoch]float32),
		}
		p.clock.SetInterval(1.0 / second)
		const tick = 100 * second
		p.clock.observeServerTick(tick, tick)
		ward := jumpTestEntity(20, 4, map[string]any{
			"m_flCooldownStart": float32(70), "m_flCooldownEnd": float32(115),
			"m_hOwnerEntity": handle, "m_nSubclassID": stringToken("upgrade_guardian_ward"),
		})
		announce := func() {
			p.appendImportantAbilityUsedEvent(tick+c.announcedLate, &protocol.CCitadelUserMessage_ImportantAbilityUsed{Caster: &handle, AbilityName: &c.ability})
		}
		if c.first {
			announce()
		}
		p.appendAbilityCastEvent(tick, ward)
		if !c.first {
			announce()
		}

		// The cooldown that is left runs from the use.
		var casts []*AbilityCastEvent
		for _, ev := range p.pendingEvents {
			if ev.Type == EventAbilityCast {
				casts = append(casts, ev.AbilityCast)
			}
		}
		if len(casts) != c.casts || c.casts == 1 && (casts[0].CooldownStart != 100 || casts[0].CooldownEnd != 115) {
			t.Errorf("%s: casts %+v, want %d", c.name, casts, c.casts)
		}
	}
}

// TestStringToken pins the engine's ID of a name.
func TestStringToken(t *testing.T) {
	if got := stringToken("Upgrade_Guardian_Ward"); got != stringToken("upgrade_guardian_ward") || got != 857669956 {
		t.Errorf("token %d", got)
	}
}
