package runtime_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/runtime"
	"github.com/Seinra/ariadne/internal/trace"
)

// T18 RED: S5-exec — dispatch real. El host registra implementaciones
// (nombre→func); una call permitida con implemento corre sync y rinde
// su valor (hoy rinde nil: este pin va rojo hasta el dispatch).
func intImpl(value int64) checker.Provider {
	return func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
		return runtime.Int(value), nil
	}
}

func runExec(t *testing.T, src string, host checker.Host, limit budget.Budget) (runtime.Result, error) {
	t.Helper()
	prog := mustParse(t, src)
	res, _, err := runtime.Run(context.Background(), src, prog, host, limit)
	return res, err
}

func execLimit() budget.Budget {
	return budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut}
}

func TestDispatchCallsImpl(t *testing.T) {
	host := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}}},
		Impls: map[string]checker.Provider{"f": intImpl(42)},
	}
	res, err := runExec(t, `f(1)`, host, execLimit())
	if err != nil {
		t.Fatalf("Run f(1) = %v, want nil (dispatched)", err)
	}
	if res.Value != runtime.Int(42) {
		t.Fatalf("value = %#v, want 42 (impl return)", res.Value)
	}
}

// Quickstart step 5 grounding: the dispatched call pins outcome ok,
// not just the returned value.
func TestDispatchOutcomeOk(t *testing.T) {
	host := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}}},
		Impls: map[string]checker.Provider{"f": intImpl(42)},
	}
	prog := mustParse(t, `f(1)`)
	res, tr, err := runtime.Run(context.Background(), `f(1)`, prog, host, execLimit())
	if err != nil {
		t.Fatalf("Run f(1) = %v, want nil", err)
	}
	if res.Value != runtime.Int(42) {
		t.Fatalf("value = %#v, want 42", res.Value)
	}
	if tr.Outcome != trace.OutcomeOK {
		t.Fatalf("trace outcome = %q, want ok", tr.Outcome)
	}
}

// T18 RED: sin implemento registrado no hay nil silencioso: una tool
// conocida (con Sig) y permitida pero sin implemento falla cerrada
// con la regla nueva antes de ejecutar.
func TestDispatchNoImplWithSigIsHostFailure(t *testing.T) {
	host := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}}},
	}
	_, err := runExec(t, `f(1)`, host, execLimit())
	if err == nil {
		t.Fatalf("Run f(1) without impl = nil, want host-failure (never silent nil)")
	}
	if ruleOf(err) != checker.RuleHostFailure {
		t.Fatalf("rule = %q, want %q (err = %v)", ruleOf(err), checker.RuleHostFailure, err)
	}
	if !strings.Contains(err.Error(), `"f"`) {
		t.Fatalf("err = %q, want it to name the tool", err.Error())
	}
}

// T18 RED: las 4 del chain weave juntas en un solo programa —
// domains, manifest, schema (lecturas) + execute (efecto) — cada una
// despacha a su implemento con sus args.
func TestDispatchChainWeaveFour(t *testing.T) {
	var sawManifest, sawSchema, sawExecute string
	var sawInput runtime.Dict
	host := checker.Host{
		Allow: allowAll,
		Sigs:  checker.WeaveSigs(),
		Impls: map[string]checker.Provider{
			"domains": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
				if len(args) != 0 {
					t.Errorf("domains args = %d, want 0", len(args))
				}
				return runtime.List{runtime.String("search")}, nil
			},
			"manifest": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
				name, ok := args[0].(runtime.String)
				if !ok {
					t.Errorf("manifest arg type = %T, want String", args[0])
				}
				sawManifest = string(name)
				return runtime.Dict{"capability": name}, nil
			},
			"schema": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
				name, ok := args[0].(runtime.String)
				if !ok {
					t.Errorf("schema arg type = %T, want String", args[0])
				}
				sawSchema = string(name)
				return runtime.Dict{"tool": name}, nil
			},
			"execute": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
				name, ok := args[0].(runtime.String)
				if !ok {
					t.Errorf("execute arg type = %T, want String", args[0])
				}
				sawExecute = string(name)
				input, ok := args[1].(runtime.Dict)
				if !ok {
					t.Errorf("execute input type = %T, want Dict", args[1])
				}
				sawInput = input
				return runtime.Dict{"content": runtime.String("hit")}, nil
			},
		},
	}
	src := `{ domains() manifest("search") schema("search.posts") execute("search.posts", {"query": "x"}) }`
	res, err := runExec(t, src, host, execLimit())
	if err != nil {
		t.Fatalf("Run weave chain = %v, want nil", err)
	}
	if sawManifest != "search" || sawSchema != "search.posts" || sawExecute != "search.posts" {
		t.Fatalf("dispatched args = %q %q %q, want search search.posts search.posts", sawManifest, sawSchema, sawExecute)
	}
	if len(sawInput) != 1 || sawInput["query"] != runtime.String("x") {
		t.Fatalf("execute input = %#v, want {query:x}", sawInput)
	}
	got, ok := res.Value.(runtime.Dict)
	if !ok || got["content"] != runtime.String("hit") {
		t.Fatalf("value = %#v, want execute return {content:hit}", res.Value)
	}
}

