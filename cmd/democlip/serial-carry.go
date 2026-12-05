package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"

	s2replay "github.com/paralin/s2replay"
	"github.com/paralin/s2replay/protocol"
)

// serialCarry keeps the client's entities across a join of two recordings.
// The client replaces an entity whose serial changes, and some of its game
// systems keep the old entity's handle and never drop it: its audio volume
// list does, and its next lookup of the stale handle crashes. So at a join
// onto another recording, each entity in the opening frame whose index and
// class match an entity the output has live keeps the live serial, in its
// create and in every handle field that names it, and the client updates it
// in place. An entity whose class differs keeps its own serial and is
// replaced. A carry holds for the rest of the output, so a later join back
// into the same recording writes the same serial.
//
// The opening frame's handles name entities it creates later, as a zipline
// node's connections name nodes at higher indexes, so every carry in the
// frame is decided in a first pass before any handle is written. A handle
// left at the second recording's serial while the client still holds the
// first recording's entity resolves to nothing, and the client's zipline
// rope setup dereferences that without a check.
//
// A create omits each field equal to its class's instance baseline, and a
// baseline is a snapshot of a real entity in the recording that wrote it, so
// the handles in a segment's baselines name that recording's serials too, and
// baselines rewrites them by the same carry.
type serialCarry struct {
	rw *s2replay.EntityRewriter
	// src is the recording being written.
	src *demo
	// live is each entity the output has created and not deleted.
	live map[int32]liveEntity
	// prev is the live set before the opening frame of a join onto another
	// recording, and nil otherwise.
	prev map[int32]liveEntity
	// carried maps an entity incarnation of a source recording to the serial
	// the output writes for it.
	carried map[carryKey]uint32
	// undecoded holds the classes whose baseline did not decode, each
	// reported once.
	undecoded map[int32]bool
}

type liveEntity struct {
	class  string
	serial uint32
}

type carryKey struct {
	src    *demo
	index  int32
	serial uint32
}

// handle bits: index | serial<<14.
const (
	handleIndexBits = 14
	handleIndexMask = 1<<handleIndexBits - 1
)

// newSerialCarry reads d's signon for the class tables that every segment
// shares, which the fingerprint check guarantees.
func newSerialCarry(d *demo) *serialCarry {
	w := &writer{}
	w.buf.WriteString("PBDEMS2\x00")
	w.buf.Write(make([]byte, 8))
	for _, c := range d.signon {
		w.put(c.kind, c.compressed, c.tick, c.raw)
	}
	p, err := s2replay.NewParser(w.buf.Bytes())
	must(err)
	for {
		if _, err := p.NextMessage(); err == io.EOF {
			break
		} else {
			must(err)
		}
	}
	return &serialCarry{
		rw:        p.EntityRewriter(),
		live:      map[int32]liveEntity{},
		carried:   map[carryKey]uint32{},
		undecoded: map[int32]bool{},
	}
}

// segment starts a segment of src. It reports whether the segment joins onto
// another recording.
func (c *serialCarry) segment(src *demo) bool {
	cross := c.src != nil && c.src != src
	c.src = src
	return cross
}

// frame rewrites the entity frame that opens a segment. The client keeps
// only the entities this frame creates; on a join onto another recording each
// is matched against the entities live before it.
func (c *serialCarry) frame(m *protocol.CSVCMsg_PacketEntities, cross bool) {
	c.open(cross)
	if cross {
		// The match pass returns every serial unchanged, so it leaves m as
		// it was.
		must(c.rw.Rewrite(m, s2replay.EntityEdit{Create: c.match}))
	}
	c.edit(m)
	c.prev = nil
}

// open starts an opening frame's live set, keeping the one before it for
// matching when the frame joins onto another recording.
func (c *serialCarry) open(cross bool) {
	if cross {
		c.prev = c.live
	}
	c.live = map[int32]liveEntity{}
}

// edit rewrites one entity update of the current segment.
func (c *serialCarry) edit(m *protocol.CSVCMsg_PacketEntities) {
	must(c.rw.Rewrite(m, s2replay.EntityEdit{
		Create: c.create,
		Delete: func(index int32) { delete(c.live, index) },
		Handle: c.handle,
	}))
}

// match carries a create in a join's opening frame onto the entity live at
// its index before the frame when their classes match. It returns serial
// unchanged.
func (c *serialCarry) match(index int32, class string, serial uint32) uint32 {
	key := carryKey{c.src, index, serial}
	if _, ok := c.carried[key]; ok {
		return serial
	}
	if old, live := c.prev[index]; live && old.class == class {
		c.carried[key] = old.serial
	}
	return serial
}

func (c *serialCarry) create(index int32, class string, serial uint32) uint32 {
	out, ok := c.carried[carryKey{c.src, index, serial}]
	if !ok {
		out = serial
	}
	c.live[index] = liveEntity{class, out}
	return out
}

func (c *serialCarry) handle(h uint32) uint32 {
	index := int32(h & handleIndexMask)
	if out, ok := c.carried[carryKey{c.src, index, h >> handleIndexBits}]; ok {
		return uint32(index) | out<<handleIndexBits
	}
	return h
}

// baselines rewrites the handle fields of the class baseline values in a
// segment's string table snapshot by the carry, as edit does for entity data.
// Call it after the opening frame's match pass, which decides the carry, and
// before the snapshot is written. It replaces each changed table and item
// rather than editing them, since a snapshot can share them with the source.
func (c *serialCarry) baselines(st *protocol.CDemoStringTables) {
	// Copy on write: tables and items the carry leaves alone stay shared with
	// the source demo.
	for i, t := range st.GetTables() {
		if t.GetTableName() != classBaselineTable {
			continue
		}
		var items []*protocol.CDemoStringTablesItemsT
		for j, item := range t.GetItems() {
			data := c.baseline(item.GetStr(), item.GetData())
			if bytes.Equal(data, item.GetData()) {
				continue
			}
			if items == nil {
				items = slices.Clone(t.GetItems())
			}
			clone := *item
			clone.Data = data
			items[j] = &clone
		}
		if items != nil {
			clone := *t
			clone.Items = items
			st.Tables[i] = &clone
		}
	}
}

// baseline returns one instancebaseline value with its entity handles mapped
// to the output's serials. A key that names no class keeps its value, and so
// does a value the class's fields do not decode: the source wrote it that
// way, and only an entity of that class that takes a handle from it can
// differ from the source.
func (c *serialCarry) baseline(key string, data []byte) []byte {
	// Keys are class ids; the table holds no other kind of key today.
	id, err := strconv.ParseInt(key, 10, 32)
	if err != nil || len(data) == 0 {
		return data
	}
	out, err := c.rw.RewriteBaseline(int32(id), data, c.handle)
	if err != nil {
		if !c.undecoded[int32(id)] {
			c.undecoded[int32(id)] = true
			fmt.Fprintf(os.Stderr, "democlip: baseline of class %d kept as recorded: %v\n", id, err)
		}
		return data
	}
	return out
}
