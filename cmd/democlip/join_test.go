package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	s2replay "github.com/paralin/s2replay"
	"github.com/paralin/s2replay/protocol"
)

// packet encodes one demo packet holding one net message.
func packet(t *testing.T, kind uint32, msg interface{ MarshalVT() ([]byte, error) }) []byte {
	body, err := msg.MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	var w bitWriter
	w.ubitvar(kind)
	w.varint(uint32(len(body)))
	for _, b := range body {
		w.bits(uint32(b), 8)
	}
	return w.finish()
}

// TestRewriteDoesNotUseClockAsFrameBase checks a clock-only tail after an
// entity frame.
func TestRewriteDoesNotUseClockAsFrameBase(t *testing.T) {
	// Write a frame, then a clock-only packet with a higher tick.
	var frame uint32
	identity := func(tick uint32) uint32 { return tick }
	entities := &protocol.CSVCMsg_PacketEntities{
		MaxEntries: ptr(int32(3072)), LegacyIsDelta: ptr(true),
		DeltaFrom: ptr(int32(36)), ServerTick: ptr(uint32(39)),
	}
	rewrite(packet(t, uint32(protocol.SVC_Messages_svc_PacketEntities), entities), keepAll, identity, &frame, nil)

	// A newer net_Tick cannot replace the last actual entity frame.
	clock := &protocol.CNETMsg_Tick{Tick: ptr(uint32(42))}
	rewrite(packet(t, uint32(protocol.NET_Messages_net_Tick), clock), keepAll, identity, &frame, nil)
	if frame != 39 {
		t.Fatalf("frame = %d, want 39", frame)
	}
}

// TestBaselineSlotsKeepClassValuesWithTheirKeys checks that a changed table
// order does not put one class's encoded values into another class's slot.
func TestBaselineSlotsKeepClassValuesWithTheirKeys(t *testing.T) {
	// Give each source the same keys in a different order and distinct data.
	var order baselineOrder
	first := &protocol.CDemoStringTables{Tables: []*protocol.CDemoStringTablesTableT{{
		TableName: ptr(classBaselineTable),
		Items: []*protocol.CDemoStringTablesItemsT{
			{Str: ptr("778"), Data: []byte{1}}, {Str: ptr("775"), Data: []byte{2}},
		},
	}}}
	second := &protocol.CDemoStringTables{Tables: []*protocol.CDemoStringTablesTableT{{
		TableName: ptr(classBaselineTable),
		Items: []*protocol.CDemoStringTablesItemsT{
			{Str: ptr("775"), Data: []byte{3}}, {Str: ptr("778"), Data: []byte{4}},
		},
	}}}
	original := second.Tables[0]

	// Check both the class identity and the new value in each fixed slot.
	if order.align(first) || !order.align(second) {
		t.Fatal("only the second snapshot should be reordered")
	}
	items := second.Tables[0].Items
	if items[0].GetStr() != "778" || items[0].Data[0] != 4 || items[1].GetStr() != "775" || items[1].Data[0] != 3 {
		t.Fatal("baseline values did not follow the class keys")
	}
	if original.Items[0].GetStr() != "775" {
		t.Fatal("align modified the source table")
	}
}

// TestBaselineSlotsGrowWithNewKeys checks that a later snapshot may add class
// keys, which take new slots, and may lack keys, whose slots keep the client's
// value through empty data.
func TestBaselineSlotsGrowWithNewKeys(t *testing.T) {
	table := func(items ...*protocol.CDemoStringTablesItemsT) *protocol.CDemoStringTables {
		return &protocol.CDemoStringTables{Tables: []*protocol.CDemoStringTablesTableT{{
			TableName: ptr(classBaselineTable), Items: items,
		}}}
	}
	var order baselineOrder
	order.align(table(&protocol.CDemoStringTablesItemsT{Str: ptr("1"), Data: []byte{1}},
		&protocol.CDemoStringTablesItemsT{Str: ptr("2"), Data: []byte{2}}))
	later := table(&protocol.CDemoStringTablesItemsT{Str: ptr("3"), Data: []byte{3}},
		&protocol.CDemoStringTablesItemsT{Str: ptr("1"), Data: []byte{4}})
	if !order.align(later) {
		t.Fatal("a grown key set should be remapped")
	}
	items := later.Tables[0].Items
	if len(items) != 3 || items[0].GetStr() != "1" || items[0].Data[0] != 4 ||
		items[1].GetStr() != "2" || len(items[1].Data) != 0 ||
		items[2].GetStr() != "3" || items[2].Data[0] != 3 {
		t.Fatalf("items = %v", items)
	}
}

