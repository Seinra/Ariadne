package runtime_test

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/parser"
	"github.com/Seinra/ariadne/internal/runtime"
)

// ampleOut covers every correct-case emission without tripping the
// quota; exact quotas live in TestRunOutExactBoundaries. It joins
// ampleSteps/ampleMem as the third ample quota (T9 reason: Out is
// enforced at emission now — New no longer ignores it — so every Run
// carries an explicit Out quota, mirroring the T8 Mem update).
const ampleOut = 1 << 20

func TestRunOutExactBoundaries(t *testing.T) {
	// Emission = concat(print renders in order) + render(final value),
	// no separators; every byte below is hand-derived from that shape.
	tests := []struct {
		name     string
		src      string
		emission string
		want     runtime.Value
	}{
		{name: "int-renders-decimal", src: "1", emission: "1", want: runtime.Int(1)},
		{name: "string-renders-raw", src: `"ab"`, emission: "ab", want: runtime.String("ab")},
		{name: "bool-renders-canonical", src: "true", emission: "true", want: runtime.Bool(true)},
		{name: "nil-renders-canonical", src: "nil", emission: "nil", want: runtime.Nil{}},
		{name: "empty-program-renders-nil", src: "", emission: "nil", want: runtime.Nil{}},
		{name: "print-appends-before-final", src: `print("ab")`, emission: "abnil", want: runtime.Nil{}},
		{name: "prints-accumulate-in-order", src: "print(\"a\")\nprint(\"b\")", emission: "abnil", want: runtime.Nil{}},
		{name: "print-renders-arg-value", src: `print(1 + 2)`, emission: "3nil", want: runtime.Nil{}},
		{name: "call-without-print-emits-final-only", src: "f(1, 2)", emission: "nil", want: runtime.Nil{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			exact := len(tc.emission)
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: exact})
			if err != nil {
				t.Fatalf("Run(%q) with %d out bytes unexpected error: %v", tc.src, exact, err)
			}
			if res.Value != tc.want {
				t.Fatalf("Run(%q) value = %#v, want %#v", tc.src, res.Value, tc.want)
			}
			if res.Output != tc.emission {
				t.Fatalf("Run(%q) output = %q, want %q", tc.src, res.Output, tc.emission)
			}
			if res.Truncated {
				t.Fatalf("Run(%q) truncated = true, want false for %d-byte emission", tc.src, exact)
			}
			_, _, err = runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: exact - 1})
			if ruleOf(err) != budget.RuleOutExceeded {
				t.Fatalf("Run(%q) with %d out bytes rule = %q, want %q (err: %v)",
					tc.src, exact-1, ruleOf(err), budget.RuleOutExceeded, err)
			}
			if !strings.Contains(err.Error(), "out-exceeded") {
				t.Fatalf("Run(%q) error %q does not name the rule", tc.src, err.Error())
			}
			if !strings.Contains(err.Error(), "offset") {
				t.Fatalf("Run(%q) error %q carries no position", tc.src, err.Error())
			}
		})
	}
}

func TestRunOutExceededNamesRuleLimitBytes(t *testing.T) {
	// S4 shape: the refusal names the rule, the quota, and the bytes.
	_, _, err := runtime.Run(context.Background(), `"ab"`, mustParse(t, `"ab"`), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: 1})
	if ruleOf(err) != budget.RuleOutExceeded {
		t.Fatalf("rule = %q, want %q (err: %v)", ruleOf(err), budget.RuleOutExceeded, err)
	}
	if !strings.Contains(err.Error(), "limit: 1 bytes") {
		t.Fatalf("error %q does not name the limit", err.Error())
	}
	if !strings.Contains(err.Error(), "need: 2 bytes") {
		t.Fatalf("error %q does not name the requested bytes", err.Error())
	}
}

