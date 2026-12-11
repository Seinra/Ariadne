package runtime_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/runtime"
	"github.com/Seinra/ariadne/internal/trace"
)

// T17 R1 triangulate: single-quoted literals evaluate exactly like
// double-quoted ones (same pinned escapes), through the full pipeline.
func TestSurfaceSingleQuotesEvalEquivDouble(t *testing.T) {
	for _, tc := range []struct{ single, double string }{
		{`'a'`, `"a"`},
		{`'a\nb'`, `"a\nb"`},
		{`'say "hi"'`, `"say \"hi\""`},
		{`'it\'s'`, `"it\'s"`},
		{`'x\\y'`, `"x\\y"`},
	} {
		t.Run(tc.single, func(t *testing.T) {
			singleValue := mustSurfaceValue(t, "{ "+tc.single+" }")
			doubleValue := mustSurfaceValue(t, "{ "+tc.double+" }")
			if singleValue != doubleValue {
				t.Fatalf("%s eval = %q, %s eval = %q, want equal", tc.single, singleValue, tc.double, doubleValue)
			}
		})
	}
}

func mustSurfaceValue(t *testing.T, src string) runtime.Value {
	t.Helper()
	res, _, err := runtime.Run(context.Background(), src, mustParse(t, src),
		checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run(%q): %v", src, err)
	}
	return res.Value
}

// T17 R2 RED: top-level `=` creates a global; reassignment replaces it.
func TestSurfaceAssignTopLevelCreatesGlobal(t *testing.T) {
	if got := mustSurfaceValue(t, "x = 1\nx"); got != runtime.Int(1) {
		t.Fatalf("x = 1 \\n x eval = %v, want 1", got)
	}
}

func TestSurfaceAssignReassignable(t *testing.T) {
	if got := mustSurfaceValue(t, "x = 1\nx = 2\nx"); got != runtime.Int(2) {
		t.Fatalf("reassign eval = %v, want 2", got)
	}
}

// T17 R3 RED: `for` iterates lists and dicts (keys, sorted); range()
// builds Starlark-style integer lists.
func TestSurfaceForOverList(t *testing.T) {
	got := mustSurfaceValue(t, "{ total = 0\nfor x in [1, 2, 3] { total = total + x }\ntotal }")
	if got != runtime.Int(6) {
		t.Fatalf("for-over-list eval = %v, want 6", got)
	}
}

// Quickstart step 3 grounding: the same for-over-list program the
// tutorial shows also pins emission and outcome, not just the value.
func TestSurfaceForLoopOutputAndOutcome(t *testing.T) {
	src := "{ total = 0\nfor x in [1, 2, 3] { total = total + x }\ntotal }"
	prog := mustParse(t, src)
	res, tr, err := runtime.Run(context.Background(), src, prog,
		checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	if res.Value != runtime.Int(6) || res.Output != "6" || res.Truncated {
		t.Fatalf("value/output = %#v/%q (truncated=%v), want 6/\"6\"/false", res.Value, res.Output, res.Truncated)
	}
	if tr.Outcome != trace.OutcomeOK {
		t.Fatalf("trace outcome = %q, want ok", tr.Outcome)
	}
}

func TestSurfaceForOverDictYieldsSortedKeys(t *testing.T) {
	got := mustSurfaceValue(t, `{ s = ""`+"\n"+`for k in {"b": 1, "a": 2} { s = s + k }`+"\ns }")
	if got != runtime.String("ab") {
		t.Fatalf("for-over-dict eval = %v, want ab (sorted keys)", got)
	}
}

func TestSurfaceRangeForms(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want runtime.List
	}{
		{"range(3)", runtime.List{runtime.Int(0), runtime.Int(1), runtime.Int(2)}},
		{"range(1, 4)", runtime.List{runtime.Int(1), runtime.Int(2), runtime.Int(3)}},
		{"range(0, 10, 3)", runtime.List{runtime.Int(0), runtime.Int(3), runtime.Int(6), runtime.Int(9)}},
		{"range(5, 0, -2)", runtime.List{runtime.Int(5), runtime.Int(3), runtime.Int(1)}},
		{"range(2, 2)", runtime.List{}},
	} {
		t.Run(tc.src, func(t *testing.T) {
			got := mustSurfaceValue(t, "{ "+tc.src+" }")
			gotList, ok := got.(runtime.List)
			if !ok || len(gotList) != len(tc.want) {
				t.Fatalf("%s eval = %#v, want %#v", tc.src, got, tc.want)
			}
			for i := range gotList {
				if gotList[i] != tc.want[i] {
					t.Fatalf("%s eval = %#v, want %#v", tc.src, got, tc.want)
				}
			}
		})
	}
}

