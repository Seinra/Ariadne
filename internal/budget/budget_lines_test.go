package budget_test

import (
	"context"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/lexer"
)

// T15 RED: the Tracker resolves positions through the source it
// receives in New (threaded from the caller's src), so quota
// refusals on multi-line programs report the real line — never the
// old single-line projection. Offsets and spans stay byte-exact.
func TestTrackerResolvesRealPosition(t *testing.T) {
	const src = "{\nfor x in 1 { x }\nx }"
	tracker := budget.New(budget.Budget{Steps: 100, Mem: 1024}, src)
	span := lexer.Span{Start: 19, End: 20}
	if err := tracker.Step(context.Background(), span); err != nil {
		t.Fatalf("Step unexpected error: %v", err)
	}
	if err := tracker.Alloc(context.Background(), span, 1<<20); err == nil {
		t.Fatal("Alloc = nil, want mem-exceeded")
	} else if budgetErr := mustBudgetError(t, err); budgetErr.Span != span {
		t.Fatalf("span = %+v, want %+v (spans stay exact)", budgetErr.Span, span)
	} else if want := (lexer.Pos{Offset: 19, Line: 3, Column: 1}); budgetErr.Pos != want {
		t.Fatalf("pos = %+v, want %+v (real line through New src)", budgetErr.Pos, want)
	}
}

func TestTrackerStepsExhaustedRealPosition(t *testing.T) {
	tracker := budget.New(budget.Budget{}, "{\n}")
	span := lexer.Span{Start: 2, End: 3}
	failErr := mustBudgetError(t, tracker.Step(context.Background(), span))
	if failErr.Rule != budget.RuleStepsExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleStepsExceeded)
	}
	if want := (lexer.Pos{Offset: 2, Line: 2, Column: 1}); failErr.Pos != want {
		t.Fatalf("pos = %+v, want %+v", failErr.Pos, want)
	}
}

func TestTrackerEmptySourceClampsPosition(t *testing.T) {
	// No source available: offsets clamp into the empty text, so a
	// refusal still carries a well-formed position instead of a lie.
	tracker := budget.New(budget.Budget{}, "")
	failErr := mustBudgetError(t, tracker.Step(context.Background(), lexer.Span{Start: 5, End: 6}))
	if want := (lexer.Pos{Offset: 0, Line: 1, Column: 1}); failErr.Pos != want {
		t.Fatalf("pos = %+v, want %+v (clamped)", failErr.Pos, want)
	}
	if failErr.Span != (lexer.Span{Start: 5, End: 6}) {
		t.Fatalf("span = %+v, want the exact span", failErr.Span)
	}
}
