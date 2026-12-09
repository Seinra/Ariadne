package checker_test

import (
	"testing"

	"github.com/Seinra/ariadne/internal/checker"
)

// T11: checker passthrough para ListLit/DictLit/IndexExpr (S3) —
// ningún rechazo nuevo, sin info de tipos. len/print con aridad en
// runtime (gap L19 vigente); Reserved intacto (lo frena el parser).

func TestCheckListDictIndexPassthrough(t *testing.T) {
	for _, src := range []string{
		`[1, 2]`,
		`{"a": 1}`,
		`{ for x in 2 { [x] } }`,
		`{ for x in 2 { {"k": x} } }`,
	} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, nil); err != nil {
			t.Fatalf("Check(%q) = %v, want nil (passthrough)", src, err)
		}
	}
}

func TestCheckListIndexUnboundPinsUse(t *testing.T) {
	checkErr := mustCheckError(t, "[x]", nil)
	if checkErr.Rule != "undefined-name" {
		t.Fatalf("rule = %q, want undefined-name", checkErr.Rule)
	}
}

func TestCheckCompositeScope(t *testing.T) {
	// for-var visible dentro de list/dict/index; fuera, out-of-scope.
	for _, src := range []string{
		`{ for x in 2 { [x, 1] } }`,
		`{ for x in 2 { {"k": x} } }`,
		`{ for x in 2 { [x][0] } }`,
		`{ for x in 2 { len([x]) } }`,
		`{ for a in 2 { for b in a { [a, b] } } }`,
	} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, nil); err != nil {
			t.Fatalf("Check(%q) = %v, want nil", src, err)
		}
	}
	// Uso fuera del cuerpo: out-of-scope (no undefined-name).
	checkErr := mustCheckError(t, "{ for x in 2 { [x] } [x] }", nil)
	if checkErr.Rule != checker.RuleOutOfScope {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleOutOfScope)
	}
}

func TestCheckCompositeFirstFaultOrder(t *testing.T) {
	// Base antes que índice; elementos en orden; valores en orden.
	for _, tc := range []struct {
		name      string
		src       string
		wantRule  string
		wantStart int
	}{
		{name: "index base before index", src: "[y][z]", wantRule: "undefined-name", wantStart: 1},
		{name: "list left before right", src: "[y, z]", wantRule: "undefined-name", wantStart: 1},
		{name: "dict value unbound", src: `{"k": y}`, wantRule: "undefined-name", wantStart: 6},
		{name: "index of unbound", src: "y[0]", wantRule: "undefined-name", wantStart: 0},
		{name: "len arg unbound", src: "len(y)", wantRule: "undefined-name", wantStart: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := mustCheckError(t, tc.src, nil)
			if checkErr.Rule != tc.wantRule {
				t.Fatalf("rule = %q, want %q", checkErr.Rule, tc.wantRule)
			}
			if checkErr.Span.Start != tc.wantStart {
				t.Fatalf("span start = %d, want %d", checkErr.Span.Start, tc.wantStart)
			}
		})
	}
}

func TestCheckLenGateMirrorsPrint(t *testing.T) {
	// len es callee como cualquier otro: deny → unbound-callable en
	// el Func span; aridad queda para runtime (gap L19).
	checkErr := mustCheckError(t, `len("hi")`, denyAll)
	if checkErr.Rule != checker.RuleUnboundCallable {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUnboundCallable)
	}
	prog := mustParse(t, `len("hi")`)
	if err := checker.Check(prog, allowAll); err != nil {
		t.Fatalf("Check len allowAll = %v, want nil", err)
	}
	// len(x, y) pasa el checker aunque la aridad falle en runtime.
	prog = mustParse(t, `len("a", "b")`)
	if err := checker.Check(prog, allowAll); err != nil {
		t.Fatalf("Check len/2 = %v, want nil (arity is runtime-owned)", err)
	}
}