// T18 W1: execute con un solo posicional despacha sin pánico; el
// provider recibe 1 arg + 0 kwargs ("ausente = ausente").
func TestDispatchExecuteSingleArgNoPanic(t *testing.T) {
	host := checker.Host{
		Allow: allowAll,
		Sigs:  checker.WeaveSigs(),
		Impls: map[string]checker.Provider{
			"execute": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
				if len(args) != 1 {
					t.Errorf("execute args = %d, want 1", len(args))
				}
				if len(kwargs) != 0 {
					t.Errorf("execute kwargs = %d, want 0", len(kwargs))
				}
				return runtime.Dict{"content": runtime.String("hit")}, nil
			},
		},
	}
	res, err := runExec(t, `{ execute("search.posts") }`, host, execLimit())
	if err != nil {
		t.Fatalf("Run execute single-arg = %v, want nil", err)
	}
	got, ok := res.Value.(runtime.Dict)
	if !ok || got["content"] != runtime.String("hit") {
		t.Fatalf("value = %#v, want {content:hit}", res.Value)
	}
}

// T18 RED: fallo del host → error tipado con tool+causa, sin secretos
// en claro: los inputs (que pueden traer secretos) jamás entran al
// mensaje.
func TestDispatchHostErrorTypedNoSecrets(t *testing.T) {
	secret := "s3cr3t-token-xyz"
	host := checker.Host{
		Allow: allowAll,
		Sigs:  checker.WeaveSigs(),
		Impls: map[string]checker.Provider{
			"execute": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
				return nil, errors.New("gateway down: 503")
			},
		},
	}
	_, err := runExec(t, `execute("search.posts", {"token": "`+secret+`"})`, host, execLimit())
	if err == nil {
		t.Fatalf("Run execute failing impl = nil, want host-failure")
	}
	if ruleOf(err) != checker.RuleHostFailure {
		t.Fatalf("rule = %q, want %q (err = %v)", ruleOf(err), checker.RuleHostFailure, err)
	}
	msg := err.Error()
	if !strings.Contains(msg, `"execute"`) {
		t.Fatalf("err = %q, want it to name the tool", msg)
	}
	if !strings.Contains(msg, "gateway down: 503") {
		t.Fatalf("err = %q, want it to carry the cause", msg)
	}
	if strings.Contains(msg, secret) {
		t.Fatalf("err = %q, leaks input secret in the clear", msg)
	}
}

// T18 RED: quota-first — con la quota de steps agotada el dispatch
// falla cerrado ANTES de ejecutar: el implemento jamás corre.
func TestDispatchQuotaFirstBeforeExec(t *testing.T) {
	called := false
	host := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}}},
		Impls: map[string]checker.Provider{"f": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
			called = true
			return runtime.Int(1), nil
		}},
	}
	_, err := runExec(t, `f(1)`, host, budget.Budget{Steps: 2, Mem: ampleMem, Out: ampleOut})
	if err == nil {
		t.Fatalf("Run with exhausted steps = nil, want steps-exceeded")
	}
	if ruleOf(err) != "steps-exceeded" {
		t.Fatalf("rule = %q, want steps-exceeded (err = %v)", ruleOf(err), err)
	}
	if called {
		t.Fatalf("impl ran with exhausted quota, want fail-closed before exec")
	}
}

// T18 RED: cancelación primero — contexto cancelado: falla cerrado sin
// ejecutar el implemento (wall-clock honrado vía ctx).
func TestDispatchCancelledBeforeExec(t *testing.T) {
	called := false
	host := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}}},
		Impls: map[string]checker.Provider{"f": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
			called = true
			return runtime.Int(1), nil
		}},
	}
	prog := mustParse(t, `f(1)`)
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	_, _, err := runtime.Run(cancelled, `f(1)`, prog, host, execLimit())
	if err == nil {
		t.Fatalf("Run cancelled = nil, want cancelled")
	}
	if ruleOf(err) != "cancelled" {
		t.Fatalf("rule = %q, want cancelled (err = %v)", ruleOf(err), err)
	}
	if called {
		t.Fatalf("impl ran on cancelled ctx, want fail-closed before exec")
	}
}

