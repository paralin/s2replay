package s2replay

import (
	"math"
	"testing"
)

// TestReadObjectiveTimersAndHelpers verifies Mid Boss, Rejuvenator, Unstable
// Rift, and jungle camp timer decoding plus clock-domain and spawner helpers.
func TestReadObjectiveTimersAndHelpers(t *testing.T) {
	rules := jumpTestEntity(1, 1, map[string]any{
		"m_pGameRules.m_tNextMidBossSpawnTime":             float32(600.0),
		"m_pGameRules.m_iAmberRejuvCount":                  int32(3),
		"m_pGameRules.m_tAmberRejuvExpireTime":             float32(820.5),
		"m_pGameRules.m_iSapphireRejuvCount":               int32(2),
		"m_pGameRules.m_timeKothCashInStarted":             float32(900.0),
		"m_pGameRules.m_timeKothGiveUp":                    float32(960.0),
		"m_pGameRules.m_nKothScoringTeam":                  int32(2),
		"m_pGameRules.m_vKothCashInCurrentLocation":        []float32{100, -200, 300},
		"m_pGameRules.m_vecNeutralCampNextSpawnTimes":      uint32(2),
		"m_pGameRules.m_vecNeutralCampNextSpawnTimes.0000": float32(-1.0),
		"m_pGameRules.m_vecNeutralCampNextSpawnTimes.0001": float32(450.0),
		"m_pGameRules.m_vecNeutralCampTimerOrigins.0000":   []float32{10, 20, 30},
		"m_pGameRules.m_vecNeutralCampTimerOrigins.0001":   []float32{40, 50, 60},
		"m_pGameRules.m_vecNeutralCampTimerIsMidBoss.0000": false,
		"m_pGameRules.m_vecNeutralCampTimerIsMidBoss.0001": true,
	})
	rules.class.name = "CCitadelGameRulesProxy"
	rules.active = true

	timers, ok := ReadObjectiveTimers(rules)
	if !ok {
		t.Fatal("ReadObjectiveTimers returned false")
	}
	if !timers.HasMidBossNextSpawnTime || timers.MidBossNextSpawnTime != 600.0 {
		t.Fatalf("MidBossNextSpawnTime: got %v (%v), want 600", timers.MidBossNextSpawnTime, timers.HasMidBossNextSpawnTime)
	}
	if !timers.HasAmberRejuvCount || timers.AmberRejuvCount != 3 || !timers.HasAmberRejuvExpireTime || timers.AmberRejuvExpireTime != 820.5 {
		t.Fatalf("Amber rejuv: %+v", timers)
	}
	// Sapphire intentionally lacks m_tSapphireRejuvExpireTime (pre-June-2026 replay).
	if !timers.HasSapphireRejuvCount || timers.SapphireRejuvCount != 2 || timers.HasSapphireRejuvExpireTime {
		t.Fatalf("Sapphire rejuv: %+v", timers)
	}
	if !RejuvenatorActive(timers.AmberRejuvCount, timers.AmberRejuvExpireTime, timers.HasAmberRejuvExpireTime, 800.0) {
		t.Fatal("Amber rejuv should be active before expire time")
	}
	if RejuvenatorActive(timers.AmberRejuvCount, timers.AmberRejuvExpireTime, timers.HasAmberRejuvExpireTime, 825.0) {
		t.Fatal("Amber rejuv should be inactive after expire time")
	}
	if !RejuvenatorActive(timers.SapphireRejuvCount, timers.SapphireRejuvExpireTime, timers.HasSapphireRejuvExpireTime, 9999.0) {
		t.Fatal("Pre-June-2026 rejuv without expire time should stay active while count > 0")
	}

	if !timers.HasKothScoringTeam || timers.KothScoringTeam != 2 || !timers.HasKothCashInLocation || timers.KothCashInLocation != [3]float32{100, -200, 300} {
		t.Fatalf("Unstable Rift fields: %+v", timers)
	}
	if len(timers.NeutralCamps) != 2 {
		t.Fatalf("NeutralCamps len: got %d, want 2", len(timers.NeutralCamps))
	}
	if !timers.NeutralCamps[0].Alive || timers.NeutralCamps[0].IsMidBoss || timers.NeutralCamps[0].Origin != [3]float32{10, 20, 30} {
		t.Fatalf("camp 0: %+v", timers.NeutralCamps[0])
	}
	if timers.NeutralCamps[1].Alive || !timers.NeutralCamps[1].IsMidBoss || timers.NeutralCamps[1].NextSpawnTime != 450.0 {
		t.Fatalf("camp 1: %+v", timers.NeutralCamps[1])
	}

	// Mid Boss respawn schedule: 420 / 360 / 300.
	if MidBossRespawnSeconds(1) != 420 || MidBossRespawnSeconds(2) != 360 || MidBossRespawnSeconds(3) != 300 || MidBossRespawnSeconds(5) != 300 {
		t.Fatalf("unexpected MidBossRespawnSeconds")
	}
	// Clock-domain conversion.
	if got := UnpausedGameTimeToMatchTime(120.0, 200.0, 260.0); math.Abs(got-180.0) > 1e-6 {
		t.Fatalf("UnpausedGameTimeToMatchTime: got %v, want 180", got)
	}
	// First Rift spawner quirk.
	if KothSpawnerPositionValid(0, false) || !KothSpawnerPositionValid(0, true) || !KothSpawnerPositionValid(1, false) {
		t.Fatalf("unexpected KothSpawnerPositionValid behavior")
	}
}
