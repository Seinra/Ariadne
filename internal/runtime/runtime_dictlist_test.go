package runtime_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/runtime"
)

// T11: dict/list + index + len (S2 superficie, S3 passthrough, S4
// tipado). Sin registry, sin comprehensions. `for` sigue int-only.
// Tracer RED→GREEN: TestRunDictListLenIndexRED.

func TestRunDictListLenIndexRED(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want runtime.Value
	}{
		{name: "list-lit", src: "[1, 2]", want: runtime.List{runtime.Int(1), runtime.Int(2)}},
		{name: "dict-lit", src: `{"a": 1}`, want: runtime.Dict{"a": runtime.Int(1)}},
		{name: "index-list", src: "[10, 20][1]", want: runtime.Int(20)},
		{name: "index-string", src: `"abc"[1]`, want: runtime.String("b")},
		{name: "index-dict", src: `{"a": 1}["a"]`, want: runtime.Int(1)},
		{name: "len-list", src: "len([1, 2, 3])", want: runtime.Int(3)},
		{name: "len-string", src: `len("hi")`, want: runtime.Int(2)},
		{name: "len-dict", src: `len({"a": 1, "b": 2})`, want: runtime.Int(2)},
		{name: "deep-equal-list", src: "[1, [2]] == [1, [2]]", want: runtime.Bool(true)},
		{name: "deep-equal-dict", src: `{"a": [1]} == {"a": [1]}`, want: runtime.Bool(true)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) unexpected error: %v", tc.src, err)
			}
			if !reflect.DeepEqual(res.Value, tc.want) {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
		})
	}
}

func TestRunCompositeEvalOrder(t *testing.T) {
	// Eval ordenado: elementos/valores de izquierda a derecha.
	tests := []struct {
		name string
		src  string
		want runtime.Value
	}{
		{name: "list arith left to right", src: "[1 + 2, 3 * 4]", want: runtime.List{runtime.Int(3), runtime.Int(12)}},
		{name: "nested list", src: "[[1], [2, 3]]", want: runtime.List{runtime.List{runtime.Int(1)}, runtime.List{runtime.Int(2), runtime.Int(3)}}},
		{name: "dict values in order", src: `{"x": 1 + 1, "y": 2 * 3}`, want: runtime.Dict{"x": runtime.Int(2), "y": runtime.Int(6)}},
		{name: "duplicate key last wins", src: `{"a": 1, "a": 2}`, want: runtime.Dict{"a": runtime.Int(2)}},
		{name: "nested dict in list", src: `[{"a": 1}]`, want: runtime.List{runtime.Dict{"a": runtime.Int(1)}}},
		{name: "index chain", src: "[[10, 20], [30]][1][0]", want: runtime.Int(30)},
		{name: "index computed", src: "[10, 20, 30][1 + 1]", want: runtime.Int(30)},
		{name: "len of index", src: `len({"a": [1, 2]}["a"])`, want: runtime.Int(2)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) unexpected error: %v", tc.src, err)
			}
			if !reflect.DeepEqual(res.Value, tc.want) {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
		})
	}
}

func TestRunCompositeRenderCanonical(t *testing.T) {
	// Render Go-like pineado: lista `[1 2]`, dict `{"a": 1}` con
	// claves ordenadas; strings raw sin comillas como hoy.
	tests := []struct {
		name     string
		src      string
		emission string
	}{
		{name: "list space joined", src: "[1, 2]", emission: "[1 2]"},
		{name: "empty list", src: "[]", emission: "[]"},
		{name: "single list", src: "[1]", emission: "[1]"},
		{name: "nested list render", src: "[[1, 2], 3]", emission: "[[1 2] 3]"},
		{name: "dict single", src: `{"a": 1}`, emission: `{"a": 1}`},
		{name: "dict keys sorted", src: `{"b": 2, "a": 1}`, emission: `{"a": 1, "b": 2}`},
		{name: "dict string value raw", src: `{"k": "v"}`, emission: `{"k": v}`},
		{name: "dict nested list", src: `{"a": [1, 2]}`, emission: `{"a": [1 2]}`},
		{name: "list of dicts", src: `[{"b": 2}, {"a": 1}]`, emission: `[{"b": 2} {"a": 1}]`},
		{name: "empty dict in list", src: "[{}]", emission: "[{}]"},
		{name: "bools nil in list", src: "[true, nil]", emission: "[true nil]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) unexpected error: %v", tc.src, err)
			}
			if res.Output != tc.emission {
				t.Fatalf("Run(%q) output = %q, want %q", tc.src, res.Output, tc.emission)
			}
			if res.Truncated {
				t.Fatalf("Run(%q) truncated = true, want false", tc.src)
			}
		})
	}
}

