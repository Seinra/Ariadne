package runtime_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"testing"
	"time"

	"github.com/Seinra/ariadne/internal/ary"
	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/runtime"
	"github.com/Seinra/ariadne/internal/trace"
)

// TestRunEmitsTraceOnSuccess pins the S7+S8 artifact wiring: Run
// returns the trace alongside the result, with the source hashed
// (never raw), exact consumed quotas, the bounded emission, outcome
// ok, and the LangVersion stamp. Hand-derived: "1 + 1" costs 4 steps
// (Program+Binary+2 IntLit), 16 mem bytes (8+8), 1 out byte ("2").
func TestRunEmitsTraceOnSuccess(t *testing.T) {
	const src = "1 + 1"
	res, tr, err := runtime.Run(context.Background(), src, mustParse(t, src), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run unexpected error: %v", err)
	}
	if res.Value != runtime.Int(2) {
		t.Fatalf("value = %#v, want Int(2)", res.Value)
	}
	sum := sha256.Sum256([]byte(src))
	if tr.SourceHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("SourceHash = %q, want sha256(src)", tr.SourceHash)
	}
	if tr.SourceLen != len(src) {
		t.Fatalf("SourceLen = %d, want %d", tr.SourceLen, len(src))
	}
	if tr.Steps != 4 || tr.Mem != 16 || tr.Out != 1 {
		t.Fatalf("quotas = %d/%d/%d, want 4/16/1", tr.Steps, tr.Mem, tr.Out)
	}
	if tr.Output != "2" || tr.Truncated {
		t.Fatalf("output = %q truncated=%v, want \"2\" false", tr.Output, tr.Truncated)
	}
	if tr.Outcome != trace.OutcomeOK {
		t.Fatalf("Outcome = %q, want ok", tr.Outcome)
	}
	if tr.Version != ary.LangVersion {
		t.Fatalf("Version = %q, want stamp %q", tr.Version, ary.LangVersion)
	}
	if len(tr.ID()) != 64 {
		t.Fatalf("ID len = %d, want 64 hex chars", len(tr.ID()))
	}
}

// TestRunTraceReplayIdentical pins determinism: the same source under
// the same limit yields byte-identical traces, so a receipt can
// re-execute instead of trusting.
func TestRunTraceReplayIdentical(t *testing.T) {
	const src = "{ for i in 3 { print(i) } }"
	limit := budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut}
	_, first, err := runtime.Run(context.Background(), src, mustParse(t, src), checker.Host{Allow: allowAll}, limit)
	if err != nil {
		t.Fatalf("first Run unexpected error: %v", err)
	}
	_, second, err := runtime.Run(context.Background(), src, mustParse(t, src), checker.Host{Allow: allowAll}, limit)
	if err != nil {
		t.Fatalf("second Run unexpected error: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("replay diverged:\nfirst:  %#v\nsecond: %#v", first, second)
	}
	if first.ID() != second.ID() {
		t.Fatalf("replay ID diverged: %q vs %q", first.ID(), second.ID())
	}
}

// TestRunTraceExcludesWall pins Wall-exclusion by construction: a
// clean run with and without a timeout derives the identical trace,
// so wall-clock never leaks into cited evidence.
func TestRunTraceExcludesWall(t *testing.T) {
	const src = "1 + 1"
	plain := budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut}
	timed := budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut, Wall: time.Minute}
	_, without, err := runtime.Run(context.Background(), src, mustParse(t, src), checker.Host{Allow: allowAll}, plain)
	if err != nil {
		t.Fatalf("Run without wall unexpected error: %v", err)
	}
	_, with, err := runtime.Run(context.Background(), src, mustParse(t, src), checker.Host{Allow: allowAll}, timed)
	if err != nil {
		t.Fatalf("Run with wall unexpected error: %v", err)
	}
	if !reflect.DeepEqual(without, with) {
		t.Fatalf("wall leaked into trace:\nno-wall: %#v\nwall:    %#v", without, with)
	}
}

// TestRunTraceFailureCarriesRule pins fail-closed evidence: a denied
// run still leaves a trace — outcome names the stopping S4 rule,
// emission stays empty, consumed quotas freeze at the breach.
func TestRunTraceFailureCarriesRule(t *testing.T) {
	// Pre-flight refusal: checker stops it before any quota moves.
	_, tr, err := runtime.Run(context.Background(), "x", mustParse(t, "x"), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err == nil {
		t.Fatalf("Run(x) expected undefined-name, got nil error")
	}
	if tr.Outcome != "undefined-name" {
		t.Fatalf("Outcome = %q, want undefined-name", tr.Outcome)
	}
	if tr.Output != "" || tr.Steps != 0 || tr.Mem != 0 || tr.Out != 0 {
		t.Fatalf("failed pre-flight must leave empty trace, got %#v", tr)
	}
	if ruleOf(err) != tr.Outcome {
		t.Fatalf("trace outcome %q disagrees with error rule %q", tr.Outcome, ruleOf(err))
	}
	// Mid-eval refusal: steps trip with consumption recorded.
	_, tr2, err := runtime.Run(context.Background(), "1 + 1", mustParse(t, "1 + 1"), checker.Host{Allow: allowAll},
		budget.Budget{Steps: 2, Mem: ampleMem, Out: ampleOut})
	if err == nil {
		t.Fatalf("Run with 2 steps expected steps-exceeded, got nil error")
	}
	if tr2.Outcome != "steps-exceeded" {
		t.Fatalf("Outcome = %q, want steps-exceeded", tr2.Outcome)
	}
	if tr2.Steps != 2 {
		t.Fatalf("Steps = %d, want 2 consumed at breach", tr2.Steps)
	}
}

// TestRunTraceArityRuleOutcome pins the checker-owned arity path at
// trace level: print() with zero args is an arity-mismatch from
// pre-flight (T14 moved builtin arity out of eval), so the trace
// carries rule arity-mismatch with empty emission.
func TestRunTraceArityRuleOutcome(t *testing.T) {
	const src = `print()`
	_, tr, err := runtime.Run(context.Background(), src, mustParse(t, src), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err == nil {
		t.Fatalf("Run(%q) expected arity-mismatch, got nil error", src)
	}
	if tr.Outcome != "arity-mismatch" {
		t.Fatalf("Outcome = %q, want arity-mismatch", tr.Outcome)
	}
	if tr.Output != "" {
		t.Fatalf("failed run must emit nothing, got %q", tr.Output)
	}
	if ruleOf(err) != tr.Outcome {
		t.Fatalf("trace outcome %q disagrees with error rule %q", tr.Outcome, ruleOf(err))
	}
}

// TestRunNilProgramTrace pins the R3-002 boundary at trace level: a
// nil program yields Nil with an ok trace and zero consumption.
func TestRunNilProgramTrace(t *testing.T) {
	res, tr, err := runtime.Run(context.Background(), "", nil, checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run(nil) unexpected error: %v", err)
	}
	if _, ok := res.Value.(runtime.Nil); !ok {
		t.Fatalf("Run(nil) value = %#v, want Nil", res.Value)
	}
	if tr.Outcome != trace.OutcomeOK || tr.Steps != 0 || tr.Mem != 0 || tr.Out != 0 {
		t.Fatalf("nil-prog trace must be ok with zero quotas, got %#v", tr)
	}
}
