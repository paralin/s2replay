package s2replay

import (
	"math"
	"testing"
)

// TestAbilityRankBitmask verifies m_nUpgradeInfo rank decoding via popcount((v >> 16) & 0xF).
func TestAbilityRankBitmask(t *testing.T) {
	for _, tc := range []struct {
		info uint32
		want int
	}{
		{0x00000000, 0},
		{0x0000FFFF, 0},
		{0x00010000, 1},
		{0x00030000, 2},
		{0x00070000, 3},
		{0x000F0000, 4},
		{0x001F0000, 4}, // bits above bit 19 are masked out by & 0xF
	} {
		if got := AbilityRank(tc.info); got != tc.want {
			t.Fatalf("AbilityRank(0x%x): got %d, want %d", tc.info, got, tc.want)
		}
	}
}

// TestResolveSignatureAbilitiesCollisions verifies that slot 0..=3 collisions
// pick the higher-rank entity and break ties by lower entity index.
func TestResolveSignatureAbilitiesCollisions(t *testing.T) {
	mk := func(index int32, slot, upgradeInfo uint32) *Entity {
		e := jumpTestEntity(index, 1, map[string]any{
			"m_eAbilitySlot": slot,
			"m_nUpgradeInfo": upgradeInfo,
		})
		e.active = true
		return e
	}

	// Slot 0: higher rank (index 40, rank 3) beats lower index (index 10, rank 1).
	slot0LowRank := mk(10, 0, 0x00010000)
	slot0HighRank := mk(40, 0, 0x00070000)
	// Slot 1: tied rank 2 -> lower entity index (15) beats higher index (35).
	slot1Older := mk(15, 1, 0x00030000)
	slot1Newer := mk(35, 1, 0x00030000)
	// Slot 2: unlearned (rank 0) still occupies its signature slot.
	slot2Unlearned := mk(20, 2, 0)
	// Slot 5: non-signature slot (item/weapon/jump) is ignored.
	nonSignature := mk(5, 5, 0x000F0000)

	got := ResolveSignatureAbilities([]*Entity{
		slot0LowRank, slot0HighRank, slot1Newer, slot1Older, slot2Unlearned, nonSignature,
	})
	if got[0] != slot0HighRank {
		t.Fatalf("slot 0: got %v, want higher-rank entity %d", got[0], slot0HighRank.index)
	}
	if got[1] != slot1Older {
		t.Fatalf("slot 1: got %v, want lower-index entity %d", got[1], slot1Older.index)
	}
	if got[2] != slot2Unlearned {
		t.Fatalf("slot 2: got %v, want unlearned entity %d", got[2], slot2Unlearned.index)
	}
	if got[3] != nil {
		t.Fatalf("slot 3: got %v, want nil", got[3])
	}
}

// TestSuppressInitialZeroRemainingCharges verifies that non-charge abilities
// emitting m_iRemainingCharges == 0 do not produce EventAbilityCharges until
// charges have first exceeded 0.
func TestSuppressInitialZeroRemainingCharges(t *testing.T) {
	p := &Parser{clock: &Clock{}, chargeLastSeen: make(map[entityEpoch]int32)}
	nonCharge := jumpTestEntity(30, 1, map[string]any{"m_iRemainingCharges": int32(0)})
	p.appendAbilityChargeEvent(10, nonCharge)
	if len(p.pendingEvents) != 0 || p.AbilityHasCharges(nonCharge) {
		t.Fatalf("initial 0 charges emitted event or marked charged: events=%d has=%v",
			len(p.pendingEvents), p.AbilityHasCharges(nonCharge))
	}

	// Once charges > 0 is observed, subsequent drops to 0 ARE emitted.
	charged := jumpTestEntity(31, 1, map[string]any{"m_iRemainingCharges": int32(0)})
	p.appendAbilityChargeEvent(11, charged)
	if len(p.pendingEvents) != 0 {
		t.Fatalf("initial 0 on charged ability emitted event")
	}
	charged.state.set(charged.class.paths["m_iRemainingCharges"].path, int32(2), 12)
	p.appendAbilityChargeEvent(12, charged)
	charged.state.set(charged.class.paths["m_iRemainingCharges"].path, int32(0), 13)
	p.appendAbilityChargeEvent(13, charged)
	if len(p.pendingEvents) != 2 {
		t.Fatalf("expected 2 events (2 then 0), got %d", len(p.pendingEvents))
	}
	if p.pendingEvents[0].AbilityCharges.RemainingCharges != 2 ||
		p.pendingEvents[1].AbilityCharges.RemainingCharges != 0 {
		t.Fatalf("unexpected charge sequence: %+v", p.pendingEvents)
	}
}

// TestAbilityCooldownEndMatchTime verifies cooldown vs. charge-recharge
// selection and conversion to match time.
func TestAbilityCooldownEndMatchTime(t *testing.T) {
	// Charge-based ability with 0 charges and longer recharge window picks recharge.
	start, end, matchEnd, ok := AbilityCooldownEndMatchTime(120.0, 200.0, true, 0, 198.0, 202.0, 199.0, 215.0)
	if !ok || start != 199.0 || end != 215.0 || math.Abs(matchEnd-135.0) > 1e-6 {
		t.Fatalf("charge recharge: got (%v, %v, %v, %v), want (199, 215, 135, true)", start, end, matchEnd, ok)
	}

	// With remaining charges > 0, normal cooldown is used.
	start, end, matchEnd, ok = AbilityCooldownEndMatchTime(120.0, 200.0, true, 1, 198.0, 202.0, 199.0, 215.0)
	if !ok || start != 198.0 || end != 202.0 || math.Abs(matchEnd-122.0) > 1e-6 {
		t.Fatalf("normal cooldown with charges: got (%v, %v, %v, %v), want (198, 202, 122, true)", start, end, matchEnd, ok)
	}
}