// T17 R3 triangulate: range runtime refusals stay typed; step-zero is
// eval-owned (prevuelo lets it through).
func TestSurfaceRangeRuntimeRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, src, rule, wantIn string
	}{
		{"step zero", "{ range(1, 5, 0) }", "type-error", "zero"},
		{"non-int bound", `{ range("a") }`, "type-error", "must be int"},
		{"bool bound", `{ range(true) }`, "type-error", "must be int"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src),
				checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err == nil {
				t.Fatalf("Run(%q) = nil error, want rule %s", tc.src, tc.rule)
			}
			if ruleOf(err) != tc.rule {
				t.Fatalf("Run(%q) rule = %q, want %q (err: %v)", tc.src, ruleOf(err), tc.rule, err)
			}
			if !strings.Contains(err.Error(), tc.wantIn) {
				t.Fatalf("Run(%q) error %q does not name %q", tc.src, err.Error(), tc.wantIn)
			}
		})
	}
}

// T17 R4 RED: list/dict comprehensions — nested, with `if`.
func TestSurfaceListCompBasic(t *testing.T) {
	got := mustSurfaceValue(t, "{ [x + 1 for x in [1, 2]] }")
	want := runtime.List{runtime.Int(2), runtime.Int(3)}
	if len(got.(runtime.List)) != 2 || got.(runtime.List)[0] != want[0] || got.(runtime.List)[1] != want[1] {
		t.Fatalf("listcomp eval = %#v, want %#v", got, want)
	}
}

func TestSurfaceListCompIfAndNested(t *testing.T) {
	got := mustSurfaceValue(t, "{ [x for x in range(5) if x % 2 == 0] }")
	want := runtime.List{runtime.Int(0), runtime.Int(2), runtime.Int(4)}
	if len(got.(runtime.List)) != 3 {
		t.Fatalf("listcomp-if eval = %#v, want %#v", got, want)
	}
	nested := mustSurfaceValue(t, "{ [y for x in [[1, 2], [3]] for y in x] }")
	if len(nested.(runtime.List)) != 3 {
		t.Fatalf("nested listcomp eval = %#v, want 3 elems", nested)
	}
	deep := mustSurfaceValue(t, "{ [[y for y in x] for x in [[1], [2, 3]]] }")
	if len(deep.(runtime.List)) != 2 {
		t.Fatalf("deep-nested listcomp eval = %#v, want 2 elems", deep)
	}
}

func TestSurfaceDictComp(t *testing.T) {
	got := mustSurfaceValue(t, `{ {k: len(k) for k in ["a", "bb"]} }`)
	want := runtime.Dict{"a": runtime.Int(1), "bb": runtime.Int(2)}
	if len(got.(runtime.Dict)) != 2 || got.(runtime.Dict)["a"] != want["a"] || got.(runtime.Dict)["bb"] != want["bb"] {
		t.Fatalf("dictcomp eval = %#v, want %#v", got, want)
	}
}

