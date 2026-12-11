# Architecture: how Ariadne runs your script

You send source in; you get a value, a bounded emission, and a
citable trace out. This page explains the standing design — the
pipeline, the single budget, the trace, and host dispatch. For exact
tables (error rules, memory units, registry types, compat matrix),
[SYNTAX.md](../SYNTAX.md) is authoritative and this page does not
repeat it.

Version `0.1.0` (`LangVersion`) · Go 1.27.3 · `CGO_ENABLED=0` ·
module `github.com/Seinra/ariadne`.

## Layout

| Package | You find there |
| --- | --- |
| `internal/ary` | The `LangVersion` pin (`0.1.0`), stamped on every trace |
| `internal/lexer` | Scanner, tokens, spans, and the shared line table behind true line/column positions |
| `internal/parser` | Recursive-descent parser and AST: blocks, `if`, calls, literals, `=` globals, comprehensions, iterable `for`, `def`, single-quotes |
| `internal/checker` | Total pre-flight: name resolution, scoping, host-registry validation, static arity and types — plus `Host`, `Sig`, and `WeaveSigs()` |
| `internal/runtime` | Evaluator, output sink with Tijera, host dispatch, and the JSON bridge (`ValueFromJSON`) |
| `internal/budget` | The single `Budget{Steps, Mem, Wall, Out}`, enforced at one point |
| `internal/trace` | The canonical per-run artifact and its binding `ID()` |

## Pipeline: parse, pre-flight, run

You move through three gates, and each gate refuses with a typed
error naming its rule before the next one starts:

1. **Parse** (`parser.Parse`) builds the AST or rejects the syntax
   with a positioned error. Reserved words die here; `for` outside a
   block body dies here.
2. **Check** (`checker.Check`) pre-flights the program against a
   `Host`: unknown identifiers, unlisted callees, out-of-scope
   bindings, arity and type mismatches, and even registry wiring bugs
   (an `Impl` with no `Sig`, a required param after an optional one).
   Zero undefined survives this gate — that is why compiled means
   runnable.
3. **Run** (`runtime.Run`) evaluates the checked AST under the
   budget, dispatches host calls, bounds the emission, and returns
   `(Result, Trace, error)` together. `runtime.Run` pre-flights for
   you, so callers never skip step 2.

Positions are real everywhere: every error carries the byte offset
and span plus the true 1-based line and byte-column resolved through
the executed source on one shared table.

## One budget, one enforcement point

You fund every run with a single `Budget{Steps, Mem, Wall, Out}`:

- **Steps** count evaluated AST nodes, one each. Dispatch costs one
  step per call.
- **Mem** counts allocated bytes by a fixed unit table — values,
  frames, bindings, slots, string bytes out.
- **Wall** derives a run timeout from the context deadline.
- **Out** is charged once, post-eval, on the total emission bytes.

The first breach aborts fail-closed with the rule, the limit, and
the bytes needed; a zero quota denies the first charge. When several
limits trip together, precedence is `cancel > mem > steps > out` —
cancellation always wins.

## Trace: the artifact your receipts cite

You get one canonical artifact per execution. It carries hashes and
lengths only — never source text, never inputs, never secrets:

- `SourceHash`/`SourceLen`: sha256 and length of the source.
- `Steps`/`Mem`/`Out`: consumed quotas, exact.
- `Output`/`Truncated`: the Tijera-bounded emission and its flag.
- `Outcome`: `ok`, or the rule that stopped the run.
- `Version`: the `LangVersion` stamp.

`Trace.ID()` is the binding digest over a fixed-order,
length-prefixed encoding: the same source under the same limit always
yields the identical trace, so a receipt re-executes instead of
trusting. Wall-clock never enters the digest — timeouts surface as
`cancelled`.

## Host registry and dispatch

You execute against one `Host` per run (never globals) with three
fields:

- **Allow** gates callees (`nil` opens all). A denied tool is a typed
  `unbound-callable` reject at check time and at eval time.
- **Sigs** carries static signatures (`Sig{Params}`,
  `Param{Name, Type, Required}`) so the checker pins arity and
  argument types before anything runs. `len`, `print`, and `range`
  pin their arity as language builtins, outside the registry;
  program `def`s check before `Sigs` and shadow same-named entries.
- **Impls** carries runnable providers
  (`func(ctx, args, kwargs) (Value, error)`, sync, honoring
  cancellation). An allowed call to a registered name invokes its
  provider and yields the returned value; an allowed call to a known
  tool with no implementation fails closed with `host-failure`.

Dispatch is quota-first (an exhausted quota or a done context fails
before the provider runs), data-only (function or foreign values
refuse; Go-nil coerces to `nil`), and silent about secrets (a
provider error names the tool plus the cause, never the inputs; the
trace records consumed steps plus the outcome, never names or
inputs).

Provider-side JSON crosses one narrow seam — `ValueFromJSON`,
exact-or-refuse: integrals in int64 range convert, fractional,
out-of-range, malformed, oversize (>1 MB), and trailing-data payloads
refuse with `type-error`. The seam never invents precision and never
smuggles handles.

## Next step

You run the loop hands-on in [quickstart.md](quickstart.md), look up
exact rules in [SYNTAX.md](../SYNTAX.md), and track what landed in
[../CHANGELOG.md](../CHANGELOG.md).
