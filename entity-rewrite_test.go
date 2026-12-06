package s2replay

import (
	"testing"

	"github.com/paralin/s2replay/protocol"
)

// fieldPathCode appends the Huffman code of field path op to b.
func fieldPathCode(t *testing.T, b *bitAppender, op int) {
	t.Helper()
	var walk func(n huffmanTree, code []uint32) []uint32
	walk = func(n huffmanTree, code []uint32) []uint32 {
		if n.isLeaf() {
			if n.value() == op {
				return code
			}
			return nil
		}
		if c := walk(n.left(), append(code[:len(code):len(code)], 0)); c != nil {
			return c
		}
		return walk(n.right(), append(code[:len(code):len(code)], 1))
	}
	code := walk(fieldPathTree, nil)
	if code == nil {
		t.Fatalf("no code for field path op %d", op)
	}
	for _, bit := range code {
		b.bits(bit, 1)
	}
}

// entityLengths decodes a serialized_entities length table.
func entityLengths(t *testing.T, table []byte) []uint32 {
	t.Helper()
	r := newPacketReader(table)
	var out []uint32
	for r.bitsRemaining() > 0 {
		v, err := r.readUvarint32()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

// rewriteFixture builds a rewriter over one class with a handle field and a
// plain uint32 field, and an encoder for its entity entries that appends each
// entry's field data length to lengths, as serialized_entities lists them.
func rewriteFixture(t *testing.T) (*EntityRewriter, func(b, lengths *bitAppender, create bool, serial, owner, count uint32)) {
	t.Helper()
	owner := &field{varName: "m_hOwner", varType: "CHandle< CBaseEntity >", fieldType: newFieldType("CHandle< CBaseEntity >")}
	owner.setModel(fieldModelSimple)
	count := &field{varName: "m_nCount", varType: "uint32", fieldType: newFieldType("uint32")}
	count.setModel(fieldModelSimple)
	class := &entityClass{id: 1, name: "CTarget", serializer: &serializer{name: "CTarget", fields: []*field{owner, count}}}
	w := &EntityRewriter{classIDBits: 4, classesByID: map[int32]*entityClass{1: class}, entities: map[int32]*entityClass{}}
	finish := -1
	for i, op := range fieldPathOps {
		if op.weight == 25474 {
			finish = i
		}
	}
	entry := func(b, lengths *bitAppender, create bool, serial, ownerValue, countValue uint32) {
		if create {
			b.bits(2, 2)
			b.bits(1, 4)
			b.bits(serial, 17)
			b.uvarint32(0)
		} else {
			b.bits(0, 2)
		}
		start := b.n
		fieldPathCode(t, b, 0) // PlusOne: m_hOwner
		fieldPathCode(t, b, 0) // PlusOne: m_nCount
		fieldPathCode(t, b, finish)
		b.uvarint32(ownerValue)
		b.uvarint32(countValue)
		lengths.uvarint32(uint32(b.n - start))
	}
	return w, entry
}

// TestEntityRewriterCarriesSerial joins a second recording whose entity 5 has
// serial 574 onto a first whose entity 5 has serial 20. The create and the
// handle that names it must carry 20; a plain uint32 with the same bits and a
// handle to another entity must not change. The carried handle's varint is a
// byte shorter, so serialized_entities must list the shorter field length, or
// the client misreads every entity after it.
func TestEntityRewriterCarriesSerial(t *testing.T) {
	w, entry := rewriteFixture(t)
	from, to := uint32(5|574<<14), uint32(5|20<<14)
	other := uint32(7 | 900<<14)

	var b, lengths bitAppender
	b.bits(5, 6) // index 5
	entry(&b, &lengths, true, 574, other, from)
	b.bits(1, 6) // index 7
	entry(&b, &lengths, true, 900, from, 1)
	b.bits(0, 6) // index 8
	b.bits(3, 2) // delete
	before := entityLengths(t, lengths.buf)
	msg := &protocol.CSVCMsg_PacketEntities{UpdatedEntries: ptrTo(int32(3)), EntityData: b.buf, SerializedEntities: lengths.buf}

	var deleted []int32
	edit := EntityEdit{
		Create: func(index int32, class string, serial uint32) uint32 {
			if index == 5 && class == "CTarget" && serial == 574 {
				return 20
			}
			return serial
		},
		Delete: func(index int32) { deleted = append(deleted, index) },
		Handle: func(h uint32) uint32 {
			if h == from {
				return to
			}
			return h
		},
	}
	if err := w.Rewrite(msg, edit); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || deleted[0] != 8 {
		t.Fatalf("deleted %v, want [8]", deleted)
	}
	if got := entityLengths(t, msg.GetSerializedEntities()); len(got) != 2 || got[0] != before[0] || got[1] != before[1]-8 {
		t.Fatalf("field lengths %v, want %d and %d", got, before[0], before[1]-8)
	}

	// Read the result back: an update of entity 5 then follows the creates.
	type create struct {
		index  int32
		serial uint32
	}
	var creates []create
	var handles []uint32
	read := EntityEdit{
		Create: func(index int32, _ string, serial uint32) uint32 {
			creates = append(creates, create{index, serial})
			return serial
		},
		Handle: func(h uint32) uint32 { handles = append(handles, h); return h },
	}
	check := &EntityRewriter{classIDBits: w.classIDBits, classesByID: w.classesByID, entities: map[int32]*entityClass{}}
	if err := check.Rewrite(msg, read); err != nil {
		t.Fatal(err)
	}
	if len(creates) != 2 || creates[0] != (create{5, 20}) || creates[1] != (create{7, 900}) {
		t.Fatalf("creates %v, want 5/20 and 7/900", creates)
	}
	if len(handles) != 2 || handles[0] != other || handles[1] != to {
		t.Fatalf("handles %#x, want %#x then %#x", handles, other, to)
	}

	// The plain field keeps the handle-shaped value: decode it directly.
	r := newPacketReader(msg.GetEntityData())
	if _, err := r.readUBitVar(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.readBits(2 + 4); err != nil {
		t.Fatal(err)
	}
	if _, err := r.readBits(17); err != nil {
		t.Fatal(err)
	}
	if _, err := r.readUvarint32(); err != nil {
		t.Fatal(err)
	}
	paths, err := readFieldPaths(r, nil)
	if err != nil || len(paths) != 2 {
		t.Fatalf("paths %v %v", paths, err)
	}
	if _, err := r.readUvarint32(); err != nil {
		t.Fatal(err)
	}
	if v, err := r.readUvarint32(); err != nil || v != from {
		t.Fatalf("plain field %#x (err=%v), want %#x", v, err, from)
	}

	// An update stream, after the frame, rewrites handles by the same rule.
	var u, ulengths bitAppender
	u.bits(7, 6) // index 7
	entry(&u, &ulengths, false, 0, from, 2)
	ubefore := entityLengths(t, ulengths.buf)
	upd := &protocol.CSVCMsg_PacketEntities{UpdatedEntries: ptrTo(int32(1)), EntityData: u.buf, SerializedEntities: ulengths.buf}
	if err := w.Rewrite(upd, edit); err != nil {
		t.Fatal(err)
	}
	if got := entityLengths(t, upd.GetSerializedEntities()); len(got) != 1 || got[0] != ubefore[0]-8 {
		t.Fatalf("update field lengths %v, want %d", got, ubefore[0]-8)
	}
	handles = handles[:0]
	if err := check.Rewrite(upd, read); err != nil {
		t.Fatal(err)
	}
	if len(handles) != 1 || handles[0] != to {
		t.Fatalf("update handles %#x, want %#x", handles, to)
	}

	// A length table that disagrees with the data cannot be kept in step, so
	// a rewrite that would change it fails instead of writing a frame the
	// client misreads.
	var bad bitAppender
	bad.uvarint32(ubefore[0] + 1)
	upd = &protocol.CSVCMsg_PacketEntities{UpdatedEntries: ptrTo(int32(1)), EntityData: u.buf, SerializedEntities: bad.buf}
	if err := w.Rewrite(upd, edit); err != errEntityLengthTable {
		t.Fatalf("mismatched table: %v, want %v", err, errEntityLengthTable)
	}
}

// TestEntityRewriterBaseline rewrites the handle in a class's instance
// baseline, which holds the same field stream as a create's data. A baseline
// left at the second recording's serial gives every create that omits the
// field a handle the client cannot resolve.
func TestEntityRewriterBaseline(t *testing.T) {
	w, entry := rewriteFixture(t)
	from, to := uint32(5|574<<14), uint32(5|20<<14)
	var b, lengths bitAppender
	entry(&b, &lengths, false, 0, from, from)
	// A baseline is the entry's fields without its 2-bit update command.
	var fields bitAppender
	fields.copyBits(b.buf, 2, b.n)
	baseline := fields.buf

	swap := func(h uint32) uint32 {
		if h == from {
			return to
		}
		return h
	}
	got, err := w.RewriteBaseline(1, baseline, swap)
	if err != nil {
		t.Fatal(err)
	}
	r := newPacketReader(got)
	if paths, err := readFieldPaths(r, nil); err != nil || len(paths) != 2 {
		t.Fatalf("paths %v %v", paths, err)
	}
	if v, _ := r.readUvarint32(); v != to {
		t.Fatalf("baseline handle %#x, want %#x", v, to)
	}
	if v, _ := r.readUvarint32(); v != from {
		t.Fatalf("baseline plain field %#x, want %#x", v, from)
	}

	// A value with nothing to change keeps its bytes.
	same, err := w.RewriteBaseline(1, baseline, func(h uint32) uint32 { return h })
	if err != nil || &same[0] != &baseline[0] {
		t.Fatalf("unchanged baseline copied: %v", err)
	}
	if _, err := w.RewriteBaseline(9, baseline, swap); err != errUnknownEntityClass {
		t.Fatalf("unknown class: %v, want %v", err, errUnknownEntityClass)
	}
}

func ptrTo[T any](v T) *T { return &v }
