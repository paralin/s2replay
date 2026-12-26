package s2replay

import (
	"testing"

	"github.com/paralin/s2replay/protocol"
)

// TestReplacedEntityIsNotActive creates entity 5 twice without a delete between
// them, as the game does with its rules entity at the start of a match. A
// caller that kept the first one must see that it is no longer active.
func TestReplacedEntityIsNotActive(t *testing.T) {
	w, entry := rewriteFixture(t)
	p := &Parser{clock: newClock(), classIDBits: w.classIDBits, classesByID: w.classesByID, entities: map[int32]*Entity{}}
	create := func(tick, serial, count uint32) *Entity {
		var b, lengths bitAppender
		b.bits(5, 6) // index 5
		entry(&b, &lengths, true, serial, 0, count)
		msg := &protocol.CSVCMsg_PacketEntities{UpdatedEntries: ptrTo(int32(1)), EntityData: b.buf}
		if err := p.applyPacketEntities(tick, msg); err != nil {
			t.Fatal(err)
		}
		return p.FindEntity(5)
	}

	first := create(1, 20, 6)
	if first == nil || !first.Active() {
		t.Fatalf("first entity %+v, want it active", first)
	}
	second := create(2, 21, 7)
	if first.Active() {
		t.Fatal("the replaced entity still says that it is active")
	}
	if second == first || !second.Active() {
		t.Fatal("the new entity is not the active one")
	}
	if count, ok := second.UInt32("m_nCount"); !ok || count != 7 {
		t.Fatalf("new entity's count %d (ok=%v), want 7", count, ok)
	}
}
