package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/parser"
	"github.com/Seinra/ariadne/internal/runtime"
)

// ampleSteps covers every correct-case below without tripping the
// quota; exact quotas live in TestRunStepsExactBoundary.
const ampleSteps = 10000

// ampleMem lives in runtime_mem_test.go (same package): this file's
// T8 call-sites need both test files to compile. Kept there because
// it documents the mem-quota premise next to the mem boundaries.

func allowAll(string) bool { return true }

func denyAll(string) bool { return false }

func mustParse(t *testing.T, src string) *parser.Program {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("Parse(%q) unexpected error: %v", src, err)
	}
	return prog
}

// ruleOf extracts the S4 rule from any Ariadne phase error:
// pre-flight *checker.Error, budget *budget.Error, or eval
// *runtime.Error. Anything else yields "" and fails the caller.
func ruleOf(err error) string {
	var checkErr *checker.Error
	if errors.As(err, &checkErr) {
		return checkErr.Rule
	}
	var budgetErr *budget.Error
	if errors.As(err, &budgetErr) {
		return budgetErr.Rule
	}
	var runErr *runtime.Error
	if errors.As(err, &runErr) {
		return runErr.Rule
	}
	return ""
}

// resultKey folds a Run outcome into one comparable string for the
// determinism probes (mem + out fuzz share it): errors reduce to
// their message; clean runs compare value, output, and truncation
// flag — same value with different output is non-deterministic by
// definition (T9 reason: Result now carries the bounded emission).
func resultKey(res runtime.Result, err error) string {
	if err != nil {
		return "err:" + err.Error()
	}
	return fmt.Sprintf("val:%T:%#v|out:%q|trunc:%v", res.Value, res.Value, res.Output, res.Truncated)
}

func TestRunEvalCorrect(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		allow func(string) bool
		want  runtime.Value
	}{
		{name: "add-mul-precedence", src: "1 + 2 * 3", allow: allowAll, want: runtime.Int(7)},
		{name: "subtract", src: "10 - 4", allow: allowAll, want: runtime.Int(6)},
		{name: "divide-truncates", src: "(10 - 4) / 3", allow: allowAll, want: runtime.Int(2)},
		{name: "modulo", src: "10 % 3", allow: allowAll, want: runtime.Int(1)},
		{name: "unary-minus-literal", src: "-5", allow: allowAll, want: runtime.Int(-5)},
		{name: "unary-minus-expr", src: "-(2 + 3)", allow: allowAll, want: runtime.Int(-5)},
		{name: "string-concat", src: `"a" + "b"`, allow: allowAll, want: runtime.String("ab")},
		{name: "less", src: "1 < 2", allow: allowAll, want: runtime.Bool(true)},
		{name: "less-equal", src: "2 <= 2", allow: allowAll, want: runtime.Bool(true)},
		{name: "greater-false", src: "3 > 4", allow: allowAll, want: runtime.Bool(false)},
		{name: "greater-equal", src: "4 >= 4", allow: allowAll, want: runtime.Bool(true)},
		{name: "int-equal", src: "1 == 1", allow: allowAll, want: runtime.Bool(true)},
		{name: "int-not-equal", src: "1 != 2", allow: allowAll, want: runtime.Bool(true)},
		{name: "string-equal", src: `"a" == "a"`, allow: allowAll, want: runtime.Bool(true)},
		{name: "bool-equal", src: "true == true", allow: allowAll, want: runtime.Bool(true)},
		{name: "nil-equal", src: "nil == nil", allow: allowAll, want: runtime.Bool(true)},
		{name: "cross-kind-equal-false", src: `1 == "a"`, allow: allowAll, want: runtime.Bool(false)},
		{name: "nil-bool-equal-false", src: "nil == false", allow: allowAll, want: runtime.Bool(false)},
		{name: "cross-kind-not-equal", src: `1 != "a"`, allow: allowAll, want: runtime.Bool(true)},
		{name: "and", src: "true && false", allow: allowAll, want: runtime.Bool(false)},
		{name: "or", src: "false || true", allow: allowAll, want: runtime.Bool(true)},
		{name: "not-true", src: "!true", allow: allowAll, want: runtime.Bool(false)},
		{name: "not-false", src: "!false", allow: allowAll, want: runtime.Bool(true)},
		{name: "if-then", src: "if true { 1 } else { 2 }", allow: allowAll, want: runtime.Int(1)},
		{name: "if-else", src: "if false { 1 } else { 2 }", allow: allowAll, want: runtime.Int(2)},
		{name: "if-no-else-false-yields-nil", src: "if false { 1 }", allow: allowAll, want: runtime.Nil{}},
		{name: "if-no-else-true", src: "if true { 1 }", allow: allowAll, want: runtime.Int(1)},
		{name: "else-if-chain", src: "if false { 1 } else if true { 2 } else { 3 }", allow: allowAll, want: runtime.Int(2)},
		{name: "for-range-yields-last", src: "{ for i in 3 { i } }", allow: allowAll, want: runtime.Int(2)},
		{name: "for-zero-yields-nil", src: "{ for i in 0 { 1 } }", allow: allowAll, want: runtime.Nil{}},
		{name: "for-negative-yields-nil", src: "{ for i in -2 { i } }", allow: allowAll, want: runtime.Nil{}},
		{name: "for-nested", src: "{ for i in 2 { for j in 2 { j } } }", allow: allowAll, want: runtime.Int(1)},
		{name: "for-body-last-value", src: "{ for i in 2 { 10 i } }", allow: allowAll, want: runtime.Int(1)},
		{name: "call-allowed-yields-nil", src: "f(1, 2)", allow: allowAll, want: runtime.Nil{}},
		{name: "call-no-args-yields-nil", src: "f()", allow: allowAll, want: runtime.Nil{}},
		{name: "call-open-by-default", src: "f(1)", allow: nil, want: runtime.Nil{}},
		{name: "sequence-yields-last", src: "1\n2", allow: allowAll, want: runtime.Int(2)},
		{name: "block-yields-last", src: "{ 1 2 }", allow: allowAll, want: runtime.Int(2)},
		{name: "empty-program-yields-nil", src: "", allow: allowAll, want: runtime.Nil{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: tc.allow}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) unexpected error: %v", tc.src, err)
			}
			if res.Value != tc.want {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
		})
	}
}

