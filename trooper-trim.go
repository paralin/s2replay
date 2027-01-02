package s2replay

// NeutralTrooperClass is the entity class for jungle creeps, which stand idle
// at camps and must never be trimmed.
const NeutralTrooperClass = "CNPC_TrooperNeutral"

// TrooperIdleTrimSeconds is the duration threshold above which a trailing
// identical (position, health_pct, yaw) run on CNPC_Trooper is trimmed as an
// empty zipline capsule.
const TrooperIdleTrimSeconds = 6.0

// TrimIdleTrooperPath trims trailing identical (position, health_pct, yaw)
// samples from a CNPC_Trooper path whenever the final state repeats for
// strictly more than TrooperIdleTrimSeconds (6 s). CNPC_TrooperNeutral and
// other classes are returned unchanged because jungle creeps stand idle.
func TrimIdleTrooperPath(className string, samples []EntitySample) []EntitySample {
	if className != laneTrooperClass || len(samples) < 2 {
		return samples
	}
	last := len(samples) - 1
	runStart := last
	for runStart > 0 && sameTrooperState(samples[runStart-1], samples[last]) {
		runStart--
	}
	if samples[last].GameTime-samples[runStart].GameTime > TrooperIdleTrimSeconds {
		return samples[:runStart]
	}
	return samples
}

// sameTrooperState reports whether two trooper samples share identical
// position, health percentage, and yaw.
func sameTrooperState(a, b EntitySample) bool {
	if a.PositionX != b.PositionX || a.PositionY != b.PositionY || a.PositionZ != b.PositionZ {
		return false
	}
	if trooperHealthPct(a) != trooperHealthPct(b) {
		return false
	}
	return a.FacingY == b.FacingY
}

// trooperHealthPct returns a trooper sample's health fraction, or 0 when max health is non-positive.
func trooperHealthPct(s EntitySample) float32 {
	if s.MaxHealth <= 0 {
		return 0
	}
	return s.Health / s.MaxHealth
}
