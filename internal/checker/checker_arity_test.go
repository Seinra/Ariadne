package checker_test

import (
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/lexer"
	"github.com/Seinra/ariadne/internal/parser"
)

// T14 RED: Host registry + aridad + tipos estáticos (S3+S4).
// La API (Host/Sig/Param/ValType, RuleArityMismatch/RuleTypeError)
// no existe aún: este archivo debe fallar en compilación (RED).

func hostWithSigs(sigs map[string]checker.Sig) checker.Host {
	return checker.Host{Allow: allowAll, Sigs: sigs}
}

func intSig(names ...string) checker.Sig {
	params := make([]checker.Param, len(names))
	for i, name := range names {
		params[i] = checker.Param{Name: name, Type: checker.ValInt, Required: true}
	}
	return checker.Sig{Params: params}
}

func mustCheckArityError(t *testing.T, src string, host checker.Host) *checker.Error {
	t.Helper()
	prog := mustParse(t, src)
	err := checker.Check(prog, host)
	if err == nil {
		t.Fatalf("Check(%q) = nil, want *checker.Error", src)
	}
	checkErr, ok := err.(*checker.Error)
	if !ok {
		t.Fatalf("Check(%q) error type = %T, want *checker.Error", src, err)
	}
	return checkErr
}

func TestCheckExactArityPasses(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{"f": intSig("a", "b")})
	for _, src := range []string{`f(1, 2)`, `{ for x in 2 { f(x, 1) } }`} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, host); err != nil {
			t.Fatalf("Check(%q) = %v, want nil", src, err)
		}
	}
}

