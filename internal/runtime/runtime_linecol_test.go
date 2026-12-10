package runtime_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/runtime"
)

// T15: runtime faults on multi-line programs report the real line
// through the Run src — never the old single-line projection.
// Offsets and spans stay byte-exact (quota semantics untouched).
func TestRunFaultReportsRealPosition(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		rule     string
		wantSpan lexer.Span
		wantPos  lexer.Pos
	}{
		{
			name:     "division by zero on line 3",
			src:      "{\n1\n1 / 0 }",
			rule:     runtime.RuleDivByZero,
			wantSpan: lexer.Span{Start: 4, End: 9},
			wantPos:  lexer.Pos{Offset: 4, Line: 3, Column: 1},
		},
		{
			name:     "non-bool condition on line 2",
			src:      "{\nif 1 { 2 } }",
			rule:     runtime.RuleCondNotBool,
			wantSpan: lexer.Span{Start: 5, End: 6},
			wantPos:  lexer.Pos{Offset: 5, Line: 2, Column: 4},
		},
	}
	if len(tests) == 0 {
		t.Fatal("fault matrix is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src),
				checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err == nil {
				t.Fatalf("Run(%q) = nil, want %q", tc.src, tc.rule)
			}
			var runErr *runtime.Error
			if !errors.As(err, &runErr) {
				t.Fatalf("Run(%q) error type = %T, want *runtime.Error", tc.src, err)
			}
			if runErr.Rule != tc.rule {
				t.Fatalf("rule = %q, want %q", runErr.Rule, tc.rule)
			}
			if runErr.Span != tc.wantSpan {
				t.Fatalf("span = %+v, want %+v (offsets stay exact)", runErr.Span, tc.wantSpan)
			}
			if runErr.Pos != tc.wantPos {
				t.Fatalf("pos = %+v, want %+v (real line through the Run src)", runErr.Pos, tc.wantPos)
			}
		})
	}
}
