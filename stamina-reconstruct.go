package s2replay

import (
	"math"
	"slices"
)

// StaminaLatchKind classifies why the server emitted a stamina latch.
type StaminaLatchKind uint8

const (
	// StaminaLatchSpent marks a latch emitted when the hero spent one charge.
	StaminaLatchSpent StaminaLatchKind = iota
	// StaminaLatchRetimed marks a latch emitted on the preceding tick to update
	// the regeneration rate without spending a charge.
	StaminaLatchRetimed
	// StaminaLatchRespawned marks a latch emitted when the hero transitioned
	// from dead to alive.
	StaminaLatchRespawned
)

const (
	// maxStaminaRegenPerTick caps reconstructed stamina regeneration at 0.01 charges/tick.
	maxStaminaRegenPerTick = 0.01
	// staminaWholeTolerance is the epsilon used to detect whole-number pre-spend charges.
	staminaWholeTolerance = 0.001
	// staminaRegenWindow is the half-width in latches for the median usual_regen window.
	staminaRegenWindow = 5
	// staminaCapAllowance is the tolerance when checking whether a Spent cap is reachable.
	staminaCapAllowance = 0.05
	// minStaminaMax and maxStaminaMax bound candidate maximum stamina charges.
	minStaminaMax = 1
	maxStaminaMax = 25
)

// StaminaLatchInput is one raw m_ResourceStamina observation on a hero pawn.
type StaminaLatchInput struct {
	// GameTick is the unpaused game tick: frame_tick + server_start_tick - m_nTotalPausedTicks.
	GameTick int64
	// LatchTime is m_flLatchTime in unpaused game seconds.
	LatchTime float32
	// LatchValue is m_flLatchValue (stamina charges at LatchTime).
	LatchValue float32
	// WasAlive reports whether the hero was alive immediately before this observation.
	WasAlive bool
	// Health is the hero's health at this observation.
	Health float32
}

// StaminaSegment is the reconstructed stamina state starting at one latch and
// extending until the next latch.
type StaminaSegment struct {
	// Kind is the classified reason for this latch.
	Kind StaminaLatchKind
	// GameTick is the unpaused game tick when the latch was observed.
	GameTick int64
	// LatchTick is round(m_flLatchTime / tick_interval).
	LatchTick int64
	// Charges is m_flLatchValue at LatchTick.
	Charges float64
	// RegenPerTick is the reconstructed linear regeneration rate in charges per tick.
	RegenPerTick float64
	// MaxStamina is the reconstructed maximum stamina charges (1..=25), or 0 when unknown.
	MaxStamina int32
	// HasMaxStamina reports whether MaxStamina was reconstructed from observed caps.
	HasMaxStamina bool
}

// staminaInterval holds intermediate per-interval measurements between latches i and i+1.
type staminaInterval struct {
	// before is the pre-spend charge count right before latch i+1.
	before float64
	// regenTicks is the number of regeneration ticks between latches i and i+1.
	regenTicks int64
	// maybeFull reports whether charges likely capped on a whole number before latch i+1.
	maybeFull bool
	// measured is the directly measured regen rate (charges/tick) when not capped or respawned.
	measured float64
	// hasMeasured reports whether measured is valid.
	hasMeasured bool
}

// staminaMaxMark records one candidate maximum stamina observation at a latch index.
type staminaMaxMark struct {
	// latchIndex is the index of the latch where the cap was observed.
	latchIndex int
	// max is the candidate maximum stamina in 1..=25.
	max int32
}

// ClassifyStaminaLatch classifies a latch observation into Respawned, Retimed, or Spent.
func ClassifyStaminaLatch(gameTick, latchTick int64, wasAlive bool, health float32) StaminaLatchKind {
	if !wasAlive && health > 0 {
		return StaminaLatchRespawned
	}
	if gameTick-latchTick == 1 {
		return StaminaLatchRetimed
	}
	return StaminaLatchSpent
}