func TestRunShortCircuitSkipsRHS(t *testing.T) {
	// f() yields nil: evaluating it under || or && would be a type
	// error, so success alone proves the right side never ran. The
	// exact quota (Program + Binary + Bool = 3) proves no hidden step.
	for _, tc := range []struct {
		name string
		src  string
		want runtime.Value
	}{
		{name: "or-true-skips", src: "true || f()", want: runtime.Bool(true)},
		{name: "and-false-skips", src: "false && f()", want: runtime.Bool(false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll}, budget.Budget{Steps: 3, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) unexpected error: %v", tc.src, err)
			}
			if res.Value != tc.want {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
		})
	}
}

func TestRunStepsExactBoundary(t *testing.T) {
	// Every AST node costs exactly 1 step on entry (Program and Block
	// included); counts below are hand-derived from the source shape.
	tests := []struct {
		name       string
		src        string
		exactSteps int
		want       runtime.Value
	}{
		{name: "literal", src: "1", exactSteps: 2, want: runtime.Int(1)},
		{name: "add", src: "1 + 2", exactSteps: 4, want: runtime.Int(3)},
		{name: "or-short", src: "true || false", exactSteps: 3, want: runtime.Bool(true)},
		{name: "or-long", src: "false || true", exactSteps: 4, want: runtime.Bool(true)},
		{name: "and-short", src: "false && true", exactSteps: 3, want: runtime.Bool(false)},
		{name: "if-taken-only", src: "if true { 1 } else { 2 }", exactSteps: 5, want: runtime.Int(1)},
		{name: "call-with-args", src: "f(1, 2)", exactSteps: 4, want: runtime.Nil{}},
		{name: "sequence", src: "1\n2", exactSteps: 3, want: runtime.Int(2)},
		{name: "empty", src: "", exactSteps: 1, want: runtime.Nil{}},
		{name: "for-two-iters", src: "{ for i in 2 { i } }", exactSteps: 8, want: runtime.Int(1)},
		{name: "for-zero-iters", src: "{ for i in 0 { 1 } }", exactSteps: 4, want: runtime.Nil{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll}, budget.Budget{Steps: tc.exactSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) with %d steps unexpected error: %v", tc.src, tc.exactSteps, err)
			}
			if res.Value != tc.want {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
			_, _, err = runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll}, budget.Budget{Steps: tc.exactSteps - 1, Mem: ampleMem, Out: ampleOut})
			if ruleOf(err) != budget.RuleStepsExceeded {
				t.Fatalf("Run(%q) with %d steps rule = %q, want %q (err: %v)",
					tc.src, tc.exactSteps-1, ruleOf(err), budget.RuleStepsExceeded, err)
			}
		})
	}
}