// T17 R4 triangulate: comprehension refusals stay typed; filters must
// be bool, dict keys must be strings, and non-iterables refuse.
func TestSurfaceCompRuntimeRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, src, rule, wantIn string
	}{
		{"non-bool filter", `{ [x for x in [1] if 1] }`, "condition-not-bool", "bool"},
		{"non-string dict key", `{ {x: 1 for x in [1]} }`, "type-error", "string"},
		{"non-iterable", `{ [x for x in "ab"] }`, "not-iterable", "string"},
		{"shadow still runs outer", `{ for x in 2 { [x + 10 for y in [1]] } }`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src),
				checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if tc.rule == "" {
				if err != nil {
					t.Fatalf("Run(%q) = %v, want nil", tc.src, err)
				}
				want := runtime.List{runtime.Int(11)}
				elems, ok := got.Value.(runtime.List)
				if !ok || len(elems) != 1 || elems[0] != want[0] {
					t.Fatalf("Run(%q) = %#v, want %#v (outer x visible, inner y scoped)", tc.src, got, want)
				}
				return
			}
			if err == nil {
				t.Fatalf("Run(%q) = nil error, want rule %s", tc.src, tc.rule)
			}
			if ruleOf(err) != tc.rule {
				t.Fatalf("Run(%q) rule = %q, want %q (err: %v)", tc.src, ruleOf(err), tc.rule, err)
			}
			if !strings.Contains(err.Error(), tc.wantIn) {
				t.Fatalf("Run(%q) error %q does not name %q", tc.src, err.Error(), tc.wantIn)
			}
		})
	}
}

// T17 R5 RED: def with params, defaults, kwargs, recursion; the body
// value (last expr) is the return.
func TestSurfaceDefBasic(t *testing.T) {
	got := mustSurfaceValue(t, "{ def double(n) { n + n } double(21) }")
	if got != runtime.Int(42) {
		t.Fatalf("def-call eval = %#v, want 42", got)
	}
}

func TestSurfaceDefDefaultsKwargs(t *testing.T) {
	got := mustSurfaceValue(t, `{ def greet(name, punct="!") { name + punct } greet("hi") }`)
	if got != runtime.String("hi!") {
		t.Fatalf("default eval = %#v, want hi!", got)
	}
	kw := mustSurfaceValue(t, `{ def greet(name, punct="!") { name + punct } greet("hi", punct="?") }`)
	if kw != runtime.String("hi?") {
		t.Fatalf("kwarg eval = %#v, want hi?", kw)
	}
}

func TestSurfaceDefRecursion(t *testing.T) {
	got := mustSurfaceValue(t, "{ def fact(n) { if n <= 1 { 1 } else { n * fact(n - 1) } } fact(5) }")
	if got != runtime.Int(120) {
		t.Fatalf("recursion eval = %#v, want 120", got)
	}
}

// JD-A-003: a default calling the function being defined evaluates
// through the host gate (S5 nil) — the new signature does not exist
// yet at definition time — and prevuelo agrees, so this runs end to
// end with a nil default instead of refusing anywhere.
func TestSurfaceDefSelfDefaultEvaluatesViaHostGate(t *testing.T) {
	got := mustSurfaceValue(t, `{ def f(a=f(1)) { a } f() }`)
	if _, ok := got.(runtime.Nil); !ok {
		t.Fatalf("self-default eval = %#v, want nil (host gate owns the call)", got)
	}
}

// T17 R5 triangulate: the Astrin burn/flood shapes run end to end
// (braced Go-form bodies), and `execute(tool, input)` dispatches
// through the allow gate as today.
func TestSurfaceBurnShape(t *testing.T) {
	got := mustSurfaceValue(t, "{ def burn() { x = 0 for i in range(100) { x = x + 1 } x } burn() }")
	if got != runtime.Int(100) {
		t.Fatalf("burn eval = %#v, want 100", got)
	}
}

func TestSurfaceFloodShape(t *testing.T) {
	src := `{ def flood() { x = 'y' * 3 for i in range(2) { print(x) } } flood() }`
	res, _, err := runtime.Run(context.Background(), src, mustParse(t, src),
		checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		t.Fatalf("Run flood: %v", err)
	}
	if res.Output != "yyyyyy"+"nil" {
		t.Fatalf("flood output = %q, want two prints plus final nil", res.Output)
	}
}

func TestSurfaceStringRepeatFlood(t *testing.T) {
	got := mustSurfaceValue(t, "{ 'y' * 10 }")
	if got != runtime.String("yyyyyyyyyy") {
		t.Fatalf("repeat eval = %#v, want 10 y's", got)
	}
	empty := mustSurfaceValue(t, "{ 'y' * 0 }")
	if empty != runtime.String("") {
		t.Fatalf("repeat-zero eval = %#v, want empty", empty)
	}
}

