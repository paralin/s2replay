package main

import (
	"fmt"
	"slices"

	s2replay "github.com/paralin/s2replay"
	"github.com/paralin/s2replay/protocol"
)

// classBaselineTable maps class keys to serialized default field values.
const classBaselineTable = "instancebaseline"

// baselineOrder holds the class keys at their fixed slots in the output
// demo's instancebaseline table, and the current segment's source slots.
//
// Recordings number the table's keys in the order their classes first
// appeared, so a join of two recordings disagrees on slots. The client
// cannot remove a key once it has seen one, so the output order only grows:
// a key keeps the slot it first took, and a new key takes the next free one.
// Every snapshot and update of the table is rewritten from source slots to
// output slots, so the client finds each class's values under its own key.
type baselineOrder struct {
	// keys is the key at each output slot.
	keys []string
	// slot is the output slot of each key in keys.
	slot map[string]int32
	// source is the key at each slot of the current segment's source table.
	source []string
}

// align puts the snapshot's baseline data in the output table's order and
// makes its source order the current one. It reports whether the source used
// a different order. A key the snapshot lacks keeps its slot with empty
// data, which leaves the client's value in place.
func (order *baselineOrder) align(snapshot *protocol.CDemoStringTables) bool {
	for i, table := range snapshot.GetTables() {
		if table.GetTableName() != classBaselineTable {
			continue
		}
		items := table.GetItems()
		order.source = order.source[:0]
		for _, item := range items {
			order.source = append(order.source, item.GetStr())
			order.at(item.GetStr())
		}

		// Match class values by key, not by the source's slot number.
		changed := len(order.keys) != len(items)
		for j, item := range items {
			changed = changed || order.keys[j] != item.GetStr()
		}
		if !changed {
			return false
		}
		byKey := make(map[string]*protocol.CDemoStringTablesItemsT, len(items))
		for _, item := range items {
			byKey[item.GetStr()] = item
		}
		aligned := make([]*protocol.CDemoStringTablesItemsT, len(order.keys))
		for j, key := range order.keys {
			item, ok := byKey[key]
			if !ok {
				item = &protocol.CDemoStringTablesItemsT{Str: ptr(key)}
			}
			aligned[j] = item
		}

		// Don't reorder the reusable source tables.
		clone := *table
		clone.Items = aligned
		snapshot.Tables[i] = &clone
		return true
	}
	return false
}

// at returns key's output slot, giving a new key the next free slot.
func (order *baselineOrder) at(key string) int32 {
	// A key that has a slot keeps it.
	if slot, ok := order.slot[key]; ok {
		return slot
	}
	if order.slot == nil {
		order.slot = map[string]int32{}
	}
	slot := int32(len(order.keys))
	order.keys = append(order.keys, key)
	order.slot[key] = slot
	return slot
}

// remap rewrites each svc_UpdateStringTable for the baseline table in a
// packet's message stream from source slots to output slots, and records the
// keys the updates add to the source table. src describes the table in the
// source demo and dst in the output. A packet without such an update comes
// back as it was. value, when non-nil, edits each value an update sets.
func (order *baselineOrder) remap(data []byte, src, dst tableSchema, value func(key string, data []byte) []byte) []byte {
	// Most packets carry no baseline update and pass through unchanged.
	found := false
	eachMsg(data, func(kind uint32, body []byte) {
		found = found || kind == uint32(protocol.SVC_Messages_svc_UpdateStringTable) && updateTableID(body) == src.id
	})
	if !found {
		return data
	}
	out := &bitWriter{}
	eachMsg(data, func(kind uint32, body []byte) {
		if kind == uint32(protocol.SVC_Messages_svc_UpdateStringTable) && updateTableID(body) == src.id {
			body = order.remapUpdate(body, src, dst, value)
		}
		putMsg(out, kind, body)
	})
	return out.finish()
}

// remapUpdate rewrites one baseline table update. Each entry is written with
// its whole key, so an entry that takes a new output slot creates the key
// there.
func (order *baselineOrder) remapUpdate(body []byte, src, dst tableSchema, value func(key string, data []byte) []byte) []byte {
	// Decode with the source's wire settings, then name each entry by its
	// key: an update omits the key of a slot the source already has.
	var update protocol.CSVCMsg_UpdateStringTable
	must(update.UnmarshalVT(body))
	entries, err := s2replay.DecodeStringTableEntries(update.GetStringData(), update.GetNumChangedEntries(),
		src.fixed, src.sizeBits, src.flags, src.varint)
	must(err)
	for i, e := range entries {
		for int(e.Index) >= len(order.source) {
			order.source = append(order.source, "")
		}
		if e.Key != "" {
			order.source[e.Index] = e.Key
		}
		key := order.source[e.Index]
		if key == "" {
			panic(fmt.Sprintf("baseline update names source slot %d, which has no key", e.Index))
		}
		if value != nil && e.Value != nil {
			e.Value = value(key, e.Value)
		}
		entries[i] = s2replay.StringTableEntry{Index: order.at(key), Key: key, Value: e.Value}
	}

	// The wire numbers entries in ascending order; a later entry for the same
	// slot wins, as it would on the client.
	slices.SortStableFunc(entries, func(a, b s2replay.StringTableEntry) int { return int(a.Index - b.Index) })
	merged := entries[:0]
	for _, e := range entries {
		if n := len(merged); n > 0 && merged[n-1].Index == e.Index {
			if e.Value != nil {
				merged[n-1].Value = e.Value
			}
			continue
		}
		merged = append(merged, e)
	}
	return dst.update(merged)
}

// updateTableID returns the table a svc_UpdateStringTable body updates.
func updateTableID(body []byte) int32 {
	var update protocol.CSVCMsg_UpdateStringTable
	must(update.UnmarshalVT(body))
	return update.GetTableId()
}
