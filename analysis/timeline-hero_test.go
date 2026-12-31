package analysis

import (
	"testing"

	"github.com/paralin/s2replay"
	"github.com/paralin/s2replay/protocol"
)

// heroBuilder returns a timeline builder with two players, whose controllers
// are entities 1 and 2.
func heroBuilder() (*timelineBuilder, *timelinePlayer, *timelinePlayer) {
	b := newTimelineBuilder(&s2replay.Parser{}, TimelineOptions{})
	return b, b.player(1), b.player(2)
}

// change is one change to a player's souls. A user below zero is one the game
// does not name.
func change(user, source, delta int32, after uint32) *protocol.CCitadelUserMessage_CurrencyChanged {
	return &protocol.CCitadelUserMessage_CurrencyChanged{Userid: &user, CurrencySource: &source, Delta: &delta, NewValue: &after}
}

// TestCurrencyNamesItsPlayer checks that a change goes to the player it names,
// that one it names nobody for goes to the only player whose souls it fits, and
// that one fitting several players goes to none.
func TestCurrencyNamesItsPlayer(t *testing.T) {
	b, first, second := heroBuilder()
	b.acceptCurrency(1, change(0, 14, 500, 500))
	b.acceptCurrency(2, change(1, 14, 700, 700))
	b.acceptCurrency(3, change(-1, 11, 100, 800))
	b.acceptCurrency(4, change(0, 14, 300, 800))
	b.acceptCurrency(5, change(-1, 11, 50, 850))
	b.acceptCurrency(6, change(1, 14, 0, 800))

	want := []struct {
		player *timelinePlayer
		amount int32
	}{{first, 500}, {second, 700}, {second, 100}, {first, 300}}
	if len(b.incomes) != len(want) {
		t.Fatalf("%d changes recorded, want %d", len(b.incomes), len(want))
	}
	for i, w := range want {
		if got := b.incomes[i]; got.player != w.player || got.income.GetAmount() != w.amount {
			t.Errorf("change %d: %d souls to controller %d, want %d to %d", i, got.income.GetAmount(), got.player.controller, w.amount, w.player.controller)
		}
	}
}

// TestFarmKillsCountTheLastHit checks that a trooper counts once, for the hero
// who damaged it last, and not when something else damaged it after the hero.
func TestFarmKillsCountTheLastHit(t *testing.T) {
	b, first, second := heroBuilder()
	b.byPawn[11], b.byPawn[12] = first, second
	hit := func(attacker, victim int32, class uint32) {
		b.acceptDamage(1, 64, &s2replay.DamageEvent{Attacker: attacker, Victim: victim, VictimClass: class, Damage: 10})
	}
	hit(11, 100, trooperClass)
	hit(12, 100, trooperClass)
	hit(11, 101, trooperClass)
	hit(90, 101, trooperClass)
	hit(11, 102, neutralClass)

	// The parser holds none of them any more, so all three have died.
	b.countFarmKills(1.5)
	b.countFarmKills(2)
	total := func(column []int32) (n int32) {
		for _, v := range column {
			n += v
		}
		return n
	}
	got := [4]int32{total(first.row.TrooperKills), total(second.row.TrooperKills), total(first.row.NeutralKills), total(second.row.NeutralKills)}
	if want := [4]int32{0, 1, 1, 0}; got != want {
		t.Errorf("trooper and neutral kills %v, want %v", got, want)
	}
}

// TestBulletHitsCountShots checks that the pellets of one shot count once, and
// that neither an ability's bullets nor other damage count.
func TestBulletHitsCountShots(t *testing.T) {
	b, pl, _ := heroBuilder()
	pl.watch.guns = []uint32{7, 8}
	for _, hit := range []struct {
		tick    uint32
		ability uint32
		kind    int32
	}{{10, 7, bulletDamage}, {10, 7, bulletDamage}, {11, 8, bulletDamage}, {12, 9, bulletDamage}, {13, 7, bulletDamage + 1}} {
		b.acceptBullet(pl, hit.tick, &s2replay.DamageEvent{AbilityID: hit.ability, CitadelDamageType: hit.kind})
	}
	if pl.watch.hits != 2 {
		t.Errorf("%d hits, want 2", pl.watch.hits)
	}
}

// TestDashCountsOnce checks that a dash counts once however many samples show
// it, at the time it started, and that a time from before the hero was watched
// is no dash.
func TestDashCountsOnce(t *testing.T) {
	b, pl, _ := heroBuilder()
	const kind = TimelineDashKind_TIMELINE_DASH_KIND_GROUND
	var last float32
	b.acceptDash(pl, kind, 90, &last, 10, 110, true)
	b.acceptDash(pl, kind, 110.25, &last, 10.5, 110.5, true)
	b.acceptDash(pl, kind, 110.25, &last, 11, 111, true)
	if len(b.dashes) != 1 || b.dashes[0].dash.GetSeconds() != 10.25 {
		t.Fatalf("dashes %v, want one at 10.25", b.dashes)
	}
}

// TestStaminaCountsEachChange checks that a change to a hero's stamina counts
// once however many samples show it, at the time the hero's entity stamps on it.
func TestStaminaCountsEachChange(t *testing.T) {
	// Show one change twice, then another, then a sample without stamina.
	b, pl, _ := heroBuilder()
	for _, s := range []*s2replay.EntitySample{
		{StaminaLatchTime: 109.5, StaminaLatchValue: 2, HasStaminaLatchTime: true, HasStaminaLatchValue: true},
		{StaminaLatchTime: 109.5, StaminaLatchValue: 2, HasStaminaLatchTime: true, HasStaminaLatchValue: true},
		{StaminaLatchTime: 110, StaminaLatchValue: 1.25, HasStaminaLatchTime: true, HasStaminaLatchValue: true},
		{},
	} {
		if pl.watch.staminaChanged(s) {
			b.acceptStamina(pl, 50, 110, true)
		}
	}
	if len(b.stamina) != 2 {
		t.Fatalf("%d changes, want 2", len(b.stamina))
	}

	// Check when they happened and what was left.
	for i, want := range [][2]float64{{49.5, 2}, {50, 1.25}} {
		if got := b.stamina[i].stamina; got.GetSeconds() != want[0] || float64(got.GetBars()) != want[1] {
			t.Errorf("change %d at %v with %v bars, want %v", i, got.GetSeconds(), got.GetBars(), want)
		}
	}
}
