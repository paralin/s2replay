package s2replay

// KothSpawnerClass is the entity class for the Unstable Rift spawner marker.
// It spawns 80 seconds before a Rift opens; the first spawner of a match does
// not carry its real world position on initial creation and receives it on the
// next full-packet resend.
const KothSpawnerClass = "CCitadelItemKothSpawner"

// ObjectiveTimers holds objective timer state read from CCitadelGameRulesProxy.
// Fields split across two clock domains:
//   - Match time: MidBossNextSpawnTime, NeutralCamps[].NextSpawnTime
//   - Unpaused game time: Rejuvenator expire times, Unstable Rift timestamps
type ObjectiveTimers struct {
	// MidBossNextSpawnTime is m_tNextMidBossSpawnTime in match seconds.
	// It retains its previous value while Mid Boss is alive.
	MidBossNextSpawnTime float32
	// HasMidBossNextSpawnTime reports whether m_tNextMidBossSpawnTime was present.
	HasMidBossNextSpawnTime bool

	// AmberRejuvCount is m_iAmberRejuvCount (Hidden King team).
	AmberRejuvCount int32
	// HasAmberRejuvCount reports whether m_iAmberRejuvCount was present.
	HasAmberRejuvCount bool
	// AmberRejuvExpireTime is m_tAmberRejuvExpireTime in unpaused game seconds.
	// Absent in replays through June 2026.
	AmberRejuvExpireTime float32
	// HasAmberRejuvExpireTime reports whether m_tAmberRejuvExpireTime was present.
	HasAmberRejuvExpireTime bool

	// SapphireRejuvCount is m_iSapphireRejuvCount (Archmother team).
	SapphireRejuvCount int32
	// HasSapphireRejuvCount reports whether m_iSapphireRejuvCount was present.
	HasSapphireRejuvCount bool
	// SapphireRejuvExpireTime is m_tSapphireRejuvExpireTime in unpaused game seconds.
	// Absent in replays through June 2026.
	SapphireRejuvExpireTime float32
	// HasSapphireRejuvExpireTime reports whether m_tSapphireRejuvExpireTime was present.
	HasSapphireRejuvExpireTime bool

	// KothCashInStarted is m_timeKothCashInStarted in unpaused game seconds.
	KothCashInStarted float32
	// HasKothCashInStarted reports whether m_timeKothCashInStarted was present.
	HasKothCashInStarted bool
	// KothGiveUp is m_timeKothGiveUp in unpaused game seconds (unset until a hero
	// enters, then counts down 60 s).
	KothGiveUp float32
	// HasKothGiveUp reports whether m_timeKothGiveUp was present.
	HasKothGiveUp bool
	// KothScoringTeam is m_nKothScoringTeam (-1 while open, 2 or 3 when won).
	KothScoringTeam int32
	// HasKothScoringTeam reports whether m_nKothScoringTeam was present.
	HasKothScoringTeam bool
	// KothCashInLocation is m_vKothCashInCurrentLocation in world coordinates.
	KothCashInLocation [3]float32
	// HasKothCashInLocation reports whether m_vKothCashInCurrentLocation was present.
	HasKothCashInLocation bool

	// NeutralCamps holds the parallel jungle camp timer slots in match seconds.
	// Note: 44 of 51 camps spawn within 1.5 s of NextSpawnTime while 7 camps
	// rarely or never match their timer.
	NeutralCamps []NeutralCampTimer
}

// NeutralCampTimer describes one neutral camp slot from CCitadelGameRules's
// parallel timer arrays.
type NeutralCampTimer struct {
	// Origin is the camp world position from m_vecNeutralCampTimerOrigins.
	Origin [3]float32
	// NextSpawnTime is m_vecNeutralCampNextSpawnTimes in match seconds (-1 while alive).
	NextSpawnTime float32
	// IsMidBoss is m_vecNeutralCampTimerIsMidBoss for this slot.
	IsMidBoss bool
	// Alive reports whether the camp is currently alive (NextSpawnTime < 0).
	Alive bool
}

