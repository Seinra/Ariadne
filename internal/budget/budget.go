// Package budget is the single point where the unified budget is
// applied (S6): one Budget{Steps, Mem, Wall, Out} travels with every
// Run, and the Tracker enforces it node by node. Steps cost one per
// evaluated AST node (fail-closed), Mem is spent through Alloc in
// charged bytes (fail-closed, never runtime.MemStats), and Wall is
// derived into the run context; Out rides along ignored until T9.
//
// A zero Budget is deny-by-default: the first Step (or the first
// nonzero Alloc) fails with a typed *Error. Cancellation always
// precedes quota accounting: a done context reports rule cancelled
// even when every quota is exhausted (precedence: cancel > mem > steps).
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
	RuleCancelled     = "cancelled"
)

// Fixed memory charges in bytes (T8 table Q1). Every Alloc call site
// charges these deterministic values — never runtime.MemStats — so
// the same program under the same Budget breaches at the same node.
const (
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
)

// Budget is the unified execution quota (S6). Steps counts AST nodes
// evaluated (T7 enforced); Wall caps wall-clock time (T7 enforced via
// the run context); Mem caps bytes and Out caps output bytes — both
// stored from T7 but enforced only in T8/T9.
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

// spanPos projects a byte span to its error position. Line/column are
// a single-line projection (line 1, column offset+1): the tracker
// receives no source text, so only offset and span are exact — the
// same projection checker.Check uses.
func spanPos(span lexer.Span) lexer.Pos {
	return lexer.Pos{Offset: span.Start, Line: 1, Column: span.Start + 1}
}

// Tracker spends one Budget node by node. It is not safe for
// concurrent use: evaluation is single-threaded by construction.
type Tracker struct {
	remainingSteps int
	stepLimit      int
	remainingMem   int64
	memLimit       int64
}

// New opens a Tracker over limit. Steps and Mem are both spent by the
// tracker (Step and Alloc); Wall is derived into the run context by
// the caller (runtime.Run); Out waits for T9.
func New(limit Budget) *Tracker {
	return &Tracker{
		remainingSteps: limit.Steps,
		stepLimit:      limit.Steps,
		remainingMem:   limit.Mem,
		memLimit:       limit.Mem,
	}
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
			Pos:  spanPos(span),
			Span: span,
		}
	}
	if tracker.remainingSteps <= 0 {
		return &Error{
			Rule: RuleStepsExceeded,
			Msg:  fmt.Sprintf("steps exhausted (rule: %s, limit: %d steps)", RuleStepsExceeded, tracker.stepLimit),
			Pos:  spanPos(span),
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
			Pos:  spanPos(span),
			Span: span,
		}
	}
	if nbytes < 0 {
		return &Error{
			Rule: RuleMemExceeded,
			Msg:  fmt.Sprintf("memory exhausted (rule: %s, limit: %d bytes, need: %d bytes)", RuleMemExceeded, tracker.memLimit, nbytes),
			Pos:  spanPos(span),
			Span: span,
		}
	}
	if nbytes > tracker.remainingMem {
		return &Error{
			Rule: RuleMemExceeded,
			Msg:  fmt.Sprintf("memory exhausted (rule: %s, limit: %d bytes, need: %d bytes)", RuleMemExceeded, tracker.memLimit, nbytes),
			Pos:  spanPos(span),
			Span: span,
		}
	}
	tracker.remainingMem -= nbytes
	return nil
}
