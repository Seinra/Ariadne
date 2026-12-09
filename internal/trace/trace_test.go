package trace

import (
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/ary"
)

// TestEmitStoresFields pins the S7+S8 artifact shape: every field
// the receipt cites travels in the Trace, Wall excluded by
// construction (no Wall field exists to record).
func TestEmitStoresFields(t *testing.T) {
	tr := Emit("1", 2, 8, 1, "1", false, "ok")
	if tr.SourceLen != 1 {
		t.Fatalf("SourceLen = %d, want 1", tr.SourceLen)
	}
	if len(tr.SourceHash) != 64 {
		t.Fatalf("SourceHash len = %d, want 64 hex chars", len(tr.SourceHash))
	}
	if tr.Steps != 2 || tr.Mem != 8 || tr.Out != 1 {
		t.Fatalf("quotas = %d/%d/%d, want 2/8/1", tr.Steps, tr.Mem, tr.Out)
	}
	if tr.Output != "1" || tr.Truncated {
		t.Fatalf("output = %q truncated=%v, want \"1\" false", tr.Output, tr.Truncated)
	}
	if tr.Outcome != "ok" {
		t.Fatalf("Outcome = %q, want ok", tr.Outcome)
	}
	if tr.Version != ary.LangVersion {
		t.Fatalf("Version = %q, want stamp %q", tr.Version, ary.LangVersion)
	}
	if len(tr.ID()) != 64 {
		t.Fatalf("ID len = %d, want 64 hex chars", len(tr.ID()))
	}
}

// TestIDBindsEveryField proves the binding digest moves with each
// input: flipping any field must change the ID, so a receipt citing
// an ID cites this exact execution.
func TestIDBindsEveryField(t *testing.T) {
	base := Emit("1", 2, 8, 1, "1", false, "ok")
	cases := []struct {
		name string
		flip Trace
	}{
		{"source", Emit("2", 2, 8, 1, "1", false, "ok")},
		{"steps", Emit("1", 3, 8, 1, "1", false, "ok")},
		{"mem", Emit("1", 2, 9, 1, "1", false, "ok")},
		{"out", Emit("1", 2, 8, 2, "1", false, "ok")},
		{"output", Emit("1", 2, 8, 1, "2", false, "ok")},
		{"truncated", Emit("1", 2, 8, 1, "1", true, "ok")},
		{"outcome", Emit("1", 2, 8, 1, "1", false, "undefined-name")},
		{"version", func() Trace { t := base; t.Version = "9.9.9"; return t }()},
		{"sourcelen", Emit("22", 2, 8, 1, "1", false, "ok")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.flip.ID() == base.ID() {
				t.Fatalf("flipping %s left ID unchanged (%s)", tc.name, base.ID())
			}
		})
	}
	if strings.Count(base.ID(), "")-1 != 64 {
		t.Fatalf("ID = %q, want 64 hex chars", base.ID())
	}
}

// TestGoldenID pins the canonical encoding byte-for-byte: the ID
// below was computed by the implementation, replicated independently
// in python3 hashlib over the spec encoding, and eyeballed before
// pinning. Any encoding change breaks loudly here instead of
// silently forking receipt verification.
func TestGoldenID(t *testing.T) {
	tr := Emit("1", 2, 8, 1, "1", false, "ok")
	const want = "11e7991be28efc2482b57352e93f8ba7347ab4fd3354b283122df9c059962ff1"
	if tr.ID() != want {
		t.Fatalf("ID = %q, want golden %q", tr.ID(), want)
	}
}
