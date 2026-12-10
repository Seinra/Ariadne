package budget_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
)

// T9 reason: Out is no longer ignored — New stores the Out quota and
// AddOut spends it fail-closed in bytes (like Mem since T8, see
// TestTrackerMemChargedThroughAlloc). A zero Out denies any nonzero
// emission; a zero charge never breaches.

func TestTrackerOutExactBoundary(t *testing.T) {
	tracker := budget.New(budget.Budget{Steps: 1, Mem: 1, Out: 8}, "")
	if err := tracker.AddOut(context.Background(), testSpan(), 8); err != nil {
		t.Fatalf("addout 8 unexpected error: %v", err)
	}
	failErr := mustBudgetError(t, tracker.AddOut(context.Background(), testSpan(), 1))
	if failErr.Rule != budget.RuleOutExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleOutExceeded)
	}
	if failErr.Rule != "out-exceeded" {
		t.Fatalf("rule value = %q, want pinned %q", failErr.Rule, "out-exceeded")
	}
	if !strings.Contains(failErr.Msg, budget.RuleOutExceeded) {
		t.Fatalf("msg %q does not name rule %q", failErr.Msg, budget.RuleOutExceeded)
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

func TestTrackerOutZeroBudgetFailsClosed(t *testing.T) {
	tracker := budget.New(budget.Budget{}, "")
	failErr := mustBudgetError(t, tracker.AddOut(context.Background(), testSpan(), 1))
	if failErr.Rule != budget.RuleOutExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleOutExceeded)
	}
}

func TestTrackerOutZeroBytesSucceeds(t *testing.T) {
	// A zero charge never breaches, even on an exhausted quota —
	// mirroring TestTrackerAllocZeroBytesSucceeds.
	tracker := budget.New(budget.Budget{}, "")
	if err := tracker.AddOut(context.Background(), testSpan(), 0); err != nil {
		t.Fatalf("addout 0 unexpected error: %v", err)
	}
}

func TestTrackerOutNegativeFailsClosed(t *testing.T) {
	// A negative charge is a caller bug: refuse, never credit. The
	// refusal names the caller bug, never exhaustion.
	tracker := budget.New(budget.Budget{Steps: 10, Mem: 1024, Out: 1024}, "")
	failErr := mustBudgetError(t, tracker.AddOut(context.Background(), testSpan(), -1))
	if failErr.Rule != budget.RuleOutExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleOutExceeded)
	}
	if !strings.Contains(failErr.Msg, "caller bug") {
		t.Fatalf("msg %q does not name the caller bug", failErr.Msg)
	}
	if strings.Contains(failErr.Msg, "exhausted") {
		t.Fatalf("msg %q must not read as exhaustion", failErr.Msg)
	}
}

func TestTrackerOutCancelBeatsOut(t *testing.T) {
	// Both bounds blown: the external cancel wins (documented
	// precedence cancel > mem > steps > out).
	ended, stop := context.WithCancel(context.Background())
	stop()
	tracker := budget.New(budget.Budget{}, "")
	failErr := mustBudgetError(t, tracker.AddOut(ended, testSpan(), 1))
	if failErr.Rule != budget.RuleCancelled {
		t.Fatalf("rule = %q, want %q (cancel precedes out)", failErr.Rule, budget.RuleCancelled)
	}
}

func TestTrackerOutIndependentFromStepsMem(t *testing.T) {
	// Blowing Out leaves Steps and Mem spendable: quotas never cross.
	tracker := budget.New(budget.Budget{Steps: 5, Mem: 5, Out: 0}, "")
	failErr := mustBudgetError(t, tracker.AddOut(context.Background(), testSpan(), 1))
	if failErr.Rule != budget.RuleOutExceeded {
		t.Fatalf("rule = %q, want %q", failErr.Rule, budget.RuleOutExceeded)
	}
	if err := tracker.Step(context.Background(), testSpan()); err != nil {
		t.Fatalf("step after out-exhaustion unexpected error: %v", err)
	}
	if err := tracker.Alloc(context.Background(), testSpan(), 5); err != nil {
		t.Fatalf("alloc after out-exhaustion unexpected error: %v", err)
	}
}
