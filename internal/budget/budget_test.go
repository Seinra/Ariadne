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
	tracker := budget.New(budget.Budget{Steps: 2}, "")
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
	tracker := budget.New(budget.Budget{}, "")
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
			tracker := budget.New(budget.Budget{Steps: 100}, "")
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
	tracker := budget.New(budget.Budget{}, "")
	failErr := mustBudgetError(t, tracker.Step(ended, testSpan()))
	if failErr.Rule != budget.RuleCancelled {
		t.Fatalf("rule = %q, want %q (cancel precedes steps)", failErr.Rule, budget.RuleCancelled)
	}
}

func TestTrackerMemChargedThroughAlloc(t *testing.T) {
	// T8 reason: Mem is no longer ignored — New stores the Mem quota
	// and Alloc spends it fail-closed. This replaces the T7
	// TestTrackerIgnoresMemAndOut premise that Mem rides along.
	tracker := budget.New(budget.Budget{Steps: 1, Mem: 8}, "")
	if err := tracker.Step(context.Background(), testSpan()); err != nil {
		t.Fatalf("step 1 unexpected error: %v", err)
	}
	if err := tracker.Alloc(context.Background(), testSpan(), 8); err != nil {
		t.Fatalf("alloc 8 unexpected error: %v", err)
	}
	failErr := mustBudgetError(t, tracker.Alloc(context.Background(), testSpan(), 1))
	if failErr.Rule != budget.RuleMemExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleMemExceeded)
	}
	// Steps are unaffected by Mem: the single step is already spent.
	stepErr := mustBudgetError(t, tracker.Step(context.Background(), testSpan()))
	if stepErr.Rule != budget.RuleStepsExceeded {
		t.Fatalf("rule = %q, want %q", stepErr.Rule, budget.RuleStepsExceeded)
	}
}

func TestTrackerAllocExactBoundary(t *testing.T) {
	// 8 of 8 bytes spend clean; the 9th fails closed.
	tracker := budget.New(budget.Budget{Steps: 2, Mem: 8}, "")
	if err := tracker.Alloc(context.Background(), testSpan(), 8); err != nil {
		t.Fatalf("alloc 8 unexpected error: %v", err)
	}
	failErr := mustBudgetError(t, tracker.Alloc(context.Background(), testSpan(), 1))
	if failErr.Rule != budget.RuleMemExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleMemExceeded)
	}
	if failErr.Rule != "mem-exceeded" {
		t.Fatalf("rule value = %q, want pinned %q", failErr.Rule, "mem-exceeded")
	}
	if !strings.Contains(failErr.Msg, budget.RuleMemExceeded) {
		t.Fatalf("msg %q does not name rule %q", failErr.Msg, budget.RuleMemExceeded)
	}
	if !strings.Contains(failErr.Msg, "limit: 8 bytes") {
		t.Fatalf("msg %q does not name the limit", failErr.Msg)
	}
	if !strings.Contains(failErr.Msg, "need: 1 bytes") {
		t.Fatalf("msg %q does not name the requested bytes", failErr.Msg)
	}
	if failErr.Span != testSpan() {
		t.Fatalf("span = %+v, want %+v", failErr.Span, testSpan())
	}
}

func TestTrackerAllocZeroBudgetFailsClosed(t *testing.T) {
	tracker := budget.New(budget.Budget{}, "")
	failErr := mustBudgetError(t, tracker.Alloc(context.Background(), testSpan(), 1))
	if failErr.Rule != budget.RuleMemExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleMemExceeded)
	}
}

func TestTrackerAllocZeroBytesSucceeds(t *testing.T) {
	// Nil costs 0 bytes: a zero charge never breaches, even on an
	// exhausted quota.
	tracker := budget.New(budget.Budget{}, "")
	if err := tracker.Alloc(context.Background(), testSpan(), 0); err != nil {
		t.Fatalf("alloc 0 unexpected error: %v", err)
	}
}

func TestTrackerAllocNegativeFailsClosed(t *testing.T) {
	// A negative charge is a caller bug: refuse, never credit. The
	// refusal names the caller bug, never exhaustion.
	tracker := budget.New(budget.Budget{Steps: 10, Mem: 1024}, "")
	failErr := mustBudgetError(t, tracker.Alloc(context.Background(), testSpan(), -1))
	if failErr.Rule != budget.RuleMemExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleMemExceeded)
	}
	if !strings.Contains(failErr.Msg, "caller bug") {
		t.Fatalf("msg %q does not name the caller bug", failErr.Msg)
	}
	if strings.Contains(failErr.Msg, "exhausted") {
		t.Fatalf("msg %q must not read as exhaustion", failErr.Msg)
	}
}

func TestTrackerAllocCancelBeatsMem(t *testing.T) {
	// Both bounds blown: the external cancel wins (documented
	// precedence cancel > mem), mirroring TestTrackerCancelBeatsSteps.
	ended, stop := context.WithCancel(context.Background())
	stop()
	tracker := budget.New(budget.Budget{}, "")
	failErr := mustBudgetError(t, tracker.Alloc(ended, testSpan(), 1))
	if failErr.Rule != budget.RuleCancelled {
		t.Fatalf("rule = %q, want %q (cancel precedes mem)", failErr.Rule, budget.RuleCancelled)
	}
}
func TestBudgetCarriesWall(t *testing.T) {
	limit := budget.Budget{Steps: 10, Wall: 50 * time.Millisecond}
	if limit.Wall != 50*time.Millisecond {
		t.Fatalf("wall = %v, want 50ms", limit.Wall)
	}
}
