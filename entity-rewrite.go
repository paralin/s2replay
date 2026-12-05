package s2replay

import (
	"errors"

	"github.com/paralin/s2replay/protocol"
)

// EntityEdit chooses the entity references an EntityRewriter writes. A nil
// function leaves its values as they are.
type EntityEdit struct {
	// Create sees each create, the class it names and its serial, and returns
	// the serial to write.
	Create func(index int32, class string, serial uint32) uint32
	// Delete sees each entity the stream deletes.
	Delete func(index int32)
	// Handle returns the value to write for an entity handle field, whose
	// value is index | serial<<14.
	Handle func(handle uint32) uint32
}

// EntityRewriter re-encodes svc_PacketEntities entity data with the creates'
// serials and the handle fields' values that an EntityEdit chooses, and copies
// every other bit as it was. A value counts as a handle when its serializer
// type is CHandle or CEntityHandle, so no list of field names is needed.
//
// When a message carries entity_data, its serialized_entities holds the bit
// length of each create's and update's field data, as uvarints in entry order,
// and the client finds each entity's fields through it. A rewrite that changes
// a handle's varint length changes its entry's length, so Rewrite writes that
// table again.
//
// It decodes with the class tables of the parser it came from, and it learns
// each index's class from the creates it rewrites, so it must see every
// packet of one entity stream in order, from a frame that creates each entity
// it later updates.
type EntityRewriter struct {
	classIDBits uint8
	classesByID map[int32]*entityClass
	entities    map[int32]*entityClass
	paths       []fieldPath
}

// EntityRewriter returns a rewriter over p's class tables. Call it after p
// has read the signon, which holds the send tables and the class list.
func (p *Parser) EntityRewriter() *EntityRewriter {
	return &EntityRewriter{
		classIDBits: p.classIDBits,
		classesByID: p.classesByID,
		entities:    make(map[int32]*entityClass),
	}
}

var (
	// errEntityRewriteNoClasses reports a rewriter made before the signon.
	errEntityRewriteNoClasses = errors.New("entity rewriter has no class tables")
	// errEntityLengthTable reports a serialized_entities that does not list
	// the field lengths of the entity data beside it, which the rewriter
	// could not keep consistent.
	errEntityLengthTable = errors.New("serialized_entities does not match the entity data's field lengths")
)

// Rewrite applies edit to msg's entity data in place. It leaves msg's bytes
// untouched when edit changes no value.
func (w *EntityRewriter) Rewrite(msg *protocol.CSVCMsg_PacketEntities, edit EntityEdit) error {
	if w.classIDBits == 0 {
		return errEntityRewriteNoClasses
	}
	// Without entity_data, serialized_entities holds the entity data itself
	// and there is no length table.
	data, field, lengths := msg.GetEntityData(), &msg.EntityData, msg.GetSerializedEntities()
	if len(data) == 0 {
		data, field, lengths = lengths, &msg.SerializedEntities, nil
	}
	if len(data) == 0 {
		return nil
	}
	r := newPacketReader(data)
	out := &entityDataWriter{src: data}
	// table reads the old lengths, and tableOK records that each matched,
	// which matters only when the rewrite changes something.
	var table *packetReader
	var newLengths bitAppender
	tableOK := true
	if len(lengths) != 0 {
		table = newPacketReader(lengths)
	}
	index := int32(-1)
	for n := msg.GetUpdatedEntries(); n > 0; n-- {
		off, err := r.readUBitVar()
		if err != nil {
			return err
		}
		index += int32(off) + 1
		cmd, err := r.readBits(2)
		if err != nil {
			return err
		}
		if cmd&1 != 0 {
			if cmd&2 != 0 {
				delete(w.entities, index)
				if edit.Delete != nil {
					edit.Delete(index)
				}
			}
			continue
		}
		class := w.entities[index]
		if cmd&2 != 0 {
			id, err := r.readBits(w.classIDBits)
			if err != nil {
				return err
			}
			at := r.bitPos()
			serial, err := r.readBits(17)
			if err != nil {
				return err
			}
			if class = w.classesByID[int32(id)]; class == nil {
				return errUnknownEntityClass
			}
			w.entities[index] = class
			if edit.Create != nil {
				if s := edit.Create(index, class.name, serial); s != serial {
					out.replace(at, r.bitPos(), func(b *bitAppender) { b.bits(s, 17) })
				}
			}
			if _, err := r.readUvarint32(); err != nil {
				return err
			}
		} else if class == nil {
			return packetEntityError{tick: msg.GetServerTick(), index: index, command: cmd, err: errUnknownEntity}
		}
		start, shift := r.bitPos(), out.shift
		if err := w.rewriteFields(r, out, class, edit.Handle); err != nil {
			return err
		}
		if table != nil {
			bits := r.bitPos() - start
			if old, err := table.readUvarint32(); err != nil || int(old) != bits {
				tableOK, table = false, nil
			} else {
				newLengths.uvarint32(uint32(bits + out.shift - shift))
			}
		}
	}
	if !out.changed {
		return nil
	}
	if len(lengths) != 0 {
		if !tableOK || table.bitsRemaining() != 0 {
			return errEntityLengthTable
		}
		msg.SerializedEntities = newLengths.buf
	}
	*field = out.finish()
	return nil
}

