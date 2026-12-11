package sessiontest

import (
	"os"
	"testing"
)

func TestTestdataFindsModuleFixtures(t *testing.T) {
	p := Testdata("claudetranscript", "11111111-2222-3333-4444-555555555555.jsonl")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("expected fixture at %s: %v", p, err)
	}
}
