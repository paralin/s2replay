package s2replay

import (
	"slices"
	"testing"
)

func TestFieldPathPopKeepsRoot(t *testing.T) {
	fp := fieldPath{path: [fieldPathMaxDepth]int{7}, last: 0}

	fp.pop(1)

	if fp.last != 0 {
		t.Fatalf("pop removed root: last=%d", fp.last)
	}
	if fp.path[0] != 7 {
		t.Fatalf("pop changed root: got %d", fp.path[0])
	}
}

func TestFieldPathIncrementPenultimateAtRoot(t *testing.T) {
	fp := fieldPath{path: [fieldPathMaxDepth]int{7}, last: 0}

	fp.incrementPenultimate()

	if fp.last != 0 {
		t.Fatalf("increment changed depth: last=%d", fp.last)
	}
	if fp.path[0] != 8 {
		t.Fatalf("root increment = %d, want 8", fp.path[0])
	}
}

func TestFieldPathIncrementPenultimateNested(t *testing.T) {
	fp := fieldPath{path: [fieldPathMaxDepth]int{7, 3}, last: 1}

	fp.incrementPenultimate()

	if fp.path[0] != 8 {
		t.Fatalf("parent increment = %d, want 8", fp.path[0])
	}
	if fp.path[1] != 3 {
		t.Fatalf("leaf changed = %d, want 3", fp.path[1])
	}
}

// TestFieldNamesRoundTrip checks that a field's dotted name, as nameByPath
// writes it, resolves back to the same path, for an array element and for a
// table's fields at every depth.
func TestFieldNamesRoundTrip(t *testing.T) {
	// A pointer table holding a fixed array, beside a variable table.
	inner := &serializer{fields: []*field{
		{varName: "m_bFlag", model: fieldModelSimple},
		{varName: "m_bvMask", model: fieldModelFixedArray},
	}}
	row := &serializer{fields: []*field{{varName: "m_nValue", model: fieldModelSimple}}}
	top := &serializer{fields: []*field{
		{varName: "m_nHealth", model: fieldModelSimple},
		{varName: "m_pProp", model: fieldModelFixedTable, serializer: inner},
		{varName: "m_vecRows", model: fieldModelVariableTable, serializer: row},
	}}

	// Each path names itself and resolves back to itself.
	for _, want := range []fieldPath{
		{path: [fieldPathMaxDepth]int{0}, last: 0},
		{path: [fieldPathMaxDepth]int{1, 0}, last: 1},
		{path: [fieldPathMaxDepth]int{1, 1, 3}, last: 2},
		{path: [fieldPathMaxDepth]int{2, 4, 0}, last: 2},
	} {
		name := joinFieldName(top.nameByPath(want, 0))
		var got fieldPath
		got.path = [fieldPathMaxDepth]int{-1}
		if !top.findPath(splitFieldName(name), &got, 0) || got.last != want.last || !slices.Equal(got.path[:got.last+1], want.path[:want.last+1]) {
			t.Fatalf("%s resolved to %v, want %v", name, got.path[:got.last+1], want.path[:want.last+1])
		}
	}
}