// RewriteBaseline applies handle to the entity handle fields of an instance
// baseline value, the serialized default fields of class classID that its
// instancebaseline string table entry holds, and returns the new value. A
// create omits each field equal to its class's baseline, and the baseline is a
// snapshot of a real entity of the recording that wrote it, so its handles
// name that recording's entities just as entity data does. It returns data
// itself when handle changes no value.
func (w *EntityRewriter) RewriteBaseline(classID int32, data []byte, handle func(uint32) uint32) ([]byte, error) {
	// Find the class whose fields the value lists.
	class := w.classesByID[classID]
	if class == nil {
		return nil, errUnknownEntityClass
	}
	if len(data) == 0 {
		return data, nil
	}

	// Copy the value with each changed handle replaced.
	out := &entityDataWriter{src: data}
	if err := w.rewriteFields(newPacketReader(data), out, class, handle); err != nil {
		return nil, err
	}
	if !out.changed {
		return data, nil
	}
	return out.finish(), nil
}

// rewriteFields walks one entity's field paths and values, replacing each
// handle value that handle changes.
func (w *EntityRewriter) rewriteFields(r *packetReader, out *entityDataWriter, class *entityClass, handle func(uint32) uint32) error {
	paths, err := readFieldPaths(r, w.paths)
	if err != nil {
		return err
	}
	w.paths = paths
	for _, fp := range paths {
		d, isHandle := class.decoder(fp)
		if d == nil {
			return errUnknownFieldPath
		}
		at := r.bitPos()
		v, err := d(r)
		if err != nil {
			return err
		}
		if !isHandle || handle == nil {
			continue
		}
		old, _ := v.(uint32)
		if h := handle(old); h != old {
			out.replace(at, r.bitPos(), func(b *bitAppender) { b.uvarint32(h) })
		}
	}
	return nil
}

// bitPos returns the number of bits read so far.
func (r *packetReader) bitPos() int { return r.pos*8 - int(r.bitCount) }

// entityDataWriter builds a copy of src with bit ranges replaced, in order.
type entityDataWriter struct {
	src     []byte
	out     bitAppender
	copied  int
	changed bool
	// shift is the output's length minus src's over the ranges replaced so
	// far.
	shift int
}

// replace copies src up to from, writes the replacement, and skips src up to
// to.
func (w *entityDataWriter) replace(from, to int, write func(*bitAppender)) {
	w.out.copyBits(w.src, w.copied, from)
	n := w.out.n
	write(&w.out)
	w.shift += w.out.n - n - (to - from)
	w.copied = to
	w.changed = true
}

// finish copies the rest of src, its padding bits included.
func (w *entityDataWriter) finish() []byte {
	w.out.copyBits(w.src, w.copied, len(w.src)*8)
	return w.out.buf
}

// bitAppender appends bits least significant first, as packetReader reads
// them.
type bitAppender struct {
	buf []byte
	n   int
}

func (b *bitAppender) bits(v uint32, n int) {
	for i := 0; i < n; i++ {
		if b.n>>3 == len(b.buf) {
			b.buf = append(b.buf, 0)
		}
		b.buf[b.n>>3] |= byte(v>>i&1) << (b.n & 7)
		b.n++
	}
}

func (b *bitAppender) uvarint32(v uint32) {
	for v >= 0x80 {
		b.bits(v&0x7f|0x80, 8)
		v >>= 7
	}
	b.bits(v, 8)
}

// copyBits appends src's bits [from, to).
func (b *bitAppender) copyBits(src []byte, from, to int) {
	for from < to {
		if from&7 == 0 && b.n&7 == 0 && to-from >= 8 {
			n := (to - from) >> 3
			b.buf = append(b.buf, src[from>>3:from>>3+n]...)
			b.n += n * 8
			from += n * 8
			continue
		}
		b.bits(uint32(src[from>>3]>>(from&7)&1), 1)
		from++
	}
}
