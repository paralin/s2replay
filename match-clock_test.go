package s2replay

import "testing"

// TestMatchClockUsesRulesAndPauseTicks distinguishes HUD time from demo duration.
func TestMatchClockUsesRulesAndPauseTicks(t *testing.T) {
	// Model recorded rules with an actual start, a prior pause, and a live pause.
	rules := newEntity(1, 1, &entityClass{name: "CCitadelGameRulesProxy", paths: map[string]namedPath{}})
	fields := []string{"m_flGameStartTime", "m_nTotalPausedTicks", "m_bGamePaused", "m_nPauseStartTick"}
	values := []any{float32(58.140625), uint32(64), false, uint32(63735)}
	for i, name := range fields {
		path := fieldPath{last: 0}
		path.path[0] = i
		rules.class.paths["m_pGameRules."+name] = namedPath{path: path, found: true}
		rules.state.set(path, values[i], 0)
	}
	clock := newClock()
	clock.SetInterval(1.0 / 64)
	clock.setTick(62000)
	clock.observeServerTick(63799, 62000)

	// A prior pause reduces elapsed time; a current pause freezes it at its start.
	for _, paused := range []bool{false, true} {
		rules.state.set(rules.class.paths["m_pGameRules.m_bGamePaused"].path, paused, 0)
		got, err := MatchClock(rules, clock)
		if err != nil {
			t.Fatal(err)
		}
		want := 937.71875
		if paused {
			want--
		}
		if got != want {
			t.Fatalf("paused=%t: match time %v, want %v", paused, got, want)
		}
	}

	// The parser's default interval and absent rules cannot invent a match clock.
	if _, err := MatchClock(rules, newClock()); err == nil {
		t.Fatal("unobserved network clock accepted")
	}
	if _, err := MatchClock(nil, clock); err == nil {
		t.Fatal("absent game rules accepted")
	}
}

// TestMatchTickFromUpdateAndServerStartTick verifies the unpaused match-tick
// formula using m_flMatchClockAtLastUpdate, m_nMatchClockUpdateTick, and
// CDemoFileHeader.server_start_tick, plus pause suppression.
func TestMatchTickFromUpdateAndServerStartTick(t *testing.T) {
	rules := newEntity(1, 1, &entityClass{name: "CCitadelGameRulesProxy", paths: map[string]namedPath{}})
	set := func(idx int, name string, val any) {
		fp := fieldPath{last: 0}
		fp.path[0] = idx
		rules.class.paths["m_pGameRules."+name] = namedPath{path: fp, found: true}
		rules.state.set(fp, val, 0)
	}
	// At server tick 10000, match clock was 120.0 s (= 7680 ticks at 64 Hz).
	set(0, "m_flMatchClockAtLastUpdate", float32(120.0))
	set(1, "m_nMatchClockUpdateTick", int32(10000))
	set(2, "m_bGamePaused", false)

	clock := newClock()
	clock.SetInterval(1.0 / 64.0)
	clock.SetServerStartTick(5000)
	// demo_tick=5100 -> demo_tick + server_start_tick = 10100 -> match_tick = 7680 + 10100 - 10000 + 1 = 7781.
	clock.setTick(5100)

	gotTick, unpaused, err := MatchTick(rules, clock)
	if err != nil || !unpaused || gotTick != 7781 {
		t.Fatalf("MatchTick unpaused: got (%d, %v, %v), want (7781, true, nil)", gotTick, unpaused, err)
	}
	gotSec, err := MatchClock(rules, clock)
	if err != nil || gotSec != float64(7781)/64.0 {
		t.Fatalf("MatchClock from update: got (%v, %v), want %v", gotSec, err, float64(7781)/64.0)
	}

	// Pause frames produce no match-time sample.
	set(2, "m_bGamePaused", true)
	_, unpaused, err = MatchTick(rules, clock)
	if err != nil || unpaused {
		t.Fatalf("MatchTick paused: got (unpaused=%v, err=%v), want (false, nil)", unpaused, err)
	}
}