func TestRunPrintGateAndArity(t *testing.T) {
	// Open allow (nil, mirroring Check) runs print and renders the arg;
	// denyAll rejects it at pre-flight with unbound-callable, like
	// every other callee — no registry, the same hook gates print.
	res, _, err := runtime.Run(context.Background(), `print("x")`, mustParse(t, `print("x")`), checker.Host{},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run print with nil allow unexpected error: %v", err)
	}
	if _, ok := res.Value.(runtime.Nil); !ok {
		t.Fatalf("Run print value = %#v, want runtime.Nil", res.Value)
	}
	if res.Output != "xnil" {
		t.Fatalf("Run print output = %q, want %q", res.Output, "xnil")
	}
	_, _, err = runtime.Run(context.Background(), `print("x")`, mustParse(t, `print("x")`), checker.Host{Allow: denyAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if ruleOf(err) != checker.RuleUnboundCallable {
		t.Fatalf("denyAll print rule = %q, want %q (err: %v)",
			ruleOf(err), checker.RuleUnboundCallable, err)
	}
	// T14: la aridad de print vive en el checker (builtins del lenguaje,
	// nunca del registry): cualquier conteo distinto de 1 frena en
	// pre-vuelo con arity-mismatch. El chequeo de eval queda como
	// defensa interior.
	for _, src := range []string{`print()`, `print("a", "b")`} {
		_, _, err := runtime.Run(context.Background(), src, mustParse(t, src), checker.Host{Allow: allowAll},
			budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
		if ruleOf(err) != checker.RuleArityMismatch {
			t.Fatalf("Run(%q) rule = %q, want %q (err: %v)",
				src, ruleOf(err), checker.RuleArityMismatch, err)
		}
		if !strings.Contains(err.Error(), "print") {
			t.Fatalf("Run(%q) error %q does not name print", src, err.Error())
		}
	}
}

func TestRunOutPrecedence(t *testing.T) {
	// Cancel beats a blown emission quota: the single post-eval Out
	// charge checks the context first.
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	_, _, err := runtime.Run(cancelled, `"ab"`, mustParse(t, `"ab"`), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: 0})
	if ruleOf(err) != budget.RuleCancelled {
		t.Fatalf("cancel+out blown rule = %q, want %q (err: %v)",
			ruleOf(err), budget.RuleCancelled, err)
	}
	// Steps beats out: the IntLit step fails before emission is ever
	// measured (Out is charged once, post-eval).
	_, _, err = runtime.Run(context.Background(), "1", mustParse(t, "1"), checker.Host{Allow: allowAll},
		budget.Budget{Steps: 1, Mem: ampleMem, Out: 0})
	if ruleOf(err) != budget.RuleStepsExceeded {
		t.Fatalf("steps+out blown rule = %q, want %q (err: %v)",
			ruleOf(err), budget.RuleStepsExceeded, err)
	}
	// Mem beats out: the IntLit alloc fails before emission is ever
	// measured.
	_, _, err = runtime.Run(context.Background(), "1", mustParse(t, "1"), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: 0, Out: 0})
	if ruleOf(err) != budget.RuleMemExceeded {
		t.Fatalf("mem+out blown rule = %q, want %q (err: %v)",
			ruleOf(err), budget.RuleMemExceeded, err)
	}
	// Out alone: full eval succeeds, then the emission charge fails.
	_, _, err = runtime.Run(context.Background(), "1", mustParse(t, "1"), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: 0})
	if ruleOf(err) != budget.RuleOutExceeded {
		t.Fatalf("out blown rule = %q, want %q (err: %v)",
			ruleOf(err), budget.RuleOutExceeded, err)
	}
}

func TestTijeraMarkerMatchesLimit(t *testing.T) {
	// Verbatim Astrin piso: the marker derives from the 16 KiB limit so
	// the text can never drift from the cap (router.go:13-18).
	if runtime.TijeraLimit != 16*1024 {
		t.Fatalf("TijeraLimit = %d, want %d", runtime.TijeraLimit, 16*1024)
	}
	if want := "...[tijera: truncated at 16384 bytes]"; runtime.TijeraMarker != want {
		t.Fatalf("TijeraMarker = %q, want %q", runtime.TijeraMarker, want)
	}
}

func TestRunTijeraBoundaries(t *testing.T) {
	// Emission at exactly the cap passes through untouched; one byte
	// over truncates with the marker inside the cap and the flag set —
	// mirroring Astrin router_test cap/cap+1.
	full := strings.Repeat("a", runtime.TijeraLimit)
	res, _, err := runtime.Run(context.Background(), `"`+full+`"`, mustParse(t, `"`+full+`"`), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: 1 << 20, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run cap-size emission unexpected error: %v", err)
	}
	if res.Truncated {
		t.Fatal("cap-size emission truncated = true, want false")
	}
	if res.Output != full {
		t.Fatal("cap-size emission was modified without truncating")
	}
	over := strings.Repeat("a", runtime.TijeraLimit+1)
	res, _, err = runtime.Run(context.Background(), `"`+over+`"`, mustParse(t, `"`+over+`"`), checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: 1 << 20, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run cap+1 emission unexpected error: %v", err)
	}
	if !res.Truncated {
		t.Fatal("cap+1 emission truncated = false, want true")
	}
	if len(res.Output) > runtime.TijeraLimit {
		t.Fatalf("emitted %d bytes, want <= %d (marker counts inside the cap)",
			len(res.Output), runtime.TijeraLimit)
	}
	if !strings.HasSuffix(res.Output, runtime.TijeraMarker) {
		t.Fatal("truncated emission carries no marker")
	}
	if !strings.HasPrefix(res.Output, over[:runtime.TijeraLimit-len(runtime.TijeraMarker)]) {
		t.Fatal("truncated emission does not preserve the leading bytes under the marker")
	}
}

