// Package budget is the single point where the unified T7 budget is
// applied (S6): one Budget{Steps, Mem, Wall, Out} travels with every
// Run, and the Tracker enforces it node by node. T7 enforces Steps
// (one per evaluated AST node, fail-closed) and Wall (via the context
// deadline); Mem and Out ride along ignored until T8/T9.
//
// A zero Budget is deny-by-default: the first Step fails with a typed
// *Error (rule steps-exceeded). Cancellation always precedes step
// accounting: a done context reports rule cancelled even when steps
// remain (or are already exhausted).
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
	RuleCancelled     = "cancelled"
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
	remaining int
	limit     int
}

// New opens a Tracker over limit. Mem, Wall and Out are carried, not
// spent, by the tracker: Wall is derived into the run context by the
// caller (runtime.Run), Mem/Out wait for T8/T9.
func New(limit Budget) *Tracker {
	return &Tracker{remaining: limit.Steps, limit: limit.Steps}
}

// Step spends exactly one step for the node at span. A done context
// fails first with rule cancelled (naming the context cause); an
// exhausted quota fails with rule steps-exceeded (naming the rule and
// the step limit). Success consumes one step and reports nil.
func (t *Tracker) Step(ctx context.Context, span lexer.Span) error {
	if cause := ctx.Err(); cause != nil {
		return &Error{
			Rule: RuleCancelled,
			Msg:  fmt.Sprintf("cancelled: %v (rule: %s)", cause, RuleCancelled),
			Pos:  spanPos(span),
			Span: span,
		}
	}
	if t.remaining <= 0 {
		return &Error{
			Rule: RuleStepsExceeded,
			Msg:  fmt.Sprintf("steps exhausted (rule: %s, limit: %d steps)", RuleStepsExceeded, t.limit),
			Pos:  spanPos(span),
			Span: span,
		}
	}
	t.remaining--
	return nil
}
