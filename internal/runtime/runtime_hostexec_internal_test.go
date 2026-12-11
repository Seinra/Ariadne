package runtime

import (
	"context"
	"math"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// T18 interior pins: valueBytes measurement, saturation, and the
// dispatch seam edges that Check refuses first through Run.

// foreignSeam is a checker.Value no impl should return: it carries
// the seam marker but is not a runtime data value, so dispatch must
// refuse it (data-only seam).
type foreignSeam struct{}

func (foreignSeam) HostValue() {}

func execMachine() *machine {
	owned := &machine{
		ctx:     context.Background(),
		tracker: budget.New(budget.Budget{Steps: 1000, Mem: 1 << 20}, ""),
		top:     &frame{vars: make(map[string]Value)},
		lines:   lexer.NewLineTable(""),
	}
	owned.cur = owned.top
	return owned
}

func TestValueBytesTable(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value Value
		want  int64
	}{
		{name: "nil costs nothing", value: Nil{}, want: 0},
		{name: "bool", value: Bool(true), want: budget.BoolBytes},
		{name: "int", value: Int(1), want: budget.IntBytes},
		{name: "empty string", value: String(""), want: 0},
		{name: "string bytes", value: String("abc"), want: 3},
		{name: "empty list", value: List{}, want: 0},
		{name: "list slots plus elems", value: List{Int(1), Int(2)}, want: 2*budget.ListSlotBytes + 2*budget.IntBytes},
		{name: "dict entry", value: Dict{"ab": Int(1)}, want: 2 + budget.DictEntryOverhead + budget.IntBytes},
		{name: "nested", value: List{Dict{"a": String("xy")}}, want: budget.ListSlotBytes + 1 + budget.DictEntryOverhead + 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := valueBytes(tc.value)
			if !ok {
				t.Fatalf("valueBytes(%#v) = !ok, want ok", tc.value)
			}
			if got != tc.want {
				t.Fatalf("valueBytes(%#v) = %d, want %d", tc.value, got, tc.want)
			}
		})
	}
}

func TestValueBytesNonDataRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value Value
	}{
		{name: "top-level func", value: Func{}},
		{name: "nested func in list", value: List{Int(1), Func{}}},
		{name: "nested func in dict", value: Dict{"a": Func{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := valueBytes(tc.value); ok {
				t.Fatalf("valueBytes(%#v) = ok, want refused (data-only seam)", tc.value)
			}
		})
	}
}

func TestAddSatSaturates(t *testing.T) {
	if got := addSat(math.MaxInt64, 1); got != math.MaxInt64 {
		t.Fatalf("addSat(MaxInt64, 1) = %d, want MaxInt64 (no wrap)", got)
	}
	if got := addSat(math.MaxInt64-1, 8); got != math.MaxInt64 {
		t.Fatalf("addSat(MaxInt64-1, 8) = %d, want MaxInt64", got)
	}
	if got := addSat(3, 4); got != 7 {
		t.Fatalf("addSat(3, 4) = %d, want 7", got)
	}
}

// Name faults are NOT arity in dispatch either: a duplicate keyword
// stays type-error, mirroring prevuelo (matchHostCall). Interior
// defense — Check refuses first through Run — so the pin drives
// dispatchCall directly like the defcall precedent.
func TestDispatchDuplicateKwargStaysTypeError(t *testing.T) {
	owned := execMachine()
	call := &parser.CallExpr{
		Func:   &parser.Ident{Name: "f"},
		Kwargs: []*parser.KwArg{{Name: &parser.Ident{Name: "a"}, Value: intArg("1")}, {Name: &parser.Ident{Name: "a"}, Value: intArg("2")}},
	}
	impl := func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
		return Nil{}, nil
	}
	if _, err := owned.dispatchCall(call, "f", impl); ruleOfArity(err) != "type-error" {
		t.Fatalf("duplicate-kwarg rule = %q, want type-error (err: %v)", ruleOfArity(err), err)
	}
}

func TestDispatchNilReturnCoercesToNil(t *testing.T) {
	owned := execMachine()
	call := &parser.CallExpr{Func: &parser.Ident{Name: "f"}}
	impl := func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
		return nil, nil
	}
	got, err := owned.dispatchCall(call, "f", impl)
	if err != nil {
		t.Fatalf("dispatchCall nil return = %v, want Nil", err)
	}
	if _, ok := got.(Nil); !ok {
		t.Fatalf("dispatchCall nil return type = %T, want Nil", got)
	}
}

func TestDispatchForeignValueRefused(t *testing.T) {
	owned := execMachine()
	call := &parser.CallExpr{Func: &parser.Ident{Name: "f"}}
	impl := func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
		return foreignSeam{}, nil
	}
	_, err := owned.dispatchCall(call, "f", impl)
	if ruleOfArity(err) != "host-failure" {
		t.Fatalf("foreign-value rule = %q, want host-failure (err: %v)", ruleOfArity(err), err)
	}
}