func TestRunDeepEqualMatrix(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want runtime.Bool
	}{
		{name: "empty lists equal", src: "[] == []", want: true},
		{name: "empty dicts equal", src: "f({}) == f({})", want: true},
		{name: "list order matters", src: "[1, 2] == [2, 1]", want: false},
		{name: "list length matters", src: "[1] == [1, 2]", want: false},
		{name: "dict key order irrelevant", src: `{"a": 1, "b": 2} == {"b": 2, "a": 1}`, want: true},
		{name: "dict value differs", src: `{"a": 1} == {"a": 2}`, want: false},
		{name: "dict missing key", src: `{"a": 1} == {"a": 1, "b": 2}`, want: false},
		{name: "nested deep equal", src: `{"a": [1, {"b": 2}]} == {"a": [1, {"b": 2}]}`, want: true},
		{name: "nested deep differs", src: `{"a": [1, {"b": 2}]} == {"a": [1, {"b": 3}]}`, want: false},
		{name: "list vs dict", src: `[1] == {"a": 1}`, want: false},
		{name: "list vs int", src: `[1] == 1`, want: false},
		{name: "dict vs nil", src: `{"a": 1} == nil`, want: false},
		{name: "not-equal negates", src: `[1] != [1]`, want: false},
		{name: "not-equal holds", src: `[1] != [2]`, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// f({}) necesita allow para el callee f; el resto corre
			// con allowAll igual.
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

func TestRunIndexLenFailClosed(t *testing.T) {
	tests := []struct {
		name     string
		src      string
		allow    func(string) bool
		wantRule string
		wantIn   string
	}{
		{name: "list negative", src: "[1, 2][-1]", allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "negative"},
		{name: "list out of range", src: "[1, 2][2]", allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "out of range"},
		{name: "list non-int index", src: `[1, 2]["a"]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "must be int"},
		{name: "string negative", src: `"ab"[-1]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "negative"},
		{name: "string out of range", src: `"ab"[2]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "out of range"},
		{name: "string non-int index", src: `"ab"["a"]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "must be int"},
		{name: "dict missing key", src: `{"a": 1}["b"]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "missing"},
		{name: "dict non-string key", src: `{"a": 1}[0]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "must be string"},
		{name: "int not indexable", src: `1[0]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "not indexable"},
		{name: "bool not indexable", src: `true[0]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "not indexable"},
		{name: "nil not indexable", src: `nil[0]`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "not indexable"},
		{name: "len int", src: `len(1)`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "len"},
		{name: "len bool", src: `len(true)`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "len"},
		{name: "len nil", src: `len(nil)`, allow: allowAll, wantRule: runtime.RuleTypeError, wantIn: "len"},
		{name: "len arity zero", src: `len()`, allow: allowAll, wantRule: checker.RuleArityMismatch, wantIn: "len"},
		{name: "len arity two", src: `len("a", "b")`, allow: allowAll, wantRule: checker.RuleArityMismatch, wantIn: "len"},
		{name: "len denied", src: `len("hi")`, allow: denyAll, wantRule: checker.RuleUnboundCallable, wantIn: "len"},
		{name: "len unbound arg", src: `len(x)`, allow: allowAll, wantRule: checker.RuleUndefinedName, wantIn: "x"},
		{name: "for over string", src: `{ for i in "ab" { i } }`, allow: allowAll, wantRule: runtime.RuleNotIterable, wantIn: "list or dict"},
		{name: "for over bool", src: `{ for i in true { i } }`, allow: allowAll, wantRule: runtime.RuleNotIterable, wantIn: "list or dict"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: tc.allow},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err == nil {
				t.Fatalf("Run(%q) = nil error, want rule %q", tc.src, tc.wantRule)
			}
			if ruleOf(err) != tc.wantRule {
				t.Fatalf("Run(%q) rule = %q, want %q (err: %v)", tc.src, ruleOf(err), tc.wantRule, err)
			}
			if !strings.Contains(err.Error(), tc.wantIn) {
				t.Fatalf("Run(%q) error %q does not name %q", tc.src, err.Error(), tc.wantIn)
			}
			if !strings.Contains(err.Error(), "offset") {
				t.Fatalf("Run(%q) error %q carries no position", tc.src, err.Error())
			}
		})
	}
}

