package checker_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/checker"
)

// T18 RED: S5-exec — el host registra implementaciones (nombre→func) y
// Check valida que cada implemento tenga su Sig espejo. Un implemento
// sin Sig es un bug de cableado del host: falla cerrado con la regla
// nueva (host-failure) nombrando la tool, antes de ejecutar nada.
func fakeProvider(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
	return nil, nil
}

func TestCheckImplWithoutSigIsHostFailure(t *testing.T) {
	host := checker.Host{Allow: allowAll, Impls: map[string]checker.Provider{"f": fakeProvider}}
	prog := mustParse(t, `f(1)`)
	err := checker.Check(prog, host)
	if err == nil {
		t.Fatalf("Check(f(1)) with impl-without-Sig = nil, want host-failure")
	}
	checkErr, ok := err.(*checker.Error)
	if !ok {
		t.Fatalf("Check err type = %T, want *checker.Error", err)
	}
	if checkErr.Rule != checker.RuleHostFailure {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleHostFailure)
	}
	if !strings.Contains(checkErr.Msg, `"f"`) {
		t.Fatalf("msg = %q, want it to name the tool", checkErr.Msg)
	}
}

func TestCheckImplWithoutSigSortedFirst(t *testing.T) {
	// Dos implementos sin Sig: la primera en orden sorted gana
	// (determinismo del prevuelo, como validateRegistry).
	host := checker.Host{Allow: allowAll, Impls: map[string]checker.Provider{
		"zeta":  fakeProvider,
		"alpha": fakeProvider,
	}}
	prog := mustParse(t, `alpha(1)`)
	err := checker.Check(prog, host)
	if err == nil {
		t.Fatalf("Check = nil, want host-failure")
	}
	checkErr, ok := err.(*checker.Error)
	if !ok {
		t.Fatalf("Check err type = %T, want *checker.Error", err)
	}
	if checkErr.Rule != checker.RuleHostFailure {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleHostFailure)
	}
	if !strings.Contains(checkErr.Msg, `"alpha"`) {
		t.Fatalf("msg = %q, want the sorted-first tool", checkErr.Msg)
	}
}

// T18 RED: las 4 del chain weave juntas, cableadas contra Sigs
// espejo-Astrin (internal/weave/seam.go): domains() sin args,
// manifest(capability), schema(tool), execute(tool, input?) con input
// opcional como en Starlark (`input?`).
func TestCheckWeaveSigsMirrorAstrin(t *testing.T) {
	sigs := checker.WeaveSigs()
	for _, tool := range []string{"domains", "manifest", "schema", "execute"} {
		if _, ok := sigs[tool]; !ok {
			t.Fatalf("WeaveSigs missing %q", tool)
		}
	}
	if len(sigs) != 4 {
		t.Fatalf("len(WeaveSigs) = %d, want 4 (domains, manifest, schema, execute)", len(sigs))
	}
	if got := len(sigs["domains"].Params); got != 0 {
		t.Fatalf("domains params = %d, want 0", got)
	}
	manifest := sigs["manifest"].Params
	if len(manifest) != 1 || manifest[0].Name != "capability" || manifest[0].Type != checker.ValStr || !manifest[0].Required {
		t.Fatalf("manifest params = %+v, want [{capability str required}]", manifest)
	}
	schema := sigs["schema"].Params
	if len(schema) != 1 || schema[0].Name != "tool" || schema[0].Type != checker.ValStr || !schema[0].Required {
		t.Fatalf("schema params = %+v, want [{tool str required}]", schema)
	}
	execute := sigs["execute"].Params
	if len(execute) != 2 || execute[0].Name != "tool" || execute[0].Type != checker.ValStr || !execute[0].Required {
		t.Fatalf("execute params = %+v, want [{tool str required} {input dict optional}]", execute)
	}
	if execute[1].Name != "input" || execute[1].Type != checker.ValDict || execute[1].Required {
		t.Fatalf("execute params = %+v, want [{tool str required} {input dict optional}]", execute)
	}
	host := checker.Host{Allow: allowAll, Sigs: sigs}
	for _, src := range []string{
		`domains()`,
		`manifest("search")`,
		`schema("search.posts")`,
		`execute("search.posts", {"query": "x"})`,
		`execute("search.posts")`,
		`manifest(capability="search")`,
		`execute(tool="search.posts", input={"query": "x"})`,
	} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, host); err != nil {
			t.Fatalf("Check(%q) = %v, want nil (weave shape)", src, err)
		}
	}
}

// T18 RED: walk-parity — el binding lleva kwargs `(ctx, args, kwargs)`,
// así que prevuelo acepta kwargs en llamadas host con Sig y los casa
// por nombre como en `def`. Sin este pin, check rechazaría lo que eval
// despacha (gemelo de matchDefCall).
func TestCheckHostKwargsAccepted(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{
			{Name: "a", Type: checker.ValInt, Required: true},
			{Name: "b", Type: checker.ValStr, Required: false},
		}},
	})
	for _, src := range []string{`f(a=1)`, `f(1, b="x")`, `f(b="x", a=1)`} {
		prog := mustParse(t, src)
		if err := checker.Check(prog, host); err != nil {
			t.Fatalf("Check(%q) = %v, want nil (host kwarg by name)", src, err)
		}
	}
	for _, tc := range []struct{ name, src, rule string }{
		{name: "unknown kwarg", src: `f(a=1, z=2)`, rule: checker.RuleTypeError},
		{name: "duplicate kwarg", src: `f(a=1, a=2)`, rule: checker.RuleTypeError},
		{name: "kwarg fills positional slot", src: `f(1, a=2)`, rule: checker.RuleTypeError},
		{name: "missing required", src: `f(b="x")`, rule: checker.RuleArityMismatch},
		{name: "too many with kwargs", src: `f(1, 2, 3, b="x")`, rule: checker.RuleArityMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := mustCheckArityError(t, tc.src, host)
			if checkErr.Rule != tc.rule {
				t.Fatalf("Check(%q) rule = %q, want %q", tc.src, checkErr.Rule, tc.rule)
			}
		})
	}
}

// T18 RED: los tipos estáticos también cruzan kwargs (gemelo de
// checkArgTypes posicional): un literal conocido del tipo wrong en un
// kwarg rehúsa con type-error; lo desconocido salta, nunca falso
// positivo.
func TestCheckHostKwargTypes(t *testing.T) {
	host := hostWithSigs(map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "v", Type: checker.ValStr, Required: true}}},
	})
	prog := mustParse(t, `f(v="hi")`)
	if err := checker.Check(prog, host); err != nil {
		t.Fatalf("Check(f(v=\"hi\")) = %v, want nil", err)
	}
	checkErr := mustCheckArityError(t, `f(v=1)`, host)
	if checkErr.Rule != checker.RuleTypeError {
		t.Fatalf("rule = %q, want %q", checkErr.Rule, checker.RuleTypeError)
	}
	if !strings.Contains(checkErr.Msg, `"f"`) {
		t.Fatalf("msg = %q, want it to name the callee", checkErr.Msg)
	}
	prog = mustParse(t, `f(v=1 + 2)`)
	if err := checker.Check(prog, host); err != nil {
		t.Fatalf("Check(f(v=1+2)) = %v, want nil (unknown type skips)", err)
	}
}
