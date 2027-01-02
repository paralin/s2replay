package s2replay

import (
	"testing"

	"github.com/paralin/s2replay/protocol"
)

// TestDeadlockCoordFromCell verifies the cell-to-world reconstruction across the
// pre- and post-change coordinate bounds.
func TestDeadlockCoordFromCell(t *testing.T) {
	for _, tc := range []struct {
		cell, vec, maxCoord, want float32
	}{
		{32, 0, 16384, 0},                   // old origin at cell 32
		{64, 0, deadlockDefaultMaxCoord, 0}, // default origin at cell 64
		{64, 0, 32768, 0},                   // new origin at cell 64
		{10, 512, 16384, -10752},            // build-10854 minimap boundary
		{42, 512, 32768, -10752},            // build-10932 minimap boundary
		{66, 320, 32768, 1344},
	} {
		if got := deadlockCoordFromCell(tc.cell, tc.vec, tc.maxCoord); got != tc.want {
			t.Fatalf("cell %v vec %v maxCoord %v: got %v want %v",
				tc.cell, tc.vec, tc.maxCoord, got, tc.want)
		}
	}
}

// TestApplyServerInfoReadsMaxCoord verifies the server-announced coordinate bound
// is read from GameSessionConfiguration, and the default is kept when absent.
func TestApplyServerInfoReadsMaxCoord(t *testing.T) {
	maxCoord := float32(32768)
	p := &Parser{clock: newClock()}
	p.applyServerInfo(&protocol.CSVCMsg_ServerInfo{
		GameSessionConfig: &protocol.CSVCMsg_GameSessionConfiguration{MaxCoord: &maxCoord},
	})
	if p.maxCoord != 32768 {
		t.Fatalf("announced maxCoord: got %v want 32768", p.maxCoord)
	}

	// A replay without an announced bound keeps the default (cell 64 / 32768).
	p2 := &Parser{clock: newClock(), maxCoord: deadlockDefaultMaxCoord}
	p2.applyServerInfo(&protocol.CSVCMsg_ServerInfo{})
	if p2.maxCoord != deadlockDefaultMaxCoord {
		t.Fatalf("default maxCoord: got %v want %v", p2.maxCoord, deadlockDefaultMaxCoord)
	}
}

// TestCWorldOriginCellFallback verifies that CWorld (entity 0) with zero local
// offset sets per-axis origin cells when ServerInfo lacks max_coord.
func TestCWorldOriginCellFallback(t *testing.T) {
	worldClass := &entityClass{name: "CWorld", paths: map[string]namedPath{}}
	world := newEntity(0, 1, worldClass)
	setField := func(e *Entity, idx int, name string, val any) {
		fp := fieldPath{last: 0}
		fp.path[0] = idx
		e.class.paths[name] = namedPath{path: fp, found: true}
		e.state.set(fp, val, 1)
	}
	setField(world, 0, "CBodyComponent.m_skeletonInstance.m_vecOrigin.m_cellX", uint32(32))
	setField(world, 1, "CBodyComponent.m_skeletonInstance.m_vecOrigin.m_cellY", uint32(32))
	setField(world, 2, "CBodyComponent.m_skeletonInstance.m_vecOrigin.m_cellZ", uint32(32))
	setField(world, 3, "CBodyComponent.m_skeletonInstance.m_vecOrigin.m_vecX", float32(0))
	setField(world, 4, "CBodyComponent.m_skeletonInstance.m_vecOrigin.m_vecY", float32(0))
	setField(world, 5, "CBodyComponent.m_skeletonInstance.m_vecOrigin.m_vecZ", float32(0))

	p := &Parser{clock: newClock(), maxCoord: deadlockDefaultMaxCoord}
	p.observeWorldOrigin(world)
	cells, ok := p.OriginCells()
	if !ok || cells != [3]int32{32, 32, 32} {
		t.Fatalf("CWorld origin cells: got %v (ok=%v), want [32 32 32]", cells, ok)
	}
	if bounds := p.coordBounds(); bounds != [3]float32{16384, 16384, 16384} {
		t.Fatalf("coordBounds from CWorld: got %v, want [16384 16384 16384]", bounds)
	}

	// ServerInfo max_coord takes precedence over CWorld fallback.
	maxCoord := float32(32768)
	p.applyServerInfo(&protocol.CSVCMsg_ServerInfo{
		GameSessionConfig: &protocol.CSVCMsg_GameSessionConfiguration{MaxCoord: &maxCoord},
	})
	if bounds := p.coordBounds(); bounds != [3]float32{32768, 32768, 32768} {
		t.Fatalf("coordBounds with ServerInfo: got %v, want [32768 32768 32768]", bounds)
	}
}