func TestRunCompositeStepsExactBoundary(t *testing.T) {
	// Cada nodo AST cuesta 1 step (Program incluido); claves dict no
	// cuestan steps (bytes cubiertos por el contenedor). Derivados a
	// mano desde la forma del fuente.
	tests := []struct {
		name       string
		src        string
		exactSteps int
		want       runtime.Value
	}{
		{name: "list two", src: "[1, 2]", exactSteps: 4, want: runtime.List{runtime.Int(1), runtime.Int(2)}},
		{name: "dict one", src: `{"a": 1}`, exactSteps: 3, want: runtime.Dict{"a": runtime.Int(1)}},
		{name: "index list", src: "[10, 20][1]", exactSteps: 6, want: runtime.Int(20)},
		{name: "len list", src: "len([1, 2])", exactSteps: 5, want: runtime.Int(2)},
		{name: "len string", src: `len("hi")`, exactSteps: 3, want: runtime.Int(2)},
		{name: "index dict", src: `{"a": 1}["a"]`, exactSteps: 5, want: runtime.Int(1)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: tc.exactSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) with %d steps unexpected error: %v", tc.src, tc.exactSteps, err)
			}
			if !reflect.DeepEqual(res.Value, tc.want) {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
			_, _, err = runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: tc.exactSteps - 1, Mem: ampleMem, Out: ampleOut})
			if ruleOf(err) != budget.RuleStepsExceeded {
				t.Fatalf("Run(%q) with %d steps rule = %q, want %q (err: %v)",
					tc.src, tc.exactSteps-1, ruleOf(err), budget.RuleStepsExceeded, err)
			}
		})
	}
}

func TestRunCompositeMemExactBoundaries(t *testing.T) {
	// Tabla Q1 T11: slot por elemento de lista (ListSlotBytes), key +
	// overhead por entrada de dict (DictEntryOverhead); index/len
	// reusan (0). Elementos cargan su propio literal.
	tests := []struct {
		name     string
		src      string
		exactMem int64
		want     runtime.Value
	}{
		{name: "empty list costs 0", src: "[]", exactMem: 0, want: runtime.List{}},
		{name: "single int list", src: "[1]", exactMem: 16, want: runtime.List{runtime.Int(1)}},
		{name: "two int list", src: "[1, 2]", exactMem: 32, want: runtime.List{runtime.Int(1), runtime.Int(2)}},
		{name: "single entry dict", src: `{"a": 1}`, exactMem: 25, want: runtime.Dict{"a": runtime.Int(1)}},
		{name: "two entry dict", src: `{"a": 1, "b": 2}`, exactMem: 50, want: runtime.Dict{"a": runtime.Int(1), "b": runtime.Int(2)}},
		{name: "index reuses", src: "[10, 20][0]", exactMem: 40, want: runtime.Int(10)},
		{name: "len reuses", src: "len([1, 2])", exactMem: 32, want: runtime.Int(2)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: tc.exactMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("Run(%q) with %d bytes unexpected error: %v", tc.src, tc.exactMem, err)
			}
			if !reflect.DeepEqual(res.Value, tc.want) {
				t.Fatalf("Run(%q) = %#v, want %#v", tc.src, res.Value, tc.want)
			}
			if tc.exactMem == 0 {
				return // sin off-by-one: 0 ya es el piso fail-closed.
			}
			_, _, err = runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: tc.exactMem - 1, Out: ampleOut})
			if ruleOf(err) != budget.RuleMemExceeded {
				t.Fatalf("Run(%q) with %d bytes rule = %q, want %q (err: %v)",
					tc.src, tc.exactMem-1, ruleOf(err), budget.RuleMemExceeded, err)
			}
			if !strings.Contains(err.Error(), "mem-exceeded") {
				t.Fatalf("Run(%q) error %q does not name the rule", tc.src, err.Error())
			}
			if !strings.Contains(err.Error(), "limit:") || !strings.Contains(err.Error(), "need:") {
				t.Fatalf("Run(%q) error %q must name limit+need (S4)", tc.src, err.Error())
			}
		})
	}
}