func TestRunFailClosed(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		allow    func(string) bool
		wantRule string
		wantIn   string
	}{
		{name: "unlisted-callee", src: "f(1)", allow: denyAll, wantRule: checker.RuleUnboundCallable, wantIn: "f"},
		{name: "unlisted-callee-no-args", src: "g()", allow: denyAll, wantRule: checker.RuleUnboundCallable, wantIn: "g"},
		{name: "unbound-name-preflight", src: "x", allow: allowAll, wantRule: checker.RuleUndefinedName, wantIn: "x"},
		{name: "for-string", src: `{ for i in "x" { i } }`, allow: allowAll, wantRule: runtime.RuleNotIterable, wantIn: "string"},
		{name: "for-bool", src: "{ for i in true { i } }", allow: allowAll, wantRule: runtime.RuleNotIterable, wantIn: "bool"},
		{name: "for-nil", src: "{ for i in nil { i } }", allow: allowAll, wantRule: runtime.RuleNotIterable, wantIn: "nil"},
		{name: "if-int-cond", src: "if 1 { 1 }", allow: allowAll, wantRule: runtime.RuleCondNotBool, wantIn: "bool"},
		{name: "if-string-cond", src: `if "x" { 1 }`, allow: allowAll, wantRule: runtime.RuleCondNotBool, wantIn: "bool"},
		{name: "if-nil-cond", src: "if nil { 1 }", allow: allowAll, wantRule: runtime.RuleCondNotBool, wantIn: "bool"},
		{name: "add-int-string", src: `1 + "a"`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "+"},
		{name: "sub-strings", src: `"a" - "b"`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "-"},
		{name: "and-non-bool", src: "true && 1", allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "&&"},
		{name: "not-non-bool", src: "!1", allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "!"},
		{name: "negate-bool", src: "-true", allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "-"},
		{name: "compare-int-string", src: `1 < "a"`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "<"},
		{name: "divide-by-zero", src: "1 / 0", allow: allowAll, wantRule: runtime.RuleDivByZero, wantIn: "/"},
		{name: "modulo-by-zero", src: "1 % 0", allow: allowAll, wantRule: runtime.RuleDivByZero, wantIn: "%"},
		{name: "int-out-of-range", src: "9999999999999999999999", allow: allowAll, wantRule: runtime.RuleIntOutOfRange, wantIn: "range"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: tc.allow}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err == nil {
				t.Fatalf("Run(%q) = nil error, want rule %q", tc.src, tc.wantRule)
			}
			if ruleOf(err) != tc.wantRule {
				t.Fatalf("Run(%q) rule = %q, want %q (err: %v)", tc.src, ruleOf(err), tc.wantRule, err)
			}
			if !strings.Contains(err.Error(), tc.wantIn) {
				t.Fatalf("Run(%q) error %q does not name %q", tc.src, err.Error(), tc.wantIn)
			}
			// Every refusal carries its span: the typed errors are
			// positioned, never bare strings.
			if !strings.Contains(err.Error(), "offset") {
				t.Fatalf("Run(%q) error %q carries no position", tc.src, err.Error())
			}
		})
	}
}

func TestRunWallCancelled(t *testing.T) {
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	expired, stopDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stopDeadline()

	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{name: "canceled", ctx: cancelled},
		{name: "deadline-exceeded", ctx: expired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runtime.Run(tc.ctx, "1", mustParse(t, "1"), checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if ruleOf(err) != budget.RuleCancelled {
				t.Fatalf("Run with %s context rule = %q, want %q (err: %v)",
					tc.name, ruleOf(err), budget.RuleCancelled, err)
			}
		})
	}
}

func TestRunWallDerivationKeepsCleanRun(t *testing.T) {
	// A Wall quota derives a timeout without disturbing a clean run
	// (T9 reason: Out is enforced at emission now, so the 1<<20 quota
	// covers the 1-byte emission of "1 + 1").
	res, _, err := runtime.Run(context.Background(), "1 + 1", mustParse(t, "1 + 1"), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: 1 << 20, Wall: time.Minute, Out: 1 << 20})
	if err != nil {
		t.Fatalf("Run unexpected error: %v", err)
	}
	if res.Value != runtime.Int(2) {
		t.Fatalf("Run = %#v, want %#v", res.Value, runtime.Int(2))
	}
}

func TestRunStringEscapesDecoded(t *testing.T) {
	// R3-001: evalString decoding pinned at Run level (newline/tab/quote/backslash/CR).
	for _, tc := range []struct {
		name string
		src  string
		want runtime.String
	}{
		{name: "newline", src: "\"a\\nb\"", want: "a\nb"},
		{name: "tab", src: "\"a\\tb\"", want: "a\tb"},
		{name: "quote", src: "\"a\\\"b\"", want: `a"b`},
		{name: "backslash", src: "\"a\\\\b\"", want: `a\b`},
		{name: "carriage", src: "\"a\\rb\"", want: "a\rb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) unexpected error: %v", tc.src, err)
			}
			if res.Value != tc.want {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
		})
	}
}

func TestRunNilProgramYieldsNil(t *testing.T) {
	// R3-002: documented nil-yields-nil boundary pinned (no steps charged).
	res, _, err := runtime.Run(context.Background(), "", nil, checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run(nil) unexpected error: %v", err)
	}
	if _, ok := res.Value.(runtime.Nil); !ok {
		t.Fatalf("Run(nil) = %#v, want runtime.Nil", res.Value)
	}
	if res.Output != "" {
		t.Fatalf("Run(nil) output = %q, want empty (nil prog emits nothing)", res.Output)
	}
	if res.Truncated {
		t.Fatal("Run(nil) truncated = true, want false")
	}
}
