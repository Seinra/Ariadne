// Package budget is the single point where the unified budget is
// applied (S6): one Budget{Steps, Mem, Wall, Out} travels with every
// Run, and the Tracker enforces it node by node. Steps cost one per
// evaluated AST node (fail-closed), Mem is spent through Alloc in
// charged bytes (fail-closed, never runtime.MemStats), and Wall is
// derived into the run context, and Out caps output bytes at emission
// (T9: charged once, post-eval, in bytes like Mem).
//
// A zero Budget is deny-by-default: the first Step (or the first
// nonzero Alloc, or the first nonzero AddOut) fails with a typed
// *Error. Cancellation always precedes quota accounting: a done
// context reports rule cancelled even when every quota is exhausted
// (precedence: cancel > mem > steps > out).
//
// Only the standard library is used.
package budget

import (
	"context"
	"fmt"
	"time"

	"github.com/Seinra/ariadne/internal/lexer"
)

// Rule names carried by Error.Rule (S4 shape).
const (
	RuleStepsExceeded = "steps-exceeded"
	RuleMemExceeded   = "mem-exceeded"
	RuleOutExceeded   = "out-exceeded"
	RuleCancelled     = "cancelled"
)

// Fixed memory charges in bytes (T8 table Q1). Every Alloc call site
// charges these deterministic values — never runtime.MemStats — so
// the same program under the same Budget breaches at the same node.
const (
	// Memory unit table (charged exactly, never sampled): one int64
	// is 8 bytes, one bool is 1, a block frame reserves 32, and map
	// entries cost key bytes plus 16 overhead — the mirror width of
	// a runtime value slot. Estimates, not measurements: the quota
	// needs deterministic charges (same program, same budget, same
	// breach node), so every Alloc site charges from this table and
	// runtime.MemStats is never consulted.
	// IntBytes charges one Int value (8 bytes, int64). BoolBytes
	// charges one Bool value (1 byte). Nil costs 0: a zero charge
	// never breaches, even on an exhausted quota.
	IntBytes  = 8
	BoolBytes = 1
	// FrameBytes charges one Block level: depth needs no magic cap
	// because the quota bounds it with the same mem-exceeded error.
	FrameBytes = 32
	// BindingOverhead adds to len(name) on every for-binding write
	// to the bound map.
	BindingOverhead = 16
	// Memory unit table (charged exactly, never sampled): one int64
	// is 8 bytes, one bool is 1, a block frame reserves 32, and map
	// entries cost key bytes plus 16 overhead — the mirror width of
	// a runtime value slot. Estimates, not measurements: the quota
	// needs deterministic charges (same program, same budget, same
	// breach node), so every Alloc site charges from this table and
	// runtime.MemStats is never consulted.
	// ListSlotBytes charges one List slot per element: the container
	// row, elements charge their own literals.
	ListSlotBytes = 8
	// DictEntryOverhead adds to len(key) on every dict entry (T11
	// Q1): key bytes plus map-entry overhead, mirroring bindings.
	DictEntryOverhead = 16
)

// Budget is the unified execution quota (S6). Steps counts AST nodes
// evaluated (T7 enforced); Wall caps wall-clock time (T7 enforced via
// the run context); Mem caps bytes (stored from T7, enforced since
// T8); Out caps output bytes (stored from T7, enforced since T9 —
// charged once at emission, post-eval, in bytes like Mem).
type Budget struct {
	Steps int
	Mem   int64
	Wall  time.Duration
	Out   int
}

// Error is a typed budget refusal naming its rule (S4 shape).
type Error struct {
	Rule string
	Msg  string
	Pos  lexer.Pos
	Span lexer.Span
}

// Error implements error.
func (e *Error) Error() string {
	return fmt.Sprintf("budget: %s at line %d column %d (offset %d) (rule: %s)",
		e.Msg, e.Pos.Line, e.Pos.Column, e.Pos.Offset, e.Rule)
}

// spanPos resolves a byte span through the Tracker's source: the
// single shared projection every refusal in this package uses.
func (tracker *Tracker) spanPos(span lexer.Span) lexer.Pos {
	return tracker.lines.Resolve(span.Start)
}

// Tracker spends one Budget node by node. It is not safe for
// concurrent use: evaluation is single-threaded by construction.
// lines resolves every refusal through the source New received.
type Tracker struct {
	remainingSteps int
	stepLimit      int
	remainingMem   int64
	memLimit       int64
	remainingOut   int
	outLimit       int
	lines          lexer.LineTable
}

// New opens a Tracker over limit, resolving positions through src
// (the caller's source text: Run passes its src, tests their own).
// An empty src clamps out-of-range offsets to line 1 column 1
// while spans stay exact.
func New(limit Budget, src string) *Tracker {
	return &Tracker{
		remainingSteps: limit.Steps,
		stepLimit:      limit.Steps,
		remainingMem:   limit.Mem,
		memLimit:       limit.Mem,
		remainingOut:   limit.Out,
		outLimit:       limit.Out,
		lines:          lexer.NewLineTable(src),
	}
}

