package main

import (
	"testing"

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
	rewrite(packet(t, uint32(protocol.SVC_Messages_svc_PacketEntities), entities), keepAll, identity, &frame)

	// A newer net_Tick cannot replace the last actual entity frame.
	clock := &protocol.CNETMsg_Tick{Tick: ptr(uint32(42))}
	rewrite(packet(t, uint32(protocol.NET_Messages_net_Tick), clock), keepAll, identity, &frame)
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
