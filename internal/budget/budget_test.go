package budget_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/lexer"
)

func testSpan() lexer.Span { return lexer.Span{Start: 0, End: 1} }

func mustBudgetError(t *testing.T, err error) *budget.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want *budget.Error")
	}
	var budgetErr *budget.Error
	if !errors.As(err, &budgetErr) {
		t.Fatalf("error type = %T, want *budget.Error", err)
	}
	return budgetErr
}

func TestTrackerExactStepsBoundary(t *testing.T) {
	// Two nodes charged: the third Step must fail closed.
	tracker := budget.New(budget.Budget{Steps: 2})
	if err := tracker.Step(context.Background(), testSpan()); err != nil {
		t.Fatalf("step 1 unexpected error: %v", err)
	}
	if err := tracker.Step(context.Background(), testSpan()); err != nil {
		t.Fatalf("step 2 unexpected error: %v", err)
	}
	failErr := mustBudgetError(t, tracker.Step(context.Background(), testSpan()))
	if failErr.Rule != budget.RuleStepsExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleStepsExceeded)
	}
	if !strings.Contains(failErr.Msg, budget.RuleStepsExceeded) {
		t.Fatalf("msg %q does not name rule %q", failErr.Msg, budget.RuleStepsExceeded)
	}
	if !strings.Contains(failErr.Msg, "2") {
		t.Fatalf("msg %q does not name the limit", failErr.Msg)
	}
	if failErr.Span != testSpan() {
		t.Fatalf("span = %+v, want %+v", failErr.Span, testSpan())
	}
}

func TestTrackerZeroBudgetFailsClosed(t *testing.T) {
	tracker := budget.New(budget.Budget{})
	failErr := mustBudgetError(t, tracker.Step(context.Background(), testSpan()))
	if failErr.Rule != budget.RuleStepsExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleStepsExceeded)
	}
}

func TestTrackerCancelledContext(t *testing.T) {
	tests := []struct {
		name  string
		ctxOf func() context.Context
	}{
		{name: "canceled", ctxOf: func() context.Context {
			ended, stop := context.WithCancel(context.Background())
			stop()
			return ended
		}},
		{name: "deadline-exceeded", ctxOf: func() context.Context {
			ended, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer stop()
			return ended
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tracker := budget.New(budget.Budget{Steps: 100})
			failErr := mustBudgetError(t, tracker.Step(tc.ctxOf(), testSpan()))
			if failErr.Rule != budget.RuleCancelled {
				t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleCancelled)
			}
			if !strings.Contains(failErr.Msg, budget.RuleCancelled) {
				t.Fatalf("msg %q does not name rule %q", failErr.Msg, budget.RuleCancelled)
			}
		})
	}
}

func TestTrackerCancelBeatsSteps(t *testing.T) {
	// Both bounds blown: the external cancel wins (documented precedence).
	ended, stop := context.WithCancel(context.Background())
	stop()
	tracker := budget.New(budget.Budget{})
	failErr := mustBudgetError(t, tracker.Step(ended, testSpan()))
	if failErr.Rule != budget.RuleCancelled {
		t.Fatalf("rule = %q, want %q (cancel precedes steps)", failErr.Rule, budget.RuleCancelled)
	}
}

func TestTrackerIgnoresMemAndOut(t *testing.T) {
	// Mem/Out ride along until T8/T9: they must not consume steps.
	tracker := budget.New(budget.Budget{Steps: 1, Mem: 1, Out: 1 << 20})
	if err := tracker.Step(context.Background(), testSpan()); err != nil {
		t.Fatalf("step 1 unexpected error: %v", err)
	}
	failErr := mustBudgetError(t, tracker.Step(context.Background(), testSpan()))
	if failErr.Rule != budget.RuleStepsExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleStepsExceeded)
	}
}

func TestBudgetCarriesWall(t *testing.T) {
	limit := budget.Budget{Steps: 10, Wall: 50 * time.Millisecond}
	if limit.Wall != 50*time.Millisecond {
		t.Fatalf("wall = %v, want 50ms", limit.Wall)
	}
}
