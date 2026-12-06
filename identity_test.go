package s2replay

import (
	"os"
	"testing"

	"github.com/paralin/s2replay/internal/parserdigest"
)

func TestParserSourceDigestIsCurrent(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err := parserdigest.Compute(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != ParserSourceDigest {
		t.Fatalf("parser source digest stale: got %s want %s (run: go run ./scripts/parserdigest -write)", got, ParserSourceDigest)
	}
}
