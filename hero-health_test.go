package s2replay

import "testing"

// TestHeroHealthPrefersControllerAndZerosOnDeath verifies that hero health
// reads bonus-inclusive controller m_PlayerDataGlobal.{m_iHealth, m_iHealthMax}
// and zeroes health when m_bAlive == 0 or pawn health <= 0.
func TestHeroHealthPrefersControllerAndZerosOnDeath(t *testing.T) {
	ctrl := jumpTestEntity(1, 2, map[string]any{
		"m_PlayerDataGlobal.m_iHealth":    int32(950),
		"m_PlayerDataGlobal.m_iHealthMax": int32(1200),
		"m_PlayerDataGlobal.m_bAlive":     true,
	})
	ctrl.class.name = "CCitadelPlayerController"
	ctrl.active = true

	handle := uint32(ctrl.serial<<14) | uint32(ctrl.index)
	pawn := jumpTestEntity(10, 3, map[string]any{
		"m_hOwnerEntity": handle,
		"m_iHealth":      int32(950),
		"m_iMaxHealth":   int32(700), // excludes bonus health
	})
	pawn.class.name = "CCitadelPlayerPawn"
	pawn.active = true

	p := &Parser{
		clock:    newClock(),
		maxCoord: deadlockDefaultMaxCoord,
		entities: map[int32]*Entity{ctrl.index: ctrl, pawn.index: pawn},
	}

	// Alive hero uses controller health and bonus-inclusive max health.
	s, ok := p.SampleEntity(pawn)
	if !ok || !s.HasHealth || s.Health != 950 || s.MaxHealth != 1200 {
		t.Fatalf("alive hero health: got (%v/%v, ok=%v), want (950/1200, true)", s.Health, s.MaxHealth, ok)
	}

	// Controller m_bAlive == false zeroes health even if controller m_iHealth stays non-zero.
	ctrl.state.set(ctrl.class.paths["m_PlayerDataGlobal.m_bAlive"].path, false, 2)
	s, _ = p.SampleEntity(pawn)
	if s.Health != 0 || s.MaxHealth != 1200 {
		t.Fatalf("dead controller health: got (%v/%v), want (0/1200)", s.Health, s.MaxHealth)
	}

	// Pawn m_iMaxHealth > 0 && m_iHealth <= 0 also zeroes health when controller m_bAlive is still true.
	ctrl.state.set(ctrl.class.paths["m_PlayerDataGlobal.m_bAlive"].path, true, 3)
	pawn.state.set(pawn.class.paths["m_iHealth"].path, int32(0), 3)
	s, _ = p.SampleEntity(pawn)
	if s.Health != 0 || s.MaxHealth != 1200 {
		t.Fatalf("dead pawn health: got (%v/%v), want (0/1200)", s.Health, s.MaxHealth)
	}
}