// UsedSteps reports consumed steps (limit minus remaining) for the
// S7 trace artifact. Runtime reads it once per Run, post-eval, so
// the trace cites exact consumption.
func (tracker *Tracker) UsedSteps() int {
	return tracker.stepLimit - tracker.remainingSteps
}

// UsedMem reports consumed Mem bytes for the S7 trace artifact.
func (tracker *Tracker) UsedMem() int64 {
	return tracker.memLimit - tracker.remainingMem
}

// UsedOut reports consumed Out bytes for the S7 trace artifact.
func (tracker *Tracker) UsedOut() int {
	return tracker.outLimit - tracker.remainingOut
}

// Step spends exactly one step for the node at span. A done context
// fails first with rule cancelled (naming the context cause); an
// exhausted quota fails with rule steps-exceeded (naming the rule and
// the step limit). Success consumes one step and reports nil.
func (tracker *Tracker) Step(ctx context.Context, span lexer.Span) error {
	if cause := ctx.Err(); cause != nil {
		return &Error{
			Rule: RuleCancelled,
			Msg:  fmt.Sprintf("cancelled: %v (rule: %s)", cause, RuleCancelled),
			Pos:  tracker.spanPos(span),
			Span: span,
		}
	}
	if tracker.remainingSteps <= 0 {
		return &Error{
			Rule: RuleStepsExceeded,
			Msg:  fmt.Sprintf("steps exhausted (rule: %s, limit: %d steps)", RuleStepsExceeded, tracker.stepLimit),
			Pos:  tracker.spanPos(span),
			Span: span,
		}
	}
	tracker.remainingSteps--
	return nil
}

// Alloc spends nbytes of the Mem quota for the node at span. A done
// context fails first with rule cancelled; a negative charge fails
// closed (caller bug: refuse, never credit); a charge past the
// remaining quota fails with rule mem-exceeded, naming the rule, the
// limit, and the requested bytes (S4 shape). Success consumes the
// bytes and reports nil. A zero charge always succeeds on a live
// context: Nil costs nothing by table.
func (tracker *Tracker) Alloc(ctx context.Context, span lexer.Span, nbytes int64) error {
	if cause := ctx.Err(); cause != nil {
		return &Error{
			Rule: RuleCancelled,
			Msg:  fmt.Sprintf("cancelled: %v (rule: %s)", cause, RuleCancelled),
			Pos:  tracker.spanPos(span),
			Span: span,
		}
	}
	if nbytes < 0 {
		return &Error{
			Rule: RuleMemExceeded,
			Msg:  fmt.Sprintf("negative mem charge refused (caller bug, rule: %s, need: %d bytes)", RuleMemExceeded, nbytes),
			Pos:  tracker.spanPos(span),
			Span: span,
		}
	}
	if nbytes > tracker.remainingMem {
		return &Error{
			Rule: RuleMemExceeded,
			Msg:  fmt.Sprintf("memory exhausted (rule: %s, limit: %d bytes, need: %d bytes)", RuleMemExceeded, tracker.memLimit, nbytes),
			Pos:  tracker.spanPos(span),
			Span: span,
		}
	}
	tracker.remainingMem -= nbytes
	return nil
}

// AddOut spends nbytes of the Out quota for the emission at span.
// The runtime calls it exactly once per Run, post-eval, with the
// total emission bytes (prints plus rendered final value). A done
// context fails first with rule cancelled (cancel beats emission);
// a negative charge fails closed (caller bug: refuse, never credit);
// a charge past the remaining quota fails with rule out-exceeded,
// naming the rule, the limit, and the requested bytes (S4 shape).
// Success consumes the bytes and reports nil. A zero charge always
// succeeds on a live context.
func (tracker *Tracker) AddOut(ctx context.Context, span lexer.Span, nbytes int) error {
	if cause := ctx.Err(); cause != nil {
		return &Error{
			Rule: RuleCancelled,
			Msg:  fmt.Sprintf("cancelled: %v (rule: %s)", cause, RuleCancelled),
			Pos:  tracker.spanPos(span),
			Span: span,
		}
	}
	if nbytes < 0 {
		return &Error{
			Rule: RuleOutExceeded,
			Msg:  fmt.Sprintf("negative out charge refused (caller bug, rule: %s, need: %d bytes)", RuleOutExceeded, nbytes),
			Pos:  tracker.spanPos(span),
			Span: span,
		}
	}
	if nbytes > tracker.remainingOut {
		return &Error{
			Rule: RuleOutExceeded,
			Msg:  fmt.Sprintf("output exhausted (rule: %s, limit: %d bytes, need: %d bytes)", RuleOutExceeded, tracker.outLimit, nbytes),
			Pos:  tracker.spanPos(span),
			Span: span,
		}
	}
	tracker.remainingOut -= nbytes
	return nil
}
