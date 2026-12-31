package analysis

import (
	"testing"

	"github.com/paralin/s2replay"
)

// TestTimelineCastsAndFacing feeds a hero's facing, its ability uses and a
// trooper's position to the builder: the hero's yaw is its facing, movement
// and melee uses are left out, and a use by an unknown owner is dropped.
func TestTimelineCastsAndFacing(t *testing.T) {
	// Introduce a hero pawn that faces 90 degrees.
	b := newTimelineBuilder(nil, TimelineOptions{})
	b.acceptPawn(0, &s2replay.EntitySample{
		ClassName: "CCitadelPlayerPawn", Entity: 7, HasOwnerEntity: true, OwnerEntity: 3, HasHeroID: true, HeroID: 17,
		HasFacing: true, FacingY: 90,
	})

	// Use two abilities, a jump and an unowned ability.
	b.acceptAbilityCast(10, 0, &s2replay.AbilityCastEvent{OwnerEntity: 7, ClassName: "CCitadel_Ability_Fireball", SubclassID: 55})
	b.acceptAbilityCast(11, 0, &s2replay.AbilityCastEvent{OwnerEntity: 7, ClassName: "CCitadel_Ability_Jump"})
	b.acceptAbilityCast(12, 0, &s2replay.AbilityCastEvent{OwnerEntity: 7, ClassName: "CCitadel_Ability_Melee_Base"})
	b.acceptAbilityCast(13, 0, &s2replay.AbilityCastEvent{OwnerEntity: 99, ClassName: "CCitadel_Ability_Fireball"})
	b.acceptTrooper(14, &s2replay.EntitySample{Entity: 200, EntitySerial: 4, Team: 2, HasPosition: true, PositionX: 5, PositionY: 6})

	// Check what the builder kept.
	if yaw := b.byPawn[7].frame.yaw; yaw != 90 {
		t.Fatalf("yaw = %v, want the facing 90", yaw)
	}
	if casts := b.abilityCasts; len(casts) != 1 || casts[0].cast.GetClassName() != "CCitadel_Ability_Fireball" || casts[0].cast.GetAbilityId() != 55 || casts[0].cast.GetSeconds() != 10 {
		t.Fatalf("ability casts = %v, want the one fireball", casts)
	}
	if tr := b.out.GetTroopers(); len(tr) != 1 || tr[0].GetEntity() != 200 || tr[0].GetX() != 5 || tr[0].GetTeam() != 2 {
		t.Fatalf("troopers = %v", tr)
	}
}

// TestQuietAbilityClasses checks that every shared movement and melee class is
// skipped while hero abilities with similar names are counted.
func TestQuietAbilityClasses(t *testing.T) {
	// List every shared class and the hero abilities whose names overlap.
	cases := []struct {
		className string
		counted   bool
	}{
		{"CCitadel_Ability_Dash", false},
		{"CCitadel_Ability_Jump", false},
		{"CCitadel_Ability_Slide", false},
		{"CCitadel_Ability_Melee_Base", false},
		{"CCitadel_Ability_MeleeParry", false},
		{"CCitadel_Ability_HoldMelee", false},
		{"CCitadel_Ability_ZipLine", false},
		{"CCitadel_Ability_ZipLine_Boost", false},
		{"CCitadel_Ability_Mantle", false},
		{"CCitadel_Ability_Sprint", false},
		{"CCitadel_Ability_ClimbRope", false},
		{"CCitadel_Ability_Climb_Rope", false},
		{"CCitadel_Ability_SnakeDash", true},
		{"CCitadel_Ability_Baba_BenchMelee", false},
		{"CCitadel_Ability_FlameDash", true},
		{"CCitadel_Ability_NanoDash", true},
		{"CCitadel_Ability_ShivDash", true},
		{"CCitadel_Ability_PowerJump", true},
		{"CCitadel_Ability_Dash_Custom", true},
	}

	// Feed each class to a fresh builder and check whether it is recorded.
	for _, tc := range cases {
		t.Run(tc.className, func(t *testing.T) {
			if gotQuiet := isQuietAbilityClass(tc.className); gotQuiet == tc.counted {
				t.Fatalf("isQuietAbilityClass(%s) = %v, want %v", tc.className, gotQuiet, !tc.counted)
			}
			b := newTimelineBuilder(&s2replay.Parser{}, TimelineOptions{})
			b.acceptPawn(0, &s2replay.EntitySample{
				ClassName: "CCitadelPlayerPawn", Entity: 7, HasOwnerEntity: true, OwnerEntity: 3, HasHeroID: true, HeroID: 17,
			})
			b.acceptAbilityCast(10, 50, &s2replay.AbilityCastEvent{OwnerEntity: 7, ClassName: tc.className, SubclassID: 42})
			got := len(b.abilityCasts) == 1
			if got != tc.counted {
				t.Fatalf("%s counted = %v, want %v", tc.className, got, tc.counted)
			}
		})
	}
}