// T17 R5 triangulate: defaults bind once at definition time, closures
// capture, empty bodies yield nil, and defs are statements.
func TestSurfaceDefSemantics(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      runtime.Value
	}{
		{"default evaluated at def time", "y = 1\ndef f(a=y) { a }\ny = 2\nf()", runtime.Int(1)},
		{"closure captures", "{ def outer() { x = 10 def inner() { x } inner() } outer() }", runtime.Int(10)},
		{"param shadows global", "x = 1\ndef f(x) { x }\nf(2)", runtime.Int(2)},
		{"empty body is nil", "{ def f() { } f() }", runtime.Nil{}},
		{"def statement is nil", "{ def f() { 1 } }", runtime.Nil{}},
		{"kwarg any order", `{ def f(a, b) { a + b } f(b="y", a="x") }`, runtime.String("xy")},
		{"nested comp in def", "{ def f(n) { [x * 2 for x in range(n)] } f(3) }", runtime.List{runtime.Int(0), runtime.Int(2), runtime.Int(4)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mustSurfaceValue(t, tc.src)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%s eval = %#v, want %#v", tc.src, got, tc.want)
			}
		})
	}
}

// JD-B-005 RED: functions compare by identity — `f == f` holds,
// aliases of the same definition hold, distinct definitions differ.
// `==` stays total (never a refusal), so prevuelo needs no new
// rule: it already resolves a `def` name as a value.
func TestSurfaceFuncEqualityIsIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      runtime.Value
	}{
		{"self equal", `{ def f(a) { a } f == f }`, runtime.Bool(true)},
		{"self not-unequal", `{ def f(a) { a } f != f }`, runtime.Bool(false)},
		{"alias equal", `{ def f(a) { a } g = f g == f }`, runtime.Bool(true)},
		{"distinct defs differ", `{ def f(a) { a } def g(a) { a } f == g }`, runtime.Bool(false)},
		{"distinct defs not-equal", `{ def f(a) { a } def g(a) { a } f != g }`, runtime.Bool(true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mustSurfaceValue(t, tc.src)
			if got != tc.want {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, got, tc.want)
			}
		})
	}
}

// JD-B-003: the pipeline refuses a bad `def`-call shape in prevuelo
// with arity-mismatch — the same rule eval carries inside — so the
// fault never depends on which phase fires first.
func TestSurfaceDefArityRefusesInPrevuelo(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"too many positionals", `{ def f(a) { a } f(1, 2) }`},
		{"missing required", `{ def f(a, b) { a } f(1) }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src),
				checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err == nil {
				t.Fatalf("Run(%q) = nil error, want arity-mismatch", tc.src)
			}
			if ruleOf(err) != "arity-mismatch" {
				t.Fatalf("Run(%q) rule = %q, want arity-mismatch (err: %v)", tc.src, ruleOf(err), err)
			}
		})
	}
}

// T17 hostile pins: giant `range()` dies by steps quota (never
// materializes); giant repetition dies by mem quota with limit+need.
func TestSurfaceHostileQuotas(t *testing.T) {
	_, _, err := runtime.Run(context.Background(), `{ range(1000000000) }`, mustParse(t, `{ range(1000000000) }`),
		checker.Host{Allow: allowAll}, budget.Budget{Steps: 100, Mem: ampleMem, Out: ampleOut})
	if ruleOf(err) != "steps-exceeded" {
		t.Fatalf("giant range rule = %q, want steps-exceeded (err: %v)", ruleOf(err), err)
	}
	_, _, err = runtime.Run(context.Background(), `{ 'y' * 100000000 }`, mustParse(t, `{ 'y' * 100000000 }`),
		checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if ruleOf(err) != "mem-exceeded" {
		t.Fatalf("giant repeat rule = %q, want mem-exceeded (err: %v)", ruleOf(err), err)
	}
	if !strings.Contains(err.Error(), "1048576") || !strings.Contains(err.Error(), "100000000") {
		t.Fatalf("giant repeat error %q names no limit+need", err.Error())
	}
}
