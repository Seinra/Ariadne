package runtime_test

import (
	"context"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/runtime"
)

// T14 RED: Run recibe Host (thread a Check + allow). Sin dispatch:
// una call permitida rinde nil como hoy. La API Run(..., checker.Host,
// ...) no existe aún: este archivo debe fallar en compilación (RED).

func hostAll(sigs map[string]checker.Sig) checker.Host {
	return checker.Host{Allow: allowAll, Sigs: sigs}
}

func runHost(t *testing.T, src string, host checker.Host, limit budget.Budget) (runtime.Result, error) {
	t.Helper()
	prog := mustParse(t, src)
	res, _, err := runtime.Run(context.Background(), src, prog, host, limit)
	return res, err
}

func TestRunThreadsHostArity(t *testing.T) {
	limit := budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut}
	sigs := map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}},
	}
	// Aridad correcta corre: la call rinde nil, sin dispatch real.
	res, err := runHost(t, `f(1)`, hostAll(sigs), limit)
	if err != nil {
		t.Fatalf("Run f(1) = %v, want nil", err)
	}
	if _, ok := res.Value.(runtime.Nil); !ok {
		t.Fatalf("value type = %T, want nil-value (no dispatch)", res.Value)
	}
	// Aridad rota frena en pre-vuelo con la regla nueva.
	_, err = runHost(t, `f(1, 2)`, hostAll(sigs), limit)
	if ruleOf(err) != checker.RuleArityMismatch {
		t.Fatalf("rule = %q, want %q (err = %v)", ruleOf(err), checker.RuleArityMismatch, err)
	}
}

func TestRunZeroHostIsOpenAll(t *testing.T) {
	limit := budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut}
	res, err := runHost(t, `f(1, 2, 3)`, checker.Host{}, limit)
	if err != nil {
		t.Fatalf("Run zero Host = %v, want nil (open-all, no sigs)", err)
	}
	if _, ok := res.Value.(runtime.Nil); !ok {
		t.Fatalf("value type = %T, want nil-value", res.Value)
	}
}

func TestRunHostDenyIntact(t *testing.T) {
	limit := budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut}
	host := checker.Host{Allow: denyAll, Sigs: map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}},
	}}
	_, err := runHost(t, `f(1)`, host, limit)
	if ruleOf(err) != checker.RuleUnboundCallable {
		t.Fatalf("rule = %q, want %q (err = %v)", ruleOf(err), checker.RuleUnboundCallable, err)
	}
}

func TestRunUnregisteredToolsNoDispatch(t *testing.T) {
	// Sin entrada en Sigs: allow decide, rinde nil, sin provider. (Los
	// callees punteados estilo tools.* ni siquiera parsean hoy, así que
	// jamás llegan a eval: el bare name aquí ejerce la misma puerta.)
	limit := budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut}
	res, err := runHost(t, `echo(1, 2)`, hostAll(nil), limit)
	if err != nil {
		t.Fatalf("Run tools.echo = %v, want nil", err)
	}
	if _, ok := res.Value.(runtime.Nil); !ok {
		t.Fatalf("value type = %T, want nil-value (no dispatch)", res.Value)
	}
}