func TestBoundNeverSilent(t *testing.T) {
	// Authoritative flag and marker agree in both directions; silent
	// truncation never ships.
	for _, in := range []string{"", "hi", strings.Repeat("a", runtime.TijeraLimit), strings.Repeat("a", runtime.TijeraLimit+1), strings.Repeat("b", 64<<10)} {
		out, truncated := runtime.Bound(in)
		hasMarker := strings.HasSuffix(out, runtime.TijeraMarker)
		if truncated != hasMarker {
			t.Fatalf("len=%d: truncated=%v but marker present=%v", len(in), truncated, hasMarker)
		}
		if truncated {
			if len(out) > runtime.TijeraLimit {
				t.Fatalf("len=%d: emitted %d bytes, want <= %d", len(in), len(out), runtime.TijeraLimit)
			}
			if !strings.HasPrefix(out, in[:runtime.TijeraLimit-len(runtime.TijeraMarker)]) {
				t.Fatalf("len=%d: truncated output drops leading bytes", len(in))
			}
		} else if out != in {
			t.Fatalf("len=%d: Bound modified content it did not truncate", len(in))
		}
	}
}

func TestBoundKeepsValidUTF8(t *testing.T) {
	in := strings.Repeat("é", runtime.TijeraLimit) // 2 bytes each: over cap in bytes
	out, truncated := runtime.Bound(in)
	if !truncated {
		t.Fatal("expected multibyte input over the byte cap to truncate")
	}
	if !utf8.ValidString(out) {
		t.Fatal("Bound split a rune: output is not valid UTF-8")
	}
}

// outFuzzSeeds are the T9 print/output seeds: each one also runs as a
// unit test (ample quotas succeed with the exact emission, Out:0 fails
// closed), so CI without -fuzz still pins them.
var outFuzzSeeds = []struct {
	name string
	src  string
}{
	{name: "print-hello", src: `print("hi")`},
	{name: "print-big", src: `print("` + strings.Repeat("b", 4000) + `")`},
}

func TestRunOutSeedsPinnedAsUnit(t *testing.T) {
	for _, seed := range outFuzzSeeds {
		t.Run(seed.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), seed.src, mustParse(t, seed.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("seed %q unexpected error: %v", seed.name, err)
			}
			if _, ok := res.Value.(runtime.Nil); !ok {
				t.Fatalf("seed %q value = %#v, want runtime.Nil", seed.name, res.Value)
			}
			if res.Truncated {
				t.Fatalf("seed %q truncated = true, want false", seed.name)
			}
			if !strings.HasSuffix(res.Output, "nil") {
				t.Fatalf("seed %q output = %q, want final nil rendered last", seed.name, res.Output)
			}
			_, _, err = runtime.Run(context.Background(), seed.src, mustParse(t, seed.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: 0})
			if ruleOf(err) != budget.RuleOutExceeded {
				t.Fatalf("seed %q with Out:0 rule = %q, want %q (err: %v)",
					seed.name, ruleOf(err), budget.RuleOutExceeded, err)
			}
		})
	}
}

func FuzzRunOut(f *testing.F) {
	for _, seed := range outFuzzSeeds {
		f.Add(seed.src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		prog, err := parser.Parse(src)
		if err != nil {
			// Syntax is parser-owned: the fuzzer probes evaluation only.
			t.Skip("unparsable input")
		}
		limit := budget.Budget{Steps: 100000, Mem: 1 << 20, Out: 1 << 20}
		first, _, firstErr := runtime.Run(context.Background(), src, prog, checker.Host{Allow: allowAll}, limit)
		second, _, secondErr := runtime.Run(context.Background(), src, prog, checker.Host{Allow: allowAll}, limit)
		if resultKey(first, firstErr) != resultKey(second, secondErr) {
			t.Fatalf("non-deterministic run of %q: %q vs %q",
				src, resultKey(first, firstErr), resultKey(second, secondErr))
		}
		for _, runErr := range []error{firstErr, secondErr} {
			if runErr != nil && ruleOf(runErr) == "" {
				t.Fatalf("untyped error for %q: %T %v", src, runErr, runErr)
			}
		}
		// Tiny Out must stay typed too: out-exceeded or a prior typed
		// refusal, never a panic or a raw error.
		_, _, tinyErr := runtime.Run(context.Background(), src, prog, checker.Host{Allow: allowAll},
			budget.Budget{Steps: 100000, Mem: 1 << 20, Out: 0})
		if tinyErr != nil && ruleOf(tinyErr) == "" {
			t.Fatalf("untyped error under Out:0 for %q: %T %v", src, tinyErr, tinyErr)
		}
	})
}