// ReadObjectiveTimers extracts Mid Boss, Rejuvenator, Unstable Rift, and
// neutral camp timer fields from a CCitadelGameRulesProxy entity.
func ReadObjectiveTimers(rules *Entity) (ObjectiveTimers, bool) {
	if rules == nil || !rules.active || rules.class == nil || rules.class.name != "CCitadelGameRulesProxy" {
		return ObjectiveTimers{}, false
	}
	var out ObjectiveTimers

	// Mid Boss timer (match time).
	out.MidBossNextSpawnTime, out.HasMidBossNextSpawnTime = rules.Float32("m_pGameRules.m_tNextMidBossSpawnTime")

	// Rejuvenator counts and optional expiration timestamps (unpaused game time).
	out.AmberRejuvCount, out.HasAmberRejuvCount = rules.Int32("m_pGameRules.m_iAmberRejuvCount")
	out.AmberRejuvExpireTime, out.HasAmberRejuvExpireTime = rules.Float32("m_pGameRules.m_tAmberRejuvExpireTime")
	out.SapphireRejuvCount, out.HasSapphireRejuvCount = rules.Int32("m_pGameRules.m_iSapphireRejuvCount")
	out.SapphireRejuvExpireTime, out.HasSapphireRejuvExpireTime = rules.Float32("m_pGameRules.m_tSapphireRejuvExpireTime")

	// Unstable Rift / KOTH fields (unpaused game time).
	out.KothCashInStarted, out.HasKothCashInStarted = rules.Float32("m_pGameRules.m_timeKothCashInStarted")
	out.KothGiveUp, out.HasKothGiveUp = rules.Float32("m_pGameRules.m_timeKothGiveUp")
	out.KothScoringTeam, out.HasKothScoringTeam = rules.Int32("m_pGameRules.m_nKothScoringTeam")
	if v, ok := rules.Get("m_pGameRules.m_vKothCashInCurrentLocation").([]float32); ok && len(v) >= 3 {
		out.KothCashInLocation = [3]float32{v[0], v[1], v[2]}
		out.HasKothCashInLocation = true
	}

	// Parallel neutral camp timer arrays (match time).
	if count, ok := rules.UInt32("m_pGameRules.m_vecNeutralCampNextSpawnTimes"); ok && count > 0 {
		out.NeutralCamps = make([]NeutralCampTimer, 0, count)
		for i := range int(count) {
			idx := padFieldIndex(i)
			spawnTime, hasSpawn := rules.Float32("m_pGameRules.m_vecNeutralCampNextSpawnTimes." + idx)
			if !hasSpawn {
				spawnTime = -1
			}
			var origin [3]float32
			if v, ok := rules.Get("m_pGameRules.m_vecNeutralCampTimerOrigins." + idx).([]float32); ok && len(v) >= 3 {
				origin = [3]float32{v[0], v[1], v[2]}
			}
			isMidBoss := false
			if b, ok := rules.Bool("m_pGameRules.m_vecNeutralCampTimerIsMidBoss." + idx); ok {
				isMidBoss = b
			} else if u, ok := rules.UInt32("m_pGameRules.m_vecNeutralCampTimerIsMidBoss." + idx); ok {
				isMidBoss = u != 0
			}
			out.NeutralCamps = append(out.NeutralCamps, NeutralCampTimer{
				Origin:        origin,
				NextSpawnTime: spawnTime,
				IsMidBoss:     isMidBoss,
				Alive:         spawnTime < 0,
			})
		}
	}
	return out, true
}

// MidBossRespawnSeconds returns the empirical Mid Boss respawn delay in
// seconds after killNumber (1-based): 420 s after the first kill, 360 s after
// the second, and 300 s after every subsequent kill.
func MidBossRespawnSeconds(killNumber int) float64 {
	switch {
	case killNumber <= 1:
		return 420
	case killNumber == 2:
		return 360
	default:
		return 300
	}
}

// RejuvenatorActive reports whether a team's Rejuvenator buff is active at
// unpausedGameTimeS. Replays through June 2026 omit expiration timestamps;
// when hasExpireTime is false, count > 0 alone indicates an active buff.
func RejuvenatorActive(count int32, expireTime float32, hasExpireTime bool, unpausedGameTimeS float64) bool {
	if count <= 0 {
		return false
	}
	if !hasExpireTime || expireTime <= 0 {
		return true
	}
	return unpausedGameTimeS < float64(expireTime)
}

// UnpausedGameTimeToMatchTime converts a target unpaused game-time timestamp
// into match time given the current match and unpaused game times.
func UnpausedGameTimeToMatchTime(matchTimeS, unpausedGameTimeS, targetGameTimeS float64) float64 {
	return matchTimeS + (targetGameTimeS - unpausedGameTimeS)
}

// KothSpawnerPositionValid reports whether a CCitadelItemKothSpawner's world
// position can be trusted. The first spawner of a match (spawnerIndex == 0)
// omits its true world position on initial creation until resent in the next
// full packet.
func KothSpawnerPositionValid(spawnerIndex int, resentInFullPacket bool) bool {
	if spawnerIndex == 0 {
		return resentInFullPacket
	}
	return true
}