func TestCheckArityOffByOne(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{"f": intSig("a", "b")})
	for _, tc := range []struct {
		name string
		src  string
	}{
		{name: "one missing", src: `f(1)`},
		{name: "one extra", src: `f(1, 2, 3)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := mustCheckArityError(t, tc.src, host)
			if checkErr.Rule != checker.RuleArityMismatch {
				t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleArityMismatch)
			}
			if !strings.Contains(checkErr.Msg, `"f"`) {
				t.Fatalf("msg = %q, want it to name the callee", checkErr.Msg)
			}
			if checkErr.Span != (lexer.Span{Start: 0, End: len(tc.src)}) {
				t.Fatalf("span = %+v, want whole call {0 %d}", checkErr.Span, len(tc.src))
			}
			if checkErr.Pos.Offset != checkErr.Span.Start {
				t.Fatalf("offset %d != span start %d", checkErr.Pos.Offset, checkErr.Span.Start)
			}
		})
	}
}

func TestCheckOptionalRange(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{
			{Name: "a", Type: checker.ValInt, Required: true},
			{Name: "b", Type: checker.ValStr, Required: false},
		}},
	})
	for _, src := range []string{`f(1)`, `f(1, "a")`} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, host); err != nil {
			t.Fatalf("Check(%q) = %v, want nil", src, err)
		}
	}
	for _, src := range []string{`f()`, `f(1, "a", 1)`} {
		checkErr := mustCheckArityError(t, src, host)
		if checkErr.Rule != checker.RuleArityMismatch {
			t.Fatalf("Check(%q) rule = %q, want %q", src, checkErr.Rule, checker.RuleArityMismatch)
		}
	}
}

func TestCheckEmptyParamsMeansZeroArgs(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{"f": {}})
	prog := mustParse(t, `f()`)
	if err := checker.Check(prog, host); err != nil {
		t.Fatalf("Check(f()) = %v, want nil", err)
	}
	checkErr := mustCheckArityError(t, `f(1)`, host)
	if checkErr.Rule != checker.RuleArityMismatch {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleArityMismatch)
	}
}

func TestCheckUnregisteredCalleeSkipsArity(t *testing.T) {
	// Sin entrada en Sigs: runtime-gate como hoy, aridad no chequeable
	// (documentado). Con allow abierto pasa cualquier conteo.
	host := hostWithSigs(map[string]checker.Sig{"other": intSig("a")})
	for _, src := range []string{`f(1, 2, 3)`, `g("a", "b", 1, true)`} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, host); err != nil {
			t.Fatalf("Check(%q) = %v, want nil (unregistered: no static arity)", src, err)
		}
	}
}

func TestCheckDottedCalleeNeverReachesChecker(t *testing.T) {
	// `tools.echo(1)` no parsea: el punto frena en el parser, así que
	// un callee punteado jamás llega a checkCall — queda runtime-gate
	// por construcción (allow decide; aridad no chequeable).
	_, err := parser.Parse(`tools.echo(1)`)
	if err == nil {
		t.Fatal("Parse(tools.echo(1)) = nil, want positioned rejection")
	}
}

func TestCheckKnownArgTypes(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "v", Type: checker.ValStr, Required: true}}},
	})
	prog := mustParse(t, `f("hi")`)
	if err := checker.Check(prog, host); err != nil {
		t.Fatalf("Check(f(\"hi\")) = %v, want nil", err)
	}
	for _, tc := range []struct {
		name      string
		src       string
		wantStart int
		wantEnd   int
	}{
		{name: "int for str", src: `f(1)`, wantStart: 2, wantEnd: 3},
		{name: "bool for str", src: `f(true)`, wantStart: 2, wantEnd: 6},
		{name: "nil for str", src: `f(nil)`, wantStart: 2, wantEnd: 5},
		{name: "list for str", src: `f([1])`, wantStart: 2, wantEnd: 5},
		{name: "dict for str", src: `f({"k": 1})`, wantStart: 2, wantEnd: 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := mustCheckArityError(t, tc.src, host)
			if checkErr.Rule != checker.RuleTypeError {
				t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleTypeError)
			}
			wantSpan := lexer.Span{Start: tc.wantStart, End: tc.wantEnd}
			if checkErr.Span != wantSpan {
				t.Fatalf("span = %+v, want %+v (offending arg)", checkErr.Span, wantSpan)
			}
			if !strings.Contains(checkErr.Msg, `"f"`) {
				t.Fatalf("msg = %q, want it to name the callee", checkErr.Msg)
			}
		})
	}
}

func TestCheckForBoundIdentIsInt(t *testing.T) {
	intHost := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "n", Type: checker.ValInt, Required: true}}},
	})
	prog := mustParse(t, `{ for x in 2 { f(x) } }`)
	if err := checker.Check(prog, intHost); err != nil {
		t.Fatalf("Check(for-bound int) = %v, want nil", err)
	}
	strHost := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "s", Type: checker.ValStr, Required: true}}},
	})
	checkErr := mustCheckArityError(t, `{ for x in 2 { f(x) } }`, strHost)
	if checkErr.Rule != checker.RuleTypeError {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleTypeError)
	}
}

func TestCheckCallResultIsNilExceptLen(t *testing.T) {
	// call→Nil por contrato vigente; len→int por ser builtin con
	// retorno conocido (si no, f(len("hi")) con param int sería un
	// falso positivo).
	intHost := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "n", Type: checker.ValInt, Required: true}}},
	})
	prog := mustParse(t, `f(len("hi"))`)
	if err := checker.Check(prog, intHost); err != nil {
		t.Fatalf("Check(f(len)) = %v, want nil (len returns int)", err)
	}
	checkErr := mustCheckArityError(t, `f(g(1))`, intHost)
	if checkErr.Rule != checker.RuleTypeError {
		t.Fatalf("rule = %q, want %q (/plain call returns nil)", checkErr.Rule, checker.RuleTypeError)
	}
	nilHost := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "n", Type: checker.ValNil, Required: true}}},
	})
	prog = mustParse(t, `f(g(1))`)
	if err := checker.Check(prog, nilHost); err != nil {
		t.Fatalf("Check(f(g)) with nil param = %v, want nil", err)
	}
}

func TestCheckUnknownArgSkipsType(t *testing.T) {
	// BinaryExpr e IndexExpr no tienen tipo estático conocido:
	// nunca falso positivo, aunque el valor runtime discrepe.
	host := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "v", Type: checker.ValStr, Required: true}}},
	})
	for _, src := range []string{`f(1 + 2)`, `f([1, 2][0])`, `f(!true)`} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, host); err != nil {
			t.Fatalf("Check(%q) = %v, want nil (unknown type skips)", src, err)
		}
	}
}

func TestCheckFloatParamNeverSatisfied(t *testing.T) {
	// float = unpassable: ningún valor Ariadne lo satisface.
	host := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "x", Type: checker.ValFloat, Required: true}}},
	})
	checkErr := mustCheckArityError(t, `f(1)`, host)
	if checkErr.Rule != checker.RuleTypeError {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleTypeError)
	}
	if !strings.Contains(checkErr.Msg, "float") {
		t.Fatalf("msg = %q, want it to name the expected type", checkErr.Msg)
	}
}

func TestCheckAnyParamAcceptsKnown(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "v", Type: checker.ValAny, Required: true}}},
	})
	for _, src := range []string{`f(1)`, `f("a")`, `f(true)`, `f(nil)`, `f([1])`, `f({"k": 1})`} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, host); err != nil {
			t.Fatalf("Check(%q) = %v, want nil (any accepts all)", src, err)
		}
	}
}

func TestCheckLenPrintArityPinned(t *testing.T) {
	// len/print son builtins del lenguaje: aridad 1 pineada en el
	// checker, fuera del registry, incluso con Host cero.
	for _, host := range []checker.Host{{}, hostWithSigs(nil)} {
		for _, src := range []string{`len("hi")`, `print(1)`} {
			prog := mustParse(t, src)
			if err := checker.Check(prog, host); err != nil {
				t.Fatalf("Check(%q) = %v, want nil", src, err)
			}
		}
		for _, src := range []string{`len()`, `len("a", "b")`, `print()`, `print(1, 2)`} {
			checkErr := mustCheckArityError(t, src, host)
			if checkErr.Rule != checker.RuleArityMismatch {
				t.Fatalf("Check(%q) rule = %q, want %q", src, checkErr.Rule, checker.RuleArityMismatch)
			}
		}
	}
}

func TestCheckDenyBeatsRegistry(t *testing.T) {
	// El allow-gate va primero: deny → unbound-callable aunque la
	// aridad coincida con el Sig registrado.
	host := checker.Host{Allow: denyAll, Sigs: map[string]checker.Sig{"f": intSig("a")}}
	checkErr := mustCheckArityError(t, `f(1)`, host)
	if checkErr.Rule != checker.RuleUnboundCallable {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleUnboundCallable)
	}
}

func TestCheckZeroHostIsOpenAll(t *testing.T) {
	// Zero Host = open-all + sin sigs (preserva semántica nil-allow).
	prog := mustParse(t, `f(1, 2, 3)`)
	if err := checker.Check(prog, checker.Host{}); err != nil {
		t.Fatalf("Check zero Host = %v, want nil", err)
	}
}

func TestCheckArityErrorNamesRuleLimitCounts(t *testing.T) {
	// S4: la falla nombra regla + esperado + recibido.
	host := hostWithSigs(map[string]checker.Sig{"f": intSig("a", "b")})
	checkErr := mustCheckArityError(t, `f(1)`, host)
	if checkErr.Rule != checker.RuleArityMismatch {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleArityMismatch)
	}
	for _, want := range []string{`"f"`, "2", "1"} {
		if !strings.Contains(checkErr.Msg, want) {
			t.Fatalf("msg = %q, want it to contain %q", checkErr.Msg, want)
		}
	}
}
