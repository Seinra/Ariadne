# Quickstart: your first Ariadne script

You go from zero to a script that assigns, filters, loops, defines,
and calls a real tool — in under five minutes. Every expected output
below is pinned by a CI-executed test named next to it, so what you
read is what runs.

Version `0.1.0` (`LangVersion`) · Go 1.27.3 · `CGO_ENABLED=0` ·
module `github.com/Seinra/ariadne`.

## Prereqs

- Go 1.27.3 installed, with `CGO_ENABLED=0` on every command.
- This repo checked out; you run everything from its root.
- One Go test run under your belt:

```sh
CGO_ENABLED=0 go test ./internal/runtime/ -run 'ExampleRun_helloWorld' -v
```

You use the same three-step pipeline in every step below: parse the
source, run it against a host and a budget, read the result plus the
trace.

```go
prog, err := parser.Parse(src)          // syntax only
res, tr, err := runtime.Run(ctx, src, prog, host, limit)
```

`res.Output` carries the emission, `res.Truncated` tells you whether
the cap cut it (see [SYNTAX](../SYNTAX.md#tijera) for the 16 KiB cap
and the marker rule), and `tr.Outcome` is `"ok"` or the rule
that stopped the run. A non-nil `err` is always a typed refusal
naming its rule — never a crash, never partial output.

## 1. Say hi

You evaluate a lone string. No prints, so the emission is just the
rendered final value.

- Source: `{ "hi" }`
- You expect: output `hi`, `Truncated == false`, outcome `ok`.

Pin: `ExampleRun_helloWorld` in
`internal/runtime/example_syntax_test.go`.

## 2. Compose builtins

You count a list with `len` and emit the count with `print`. The
emission joins prints with the rendered final value
([emission rule](../SYNTAX.md#tijera)).

- Source: `{ print(len([10, 20])) }`
- You expect: output `2nil`, `Truncated == false`, outcome `ok`.

Pin: `ExampleRun_composeFilter`.

## 3. Assign and loop with `=` and `for`

You create a global with `=`, walk a list with `for`, and accumulate.
`for` also walks ints (`0..n-1`), dicts (sorted keys), and anything
`range()` builds.

- Source:

```text
{ total = 0
for x in [1, 2, 3] { total = total + x }
total }
```

- You expect: value `6`, output `6`, outcome `ok`.

Top-level `=` (no braces) creates a reassignable global instead —
`x = 1` then `x` evaluates to `1`. Pins: `TestSurfaceForOverList`,
`TestSurfaceAssignTopLevelCreatesGlobal` in
`internal/runtime/runtime_surface_test.go`.

## 4. Filter and define: comprehensions, `range()`, `def`

You filter a generated range with a comprehension and wrap the
pattern in a `def` with a default. The body value (last expression)
is the return; kwargs work by name in any order.

- Source:

```text
{ def total(xs, keep=1) { total = 0 for x in xs { if x % 2 == keep { total = total + x } } total } total([y for y in range(6)]) }
```

- You expect: output `9`, `Truncated == false`, outcome `ok`
  (odd numbers under 6 sum to 9).

Pin: `ExampleRun_surfaceT17`.

## 5. Call a real tool

You register a signature plus an implementation on your `Host` and
call it by name. Each dispatch charges 1 step plus the measured
return, and a allowed tool with no implementation fails closed with
`host-failure` — you never get a silent nil.

```go
host := checker.Host{
	Allow: func(string) bool { return true },
	Sigs: map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "a", Type: checker.ValInt, Required: true}}},
	},
	Impls: map[string]checker.Provider{
		"f": func(ctx context.Context, args []checker.Value, kwargs map[string]checker.Value) (checker.Value, error) {
			return runtime.Int(42), nil
		},
	},
}
```

- Source: `f(1)`
- You expect: value `42`, outcome `ok`.

Pin: `TestDispatchCallsImpl` in
`internal/runtime/runtime_hostexec_test.go`. The four weave tools
(`domains`, `manifest`, `schema`, `execute`) wire the same way via
`checker.WeaveSigs()` — see [SYNTAX.md](../SYNTAX.md).

## 6. Hit a quota and fail closed

You spend a 3-step budget on a 4-step program. The run aborts with
the rule, the limit, and the bytes needed — and the trace carries the
stopping outcome with the steps consumed so far.

- Source: `1 + 1`, limit `Budget{Steps: 3, ...}`
- You expect:

```text
budget: steps exhausted (rule: steps-exceeded, limit: 3 steps) at line 1 column 5 (offset 4) (rule: steps-exceeded)
```

Quota precedence and the emission cap live in
[SYNTAX](../SYNTAX.md#budget) — this step pins the fail-closed
shape, not the table.

Pin: `ExampleRun_budgetFailClosed`.

## 7. Cite the trace

You re-run the same source under the same limit and get a
byte-identical trace ID. Quote `Trace.ID()` in your receipts — never
raw source, which may carry secrets.

- You expect: both IDs equal, outcome `ok`.

Pin: `ExampleRun_traceCite`.

## Checklist

Before you ship a script, check:

- [ ] It parses: no reserved words, `for` only inside blocks.
- [ ] Every call is allowed or intentionally denied (typed reject, not a crash).
- [ ] Quotas fit the job: steps for nodes, mem for bytes, out for emission.
- [ ] You cite `Trace.ID()`, never raw source, in receipts.

## Next step

You now hold the whole loop: parse, pre-flight, budget, dispatch,
trace. Read the full surface in [SYNTAX.md](../SYNTAX.md) and the
standing design in [architecture.md](architecture.md).
