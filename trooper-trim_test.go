package s2replay

import "testing"

// TestTrimIdleTrooperPath verifies that trailing identical (position,
// health_pct, yaw) runs exceeding 6 seconds are trimmed from CNPC_Trooper
// while short idle runs and CNPC_TrooperNeutral are preserved.
func TestTrimIdleTrooperPath(t *testing.T) {
	// Moving samples followed by 7 seconds of identical state (empty zipline capsule).
	var samples []EntitySample
	samples = append(samples,
		EntitySample{GameTime: 10.0, PositionX: 100, PositionY: 200, PositionZ: 50, Health: 300, MaxHealth: 300, FacingY: 90},
		EntitySample{GameTime: 10.5, PositionX: 150, PositionY: 200, PositionZ: 50, Health: 300, MaxHealth: 300, FacingY: 90},
	)
	for i := range 15 { // 11.0 .. 18.0 -> 7.0 s identical
		samples = append(samples, EntitySample{
			GameTime:  11.0 + float64(i)*0.5,
			PositionX: 200, PositionY: 200, PositionZ: 50,
			Health: 300, MaxHealth: 300, FacingY: 90,
		})
	}

	trimmed := TrimIdleTrooperPath("CNPC_Trooper", samples)
	if len(trimmed) != 2 {
		t.Fatalf("CNPC_Trooper >6s idle: got %d samples, want 2", len(trimmed))
	}

	// CNPC_TrooperNeutral is never trimmed even when idle for >6 s.
	neutral := TrimIdleTrooperPath(NeutralTrooperClass, samples)
	if len(neutral) != len(samples) {
		t.Fatalf("CNPC_TrooperNeutral trimmed: got %d, want %d", len(neutral), len(samples))
	}

	// A 6.0 s (not > 6 s) trailing run is preserved.
	shortIdle := samples[:2+13] // 11.0 .. 17.0 -> exactly 6.0 s
	kept := TrimIdleTrooperPath("CNPC_Trooper", shortIdle)
	if len(kept) != len(shortIdle) {
		t.Fatalf("CNPC_Trooper 6.0s idle trimmed: got %d, want %d", len(kept), len(shortIdle))
	}

	// A change in yaw or health percentage resets the trailing idle run.
	changed := append([]EntitySample(nil), samples...)
	changed[len(changed)-1].FacingY = 180
	if got := TrimIdleTrooperPath("CNPC_Trooper", changed); len(got) != len(changed) {
		t.Fatalf("CNPC_Trooper with yaw change trimmed: got %d, want %d", len(got), len(changed))
	}
}
