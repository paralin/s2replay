package s2replay

import (
	"math"
	"testing"
)

// TestClassifyStaminaLatch covers Respawned, Retimed, and Spent latch classification.
func TestClassifyStaminaLatch(t *testing.T) {
	if got := ClassifyStaminaLatch(100, 100, false, 550); got != StaminaLatchRespawned {
		t.Fatalf("respawn: got %v, want Respawned", got)
	}
	if got := ClassifyStaminaLatch(101, 100, true, 550); got != StaminaLatchRetimed {
		t.Fatalf("retime: got %v, want Retimed", got)
	}
	if got := ClassifyStaminaLatch(100, 100, true, 550); got != StaminaLatchSpent {
		t.Fatalf("spend: got %v, want Spent", got)
	}
}

// TestReconstructStaminaSpendRetimeCapAndRetroactiveMax verifies regen-rate
// estimation, cap detection, lone interior outlier removal, and retroactive
// maximum application from the last Retimed latch.
func TestReconstructStaminaSpendRetimeCapAndRetroactiveMax(t *testing.T) {
	const tickInterval = 1.0 / 64.0
	const rate = 0.003125 // 1 charge per 320 ticks (5.0 s at 64 Hz)

	// Build a realistic latch sequence:
	// 0: respawn at tick 100 with 3.0 charges (max 3)
	// 1: spend at tick 200 -> 2.0 charges (capped at 3 before spend -> mark 3)
	// 2: spend at tick 301 -> 100 regen ticks (301 - 200 - 1), gained 0.3125 -> 1.3125 charges (measured rate)
	// 3: spend at tick 402 -> 100 regen ticks, gained 0.3125 -> 0.625 charges (measured rate)
	// 4: spend at tick 1403 -> capped at 3.0 -> 2.0 charges (mark 3)
	// 5: retime at tick 1500 (latch_tick=1499, game_tick=1500) -> 2.3 charges (item bought increasing max to 4)
	// 6: spend at tick 2500 -> capped at 4.0 -> 3.0 charges (mark 4, retroactively applies from latch 5)
	// 7: spend at tick 3500 -> capped at 4.0 -> 3.0 charges (mark 4)
	latches := []StaminaLatchInput{
		{GameTick: 100, LatchTime: float32(100 * tickInterval), LatchValue: 3.0, WasAlive: false, Health: 600},
		{GameTick: 200, LatchTime: float32(200 * tickInterval), LatchValue: 2.0, WasAlive: true, Health: 600},
		{GameTick: 301, LatchTime: float32(301 * tickInterval), LatchValue: 1.3125, WasAlive: true, Health: 600},
		{GameTick: 402, LatchTime: float32(402 * tickInterval), LatchValue: 0.625, WasAlive: true, Health: 600},
		{GameTick: 1403, LatchTime: float32(1403 * tickInterval), LatchValue: 2.0, WasAlive: true, Health: 600},
		{GameTick: 1500, LatchTime: float32(1499 * tickInterval), LatchValue: 2.3, WasAlive: true, Health: 600},
		{GameTick: 2500, LatchTime: float32(2500 * tickInterval), LatchValue: 3.0, WasAlive: true, Health: 600},
		{GameTick: 3500, LatchTime: float32(3500 * tickInterval), LatchValue: 3.0, WasAlive: true, Health: 600},
	}

	segs := ReconstructStamina(latches, tickInterval)
	if len(segs) != len(latches) {
		t.Fatalf("segment count: got %d, want %d", len(segs), len(latches))
	}
	if segs[0].Kind != StaminaLatchRespawned || segs[5].Kind != StaminaLatchRetimed || segs[1].Kind != StaminaLatchSpent {
		t.Fatalf("kinds: seg0=%v seg1=%v seg5=%v", segs[0].Kind, segs[1].Kind, segs[5].Kind)
	}
	if math.Abs(segs[1].RegenPerTick-rate) > 1e-5 {
		t.Fatalf("measured regen rate: got %v, want %v", segs[1].RegenPerTick, rate)
	}
	for i := range 5 {
		if !segs[i].HasMaxStamina || segs[i].MaxStamina != 3 {
			t.Fatalf("seg %d max stamina: got %d (has=%v), want 3", i, segs[i].MaxStamina, segs[i].HasMaxStamina)
		}
	}
	// Retroactive max 4 must apply starting at Retimed latch 5.
	for i := 5; i < len(segs); i++ {
		if !segs[i].HasMaxStamina || segs[i].MaxStamina != 4 {
			t.Fatalf("seg %d retroactive max stamina: got %d (has=%v), want 4", i, segs[i].MaxStamina, segs[i].HasMaxStamina)
		}
	}
	// Interpolation caps at MaxStamina.
	if got := segs[5].StaminaAtTick(3000); got != 4.0 {
		t.Fatalf("interpolated capped stamina: got %v, want 4.0", got)
	}
}

// TestReconstructStaminaDropsLoneInteriorOutlier verifies that a lone interior
// candidate maximum surrounded by identical marks is discarded.
func TestReconstructStaminaDropsLoneInteriorOutlier(t *testing.T) {
	const tickInterval = 1.0 / 64.0

	// Marks at latches 1, 2, 3 produce candidates [3, 5, 3]; the lone interior 5 must be dropped.
	latches := []StaminaLatchInput{
		{GameTick: 100, LatchTime: float32(100 * tickInterval), LatchValue: 2.0, WasAlive: true, Health: 600},
		// Retime at 1000 with 3.0 -> mark 3
		{GameTick: 1001, LatchTime: float32(1000 * tickInterval), LatchValue: 3.0, WasAlive: true, Health: 600},
		// Retime at 2000 with 5.0 -> lone outlier mark 5
		{GameTick: 2001, LatchTime: float32(2000 * tickInterval), LatchValue: 5.0, WasAlive: true, Health: 600},
		// Retime at 3000 with 3.0 -> mark 3
		{GameTick: 3001, LatchTime: float32(3000 * tickInterval), LatchValue: 3.0, WasAlive: true, Health: 600},
	}

	segs := ReconstructStamina(latches, tickInterval)
	for i, seg := range segs {
		if !seg.HasMaxStamina || seg.MaxStamina != 3 {
			t.Fatalf("seg %d max after outlier filter: got %d (has=%v), want 3", i, seg.MaxStamina, seg.HasMaxStamina)
		}
	}
}