// T18 RED: el dispatch recibe el ctx derivado del run (cancelable con
// wall-clock): con Wall>0 el implemento observa un deadline.
func TestDispatchReceivesCancelableCtx(t *testing.T) {
	var hasDeadline bool
	host := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}}},
		Impls: map[string]checker.Provider{"f": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
			_, hasDeadline = ctx.Deadline()
			return runtime.Int(1), nil
		}},
	}
	limit := execLimit()
	limit.Wall = 1000000000
	if _, err := runExec(t, `f(1)`, host, limit); err != nil {
		t.Fatalf("Run f(1) = %v, want nil", err)
	}
	if !hasDeadline {
		t.Fatalf("impl ctx has no deadline, want the run-derived cancelable ctx")
	}
}

// T18 RED: cada dispatch cobra 1 step + Alloc del valor retornado
// (medido). Un retorno gigante contra Mem tiny falla con mem-exceeded
// nombrando límite y bytes.
func TestDispatchReturnAllocMeasured(t *testing.T) {
	host := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}}},
		Impls: map[string]checker.Provider{"f": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
			return runtime.String("0123456789abcdef"), nil
		}},
	}
	_, err := runExec(t, `f(1)`, host, budget.Budget{Steps: ampleSteps, Mem: 10, Out: ampleOut})
	if err == nil {
		t.Fatalf("Run huge return on tiny mem = nil, want mem-exceeded")
	}
	if ruleOf(err) != "mem-exceeded" {
		t.Fatalf("rule = %q, want mem-exceeded (err = %v)", ruleOf(err), err)
	}
	for _, want := range []string{"16", "10"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to name need/limit %q", err.Error(), want)
		}
	}
}

// T18 RED: kwargs cruzan al implemento por nombre (gemelo eval de la
// paridad check): `execute(tool=..., input=...)` llega como mapa.
func TestDispatchKwargsFlow(t *testing.T) {
	var gotArgs []checker.Value
	var gotKwargs map[string]checker.Value
	host := checker.Host{
		Allow: allowAll,
		Sigs:  checker.WeaveSigs(),
		Impls: map[string]checker.Provider{
			"execute": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
				gotArgs = args
				gotKwargs = kwargs
				return runtime.String("ok"), nil
			},
		},
	}
	res, err := runExec(t, `execute(tool="t", input={"q": "x"})`, host, execLimit())
	if err != nil {
		t.Fatalf("Run execute kwargs = %v, want nil", err)
	}
	if res.Value != runtime.String("ok") {
		t.Fatalf("value = %#v, want ok", res.Value)
	}
	if len(gotArgs) != 0 {
		t.Fatalf("positional args = %d, want 0 (all kwargs)", len(gotArgs))
	}
	if gotKwargs["tool"] != runtime.String("t") {
		t.Fatalf("kwarg tool = %#v, want t", gotKwargs["tool"])
	}
	input, ok := gotKwargs["input"].(runtime.Dict)
	if !ok || input["q"] != runtime.String("x") {
		t.Fatalf("kwarg input = %#v, want {q:x}", gotKwargs["input"])
	}
}

// T18 RED: MISMA regla en ambas fases — el nombre está pineado en un
// solo sitio lógico: runtime y checker comparten el literal.
func TestRuleHostFailureParity(t *testing.T) {
	if runtime.RuleHostFailure != checker.RuleHostFailure {
		t.Fatalf("runtime rule %q != checker rule %q, want the same rule in both phases", runtime.RuleHostFailure, checker.RuleHostFailure)
	}
	if runtime.RuleHostFailure != "host-failure" {
		t.Fatalf("rule = %q, want host-failure (kebab-case, S4 shape)", runtime.RuleHostFailure)
	}
}

// T18 RED: el implemento debe rendir datos, nunca callables: una Func
// retornada falla cerrada (el seam es data-only, como en Astrin).
func TestDispatchFuncReturnRefused(t *testing.T) {
	host := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}}},
		Impls: map[string]checker.Provider{"f": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
			return runtime.Func{}, nil
		}},
	}
	_, err := runExec(t, `f(1)`, host, execLimit())
	if err == nil {
		t.Fatalf("Run func return = nil, want host-failure (data-only seam)")
	}
	if ruleOf(err) != checker.RuleHostFailure {
		t.Fatalf("rule = %q, want %q (err = %v)", ruleOf(err), checker.RuleHostFailure, err)
	}
}