// TestBaselineUpdatesFollowOutputSlots checks that a joined recording's
// incremental baseline updates, which number entries by that recording's
// slots, set the values of the same classes in the output's slots, and that
// a class the update adds takes the next free output slot.
func TestBaselineUpdatesFollowOutputSlots(t *testing.T) {
	table := func(keys ...string) *protocol.CDemoStringTables {
		st := &protocol.CDemoStringTables{Tables: []*protocol.CDemoStringTablesTableT{{TableName: ptr(classBaselineTable)}}}
		for _, k := range keys {
			st.Tables[0].Items = append(st.Tables[0].Items, &protocol.CDemoStringTablesItemsT{Str: ptr(k), Data: []byte{1}})
		}
		return st
	}
	var order baselineOrder
	order.align(table("778", "775"))
	order.align(table("775", "778"))

	// Source slot 1 is 778 and slot 0 is 775; slot 2 adds class 900.
	src := tableSchema{id: 7, flags: 1, varint: true}
	dst := tableSchema{id: 7, flags: 1, varint: true}
	update := src.update([]s2replay.StringTableEntry{
		{Index: 0, Value: []byte{8}}, {Index: 1, Value: []byte{9}}, {Index: 2, Key: "900", Value: []byte{7}},
	})
	var w bitWriter
	putMsg(&w, uint32(protocol.SVC_Messages_svc_UpdateStringTable), update)
	double := func(_ string, v []byte) []byte { return []byte{v[0] * 2} }
	out := order.remap(w.finish(), src, dst, double)

	var got []s2replay.StringTableEntry
	eachMsg(out, func(kind uint32, body []byte) {
		var m protocol.CSVCMsg_UpdateStringTable
		if err := m.UnmarshalVT(body); err != nil {
			t.Fatal(err)
		}
		entries, err := s2replay.DecodeStringTableEntries(m.GetStringData(), m.GetNumChangedEntries(),
			dst.fixed, dst.sizeBits, dst.flags, dst.varint)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, entries...)
	})
	want := []s2replay.StringTableEntry{
		{Index: 0, Key: "778", Value: []byte{18}},
		{Index: 1, Key: "775", Value: []byte{16}},
		{Index: 2, Key: "900", Value: []byte{14}},
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %v", got)
	}
	for i := range want {
		if got[i].Index != want[i].Index || got[i].Key != want[i].Key || !bytes.Equal(got[i].Value, want[i].Value) {
			t.Fatalf("entry %d = %v, want %v", i, got[i], want[i])
		}
	}
}

// TestSerialCarryAcrossRecordings joins recording b onto a, then b again,
// then a again. The map entity at 1095 keeps a's serial in its create and in
// a handle that names it; an entity whose class changed keeps its own.
func TestSerialCarryAcrossRecordings(t *testing.T) {
	a, b := &demo{}, &demo{}
	c := &serialCarry{live: map[int32]liveEntity{}, carried: map[carryKey]uint32{}}
	const vol = "CCitadelAudioProcessingVolumeOBB"
	handle := func(index int32, serial uint32) uint32 { return uint32(index) | serial<<handleIndexBits }

	c.segment(a)
	c.open(false)
	c.create(1095, vol, 420)
	c.create(7, "CCitadelPlayerPawn", 10)

	if !c.segment(b) {
		t.Fatal("a join onto another recording is not a cross join")
	}
	c.open(true)
	c.match(7, "CNPC_Trooper", 11)
	c.match(1095, vol, 574)
	// Entity 7's fields come before 1095's create, so a handle there names
	// 1095 ahead of it, as a zipline node names the next node.
	if s := c.create(7, "CNPC_Trooper", 11); s != 11 {
		t.Fatalf("create of 7 with another class wrote serial %d, want 11", s)
	}
	if h := c.handle(handle(1095, 574)); h != handle(1095, 420) {
		t.Fatalf("forward handle to 1095 is %#x, want %#x", h, handle(1095, 420))
	}
	if s := c.create(1095, vol, 574); s != 420 {
		t.Fatalf("create of 1095 wrote serial %d, want 420", s)
	}
	c.prev = nil
	if h := c.handle(handle(1095, 574)); h != handle(1095, 420) {
		t.Fatalf("handle to 1095 is %#x, want %#x", h, handle(1095, 420))
	}
	if h := c.handle(handle(7, 11)); h != handle(7, 11) {
		t.Fatalf("handle to 7 is %#x, want it unchanged", h)
	}

	// A later create at 1095 within b, after a delete, is a new incarnation.
	delete(c.live, 1095)
	if s := c.create(1095, vol, 575); s != 575 {
		t.Fatalf("new incarnation wrote serial %d, want 575", s)
	}

	// Joining b again keeps the carry; joining back onto a keeps a's serial.
	if c.segment(b) {
		t.Fatal("a join within one recording is a cross join")
	}
	c.open(false)
	if s := c.create(1095, vol, 574); s != 420 {
		t.Fatalf("second b segment wrote serial %d, want 420", s)
	}
	c.segment(a)
	c.open(true)
	c.match(1095, vol, 420)
	if s := c.create(1095, vol, 420); s != 420 {
		t.Fatalf("back on a wrote serial %d, want 420", s)
	}
}

// TestReadDemoEndsAtPartialCommand reads a recording cut off mid-command, as
// one is when its server stops: the whole commands before the cut stay, and
// the partial one is dropped instead of read past the file's end.
func TestReadDemoEndsAtPartialCommand(t *testing.T) {
	buf := append([]byte("PBDEMS2\x00"), make([]byte, 8)...)
	command := func(kind protocol.EDemoCommands, tick uint64, body []byte) []byte {
		b := binary.AppendUvarint(nil, uint64(kind))
		b = binary.AppendUvarint(b, tick)
		b = binary.AppendUvarint(b, uint64(len(body)))
		return append(b, body...)
	}
	buf = append(buf, command(protocol.EDemoCommands_DEM_SyncTick, 0, nil)...)
	buf = append(buf, command(protocol.EDemoCommands_DEM_Packet, 1, []byte{1, 2, 3})...)
	partial := command(protocol.EDemoCommands_DEM_Packet, 2, []byte{4, 5, 6, 7})
	for cut := 1; cut < len(partial); cut++ {
		path := filepath.Join(t.TempDir(), "cut.dem")
		if err := os.WriteFile(path, append(buf[:len(buf):len(buf)], partial[:cut]...), 0o644); err != nil {
			t.Fatal(err)
		}
		d := readDemo(path)
		if len(d.signon) != 1 || len(d.game) != 1 || d.game[0].tick != 1 {
			t.Fatalf("cut at %d: %d signon and %d game commands, want 1 and 1", cut, len(d.signon), len(d.game))
		}
	}
}