// ReconstructStamina reconstructs per-latch regeneration rate (charges/tick)
// and maximum stamina from a hero's m_ResourceStamina latch stream.
func ReconstructStamina(latches []StaminaLatchInput, tickInterval float64) []StaminaSegment {
	// Reject empty streams or invalid tick intervals.
	n := len(latches)
	if n == 0 || tickInterval <= 0 || math.IsNaN(tickInterval) || math.IsInf(tickInterval, 0) {
		return nil
	}

	// Step 1 & 2: convert latch times to ticks and classify each latch.
	segs := make([]StaminaSegment, n)
	for i, in := range latches {
		latchTick := int64(math.Round(float64(in.LatchTime) / tickInterval))
		segs[i] = StaminaSegment{
			Kind:      ClassifyStaminaLatch(in.GameTick, latchTick, in.WasAlive, in.Health),
			GameTick:  in.GameTick,
			LatchTick: latchTick,
			Charges:   float64(in.LatchValue),
		}
	}
	if n == 1 {
		return segs
	}

	// Step 3, 4 & 5a: compute pre-spend charges, regen ticks, full-cap flags, and measured rates.
	intervals := make([]staminaInterval, n-1)
	allMeasured := make([]float64, 0, n-1)
	for i := range n - 1 {
		from, to := segs[i], segs[i+1]
		before := to.Charges
		dt := to.LatchTick - from.LatchTick
		if to.Kind == StaminaLatchSpent {
			before += 1.0
			dt -= 1
		}
		regenTicks := max(dt, int64(0))
		rounded := math.Round(before)
		maybeFull := math.Abs(before-rounded) < staminaWholeTolerance &&
			math.Abs(before-from.Charges) >= staminaWholeTolerance
		iv := staminaInterval{
			before:     before,
			regenTicks: regenTicks,
			maybeFull:  maybeFull,
		}
		gained := before - from.Charges
		if !maybeFull && to.Kind != StaminaLatchRespawned && regenTicks > 0 &&
			gained >= 0 && gained <= maxStaminaRegenPerTick*float64(regenTicks) {
			iv.measured = gained / float64(regenTicks)
			iv.hasMeasured = true
			allMeasured = append(allMeasured, iv.measured)
		}
		intervals[i] = iv
	}
	globalMedian := medianFloat64(allMeasured)

	// Step 5b & 5c: compute ±5-latch median usual_regen and per-segment regen rates.
	usualRegen := make([]float64, n)
	window := make([]float64, 0, 2*staminaRegenWindow+1)
	for i := range n {
		window = window[:0]
		lo := max(0, i-staminaRegenWindow)
		hi := min(n-2, i+staminaRegenWindow)
		for j := lo; j <= hi; j++ {
			if intervals[j].hasMeasured {
				window = append(window, intervals[j].measured)
			}
		}
		if len(window) > 0 {
			usualRegen[i] = medianFloat64(window)
		} else {
			usualRegen[i] = globalMedian
		}
	}
	for i := range n - 1 {
		iv := intervals[i]
		if iv.maybeFull && iv.regenTicks > 0 {
			needed := (iv.before - segs[i].Charges) / float64(iv.regenTicks)
			segs[i].RegenPerTick = min(maxStaminaRegenPerTick, max(usualRegen[i], needed))
		} else if iv.hasMeasured {
			segs[i].RegenPerTick = iv.measured
		} else {
			segs[i].RegenPerTick = usualRegen[i]
		}
	}
	segs[n-1].RegenPerTick = usualRegen[n-1]

	// Step 6a: collect candidate maximum stamina marks from full-cap intervals.
	marks := make([]staminaMaxMark, 0, n-1)
	for i := range n - 1 {
		iv := intervals[i]
		if !iv.maybeFull {
			continue
		}
		to := segs[i+1]
		accept := to.Kind == StaminaLatchRetimed ||
			(to.Kind == StaminaLatchSpent && iv.before <= segs[i].Charges+usualRegen[i]*float64(iv.regenTicks)+staminaCapAllowance)
		if !accept {
			continue
		}
		cand := int32(math.Round(iv.before))
		if cand >= minStaminaMax && cand <= maxStaminaMax {
			marks = append(marks, staminaMaxMark{latchIndex: i + 1, max: cand})
		}
	}

	// Step 6b: discard lone interior outliers where marks[i-1].max == marks[i+1].max != marks[i].max.
	filtered := make([]staminaMaxMark, 0, len(marks))
	for i, m := range marks {
		if i > 0 && i < len(marks)-1 && marks[i-1].max == marks[i+1].max && m.max != marks[i-1].max {
			continue
		}
		filtered = append(filtered, m)
	}
	if len(filtered) == 0 {
		return segs
	}

	// Step 6c: apply each new maximum retroactively from the last Retimed latch before it.
	type transition struct {
		start int
		max   int32
	}
	transitions := []transition{{start: 0, max: filtered[0].max}}
	for _, m := range filtered[1:] {
		if m.max == transitions[len(transitions)-1].max {
			continue
		}
		start := m.latchIndex
		for r := m.latchIndex; r >= 0; r-- {
			if segs[r].Kind == StaminaLatchRetimed {
				start = r
				break
			}
		}
		if start <= transitions[len(transitions)-1].start {
			transitions[len(transitions)-1].max = m.max
			continue
		}
		transitions = append(transitions, transition{start: start, max: m.max})
	}
	for tIdx, tr := range transitions {
		end := n
		if tIdx+1 < len(transitions) {
			end = transitions[tIdx+1].start
		}
		for i := tr.start; i < end; i++ {
			segs[i].MaxStamina = tr.max
			segs[i].HasMaxStamina = true
		}
	}
	return segs
}

// StaminaAtTick evaluates the interpolated stamina charges at unpaused gameTick.
func (s StaminaSegment) StaminaAtTick(gameTick int64) float64 {
	dt := max(gameTick-s.LatchTick, int64(0))
	val := s.Charges + s.RegenPerTick*float64(dt)
	if s.HasMaxStamina && val > float64(s.MaxStamina) {
		return float64(s.MaxStamina)
	}
	return val
}

// medianFloat64 returns the median of vals without mutating the caller's order.
func medianFloat64(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	buf := slices.Clone(vals)
	slices.Sort(buf)
	mid := len(buf) / 2
	if len(buf)%2 == 1 {
		return buf[mid]
	}
	return 0.5 * (buf[mid-1] + buf[mid])
}
