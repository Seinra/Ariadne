package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/parser"
	"github.com/Seinra/ariadne/internal/runtime"
)

// ampleMem covers every correct-case below without tripping the quota;
// exact quotas live in TestRunMemExactBoundaries. It also serves the
// pre-existing tests in runtime_test.go, which pin steps, not bytes.
const ampleMem = 1 << 20

// memFuzzSeeds are the T8 fuzz seeds: each one also runs as a unit
// test (tiny-mem fails closed, ample-mem succeeds), so CI without
// -fuzz still pins them.
var memFuzzSeeds = []struct {
	name string
	src  string
}{
	{name: "giant-string", src: `"` + strings.Repeat("a", 4000) + `"`},
	{name: "big-for", src: "{ for i in 4000 { i } }"},
	{name: "deep-nesting", src: strings.Repeat("{ ", 64) + "1" + strings.Repeat(" }", 64)},
}

func TestRunMemExactBoundaries(t *testing.T) {
	// Every charge below is hand-derived from the T8 table:
	// Int 8B, Bool 1B, Nil 0, String len(decoded), concat len(a)+len(b),
	// binding len(name)+16, Block frame 32B.
	tests := []struct {
		name     string
		src      string
		exactMem int64
		want     runtime.Value
	}{
		{name: "int-costs-8", src: "1", exactMem: 8, want: runtime.Int(1)},
		{name: "bool-costs-1", src: "true", exactMem: 1, want: runtime.Bool(true)},
		{name: "nil-costs-0", src: "nil", exactMem: 0, want: runtime.Nil{}},
		{name: "string-decoded-len", src: `"a\nb"`, exactMem: 3, want: runtime.String("a\nb")},
		{name: "string-empty-costs-0", src: `""`, exactMem: 0, want: runtime.String("")},
		{name: "concat-sums-operands", src: `"ab" + "cd"`, exactMem: 8, want: runtime.String("abcd")},
		{name: "block-frame", src: "{ 1 }", exactMem: 40, want: runtime.Int(1)},
		{name: "nested-block-frames", src: "{ { 1 } }", exactMem: 72, want: runtime.Int(1)},
		{name: "for-bindings", src: "{ for i in 2 { i } }", exactMem: 138, want: runtime.Int(1)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), allowAll,
				budget.Budget{Steps: ampleSteps, Mem: tc.exactMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) with %d bytes unexpected error: %v", tc.src, tc.exactMem, err)
			}
			if res.Value != tc.want {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
			_, _, err = runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), allowAll,
				budget.Budget{Steps: ampleSteps, Mem: tc.exactMem - 1, Out: ampleOut})
			var memErr *budget.Error
			if !errors.As(err, &memErr) {
				t.Fatalf("Run(%q) with %d bytes error type = %T, want *budget.Error (err: %v)",
					tc.src, tc.exactMem-1, err, err)
			}
			if memErr.Rule != budget.RuleMemExceeded {
				t.Fatalf("Run(%q) rule = %q, want %q (err: %v)",
					tc.src, memErr.Rule, budget.RuleMemExceeded, err)
			}
			if !strings.Contains(err.Error(), "mem-exceeded") {
				t.Fatalf("Run(%q) error %q does not name the rule", tc.src, err.Error())
			}
			if !strings.Contains(err.Error(), "offset") {
				t.Fatalf("Run(%q) error %q carries no position", tc.src, err.Error())
			}
		})
	}
}

func TestRunMemPrecedence(t *testing.T) {
	// Mem beats steps: the single step covers Program, so the IntLit
	// alloc is the breach that aborts the run (both quotas blown, mem
	// reported).
	_, _, err := runtime.Run(context.Background(), "1", mustParse(t, "1"), allowAll,
		budget.Budget{Steps: 1, Mem: 0, Out: ampleOut})
	if ruleOf(err) != budget.RuleMemExceeded {
		t.Fatalf("mem+steps exhausted rule = %q, want %q (err: %v)",
			ruleOf(err), budget.RuleMemExceeded, err)
	}
	// Cancel beats mem and steps together: every quota blown, the
	// external cancel still wins.
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	_, _, err = runtime.Run(cancelled, "1", mustParse(t, "1"), allowAll,
		budget.Budget{})
	if ruleOf(err) != budget.RuleCancelled {
		t.Fatalf("cancel+quotas blown rule = %q, want %q (err: %v)",
			ruleOf(err), budget.RuleCancelled, err)
	}
}

func TestRunMemSeedsFailClosedOnTinyMem(t *testing.T) {
	for _, seed := range memFuzzSeeds {
		t.Run(seed.name, func(t *testing.T) {
			_, _, err := runtime.Run(context.Background(), seed.src, mustParse(t, seed.src), allowAll,
				budget.Budget{Steps: ampleSteps, Mem: 64, Out: ampleOut})
			if ruleOf(err) != budget.RuleMemExceeded {
				t.Fatalf("seed %q with 64 bytes rule = %q, want %q (err: %v)",
					seed.name, ruleOf(err), budget.RuleMemExceeded, err)
			}
		})
	}
}

func TestRunMemSeedsSucceedOnAmpleMem(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want runtime.Value
	}{
		{name: "giant-string", src: memFuzzSeeds[0].src, want: runtime.String(strings.Repeat("a", 4000))},
		{name: "big-for", src: memFuzzSeeds[1].src, want: runtime.Int(3999)},
		{name: "deep-nesting", src: memFuzzSeeds[2].src, want: runtime.Int(1)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), allowAll,
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("seed %q unexpected error: %v", tc.name, err)
			}
			if res.Value != tc.want {
				t.Fatalf("seed %q = %#v (len-sensitive), want %#v", tc.name, res.Value, tc.want)
			}
		})
	}
}

// resultKey folds a Run outcome into one comparable string for the
// determinism probe (T9 reason: Result now carries the bounded
// emission, so Output/Truncated join the key — same value with
// different output is non-deterministic by definition).
func resultKey(res runtime.Result, err error) string {
	if err != nil {
		return "err:" + err.Error()
	}
	return fmt.Sprintf("val:%T:%#v|out:%q|trunc:%v", res.Value, res.Value, res.Output, res.Truncated)
}

func FuzzRunMem(f *testing.F) {
	for _, seed := range memFuzzSeeds {
		f.Add(seed.src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		prog, err := parser.Parse(src)
		if err != nil {
			// Syntax is parser-owned: the fuzzer probes evaluation only.
			t.Skip("unparsable input")
		}
		limit := budget.Budget{Steps: 100000, Mem: 1 << 20, Out: 1 << 20}
		first, _, firstErr := runtime.Run(context.Background(), src, prog, allowAll, limit)
		second, _, secondErr := runtime.Run(context.Background(), src, prog, allowAll, limit)
		if resultKey(first, firstErr) != resultKey(second, secondErr) {
			t.Fatalf("non-deterministic run of %q: %#v/%v vs %#v/%v",
				src, first, firstErr, second, secondErr)
		}
		for _, runErr := range []error{firstErr, secondErr} {
			if runErr != nil && ruleOf(runErr) == "" {
				t.Fatalf("untyped error for %q: %T %v", src, runErr, runErr)
			}
		}
		// Tiny mem must stay typed too: mem-exceeded or a prior typed
		// refusal, never a panic or a raw error.
		_, _, tinyErr := runtime.Run(context.Background(), src, prog, allowAll,
			budget.Budget{Steps: 100000, Mem: 0})
		if tinyErr != nil && ruleOf(tinyErr) == "" {
			t.Fatalf("untyped error under Mem:0 for %q: %T %v", src, tinyErr, tinyErr)
		}
	})
}