// dictListFuzzSeeds: pines T11 que también corren como unit tests
// (mem chica falla cerrada, mem amplia rinde), como memFuzzSeeds T8.
var dictListFuzzSeeds = []struct {
	name string
	src  string
}{
	{name: "big-list", src: "[" + strings.Repeat("1, ", 64) + "1]"},
	{name: "big-dict", src: `{"k": [` + strings.Repeat("1, ", 32) + `1]}`},
	{name: "index-chain", src: `{"a": [{"b": "hello"}]}["a"][0]["b"][1]`},
	{name: "len-nested", src: `len({"a": [1, 2], "b": [3]})`},
}

func TestRunDictListSeedsPinnedAsUnit(t *testing.T) {
	for _, seed := range dictListFuzzSeeds {
		t.Run(seed.name, func(t *testing.T) {
			_, _, err := runtime.Run(context.Background(), seed.src, mustParse(t, seed.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err != nil {
				t.Fatalf("seed %q unexpected error: %v", seed.name, err)
			}
			_, _, err = runtime.Run(context.Background(), seed.src, mustParse(t, seed.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: 0, Out: ampleOut})
			if ruleOf(err) != budget.RuleMemExceeded {
				t.Fatalf("seed %q with Mem:0 rule = %q, want %q (err: %v)",
					seed.name, ruleOf(err), budget.RuleMemExceeded, err)
			}
		})
	}
	if len(dictListFuzzSeeds) == 0 {
		t.Fatal("seed matrix is empty")
	}
}

// TestRunIndexMessagesByteExact pins every index refusal byte for
// byte: the H9 helper must preserve each message and span exactly.
// Hand-derived from the source: single-line programs, so column =
// offset+1 and spans cover the offending literal (index node) or
// the base (not-indexable).
func TestRunIndexMessagesByteExact(t *testing.T) {
	tests := []struct {
		name string
		src  string
		msg  string
		span lexer.Span
	}{
		{name: "list non-int", src: `[1, 2]["a"]`, msg: `list index must be int, got string (rule: type-error)`, span: lexer.Span{Start: 7, End: 10}},
		{name: "list negative", src: "[1, 2][-1]", msg: "negative list index -1 (rule: type-error)", span: lexer.Span{Start: 7, End: 9}},
		{name: "list out of range", src: "[1, 2][2]", msg: "list index 2 out of range (len 2) (rule: type-error)", span: lexer.Span{Start: 7, End: 8}},
		{name: "string non-int", src: `"ab"["a"]`, msg: `string index must be int, got string (rule: type-error)`, span: lexer.Span{Start: 5, End: 8}},
		{name: "string negative", src: `"ab"[-1]`, msg: "negative string index -1 (rule: type-error)", span: lexer.Span{Start: 5, End: 7}},
		{name: "string out of range", src: `"ab"[2]`, msg: "string index 2 out of range (len 2) (rule: type-error)", span: lexer.Span{Start: 5, End: 6}},
		{name: "dict missing key", src: `{"a": 1}["b"]`, msg: `missing dict key "b" (rule: type-error)`, span: lexer.Span{Start: 9, End: 12}},
		{name: "dict non-string key", src: `{"a": 1}[0]`, msg: "dict index must be string, got int (rule: type-error)", span: lexer.Span{Start: 9, End: 10}},
		{name: "int not indexable", src: `1[0]`, msg: "not indexable: int (rule: type-error)", span: lexer.Span{Start: 0, End: 1}},
		{name: "bool not indexable", src: `true[0]`, msg: "not indexable: bool (rule: type-error)", span: lexer.Span{Start: 0, End: 4}},
		{name: "nil not indexable", src: `nil[0]`, msg: "not indexable: nil (rule: type-error)", span: lexer.Span{Start: 0, End: 3}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := runtime.Run(context.Background(), tc.src, mustParse(t, tc.src), checker.Host{Allow: allowAll},
				budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
			if err == nil {
				t.Fatalf("Run(%q) = nil error, want type-error", tc.src)
			}
			var runErr *runtime.Error
			if !errors.As(err, &runErr) {
				t.Fatalf("Run(%q) error is %T, want *runtime.Error", tc.src, err)
			}
			if runErr.Rule != runtime.RuleTypeError {
				t.Fatalf("Run(%q) rule = %q, want type-error", tc.src, runErr.Rule)
			}
			if runErr.Msg != tc.msg {
				t.Fatalf("Run(%q) msg = %q, want %q", tc.src, runErr.Msg, tc.msg)
			}
			if runErr.Span != tc.span {
				t.Fatalf("Run(%q) span = %+v, want %+v", tc.src, runErr.Span, tc.span)
			}
		})
	}
}
