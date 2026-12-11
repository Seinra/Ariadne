# Ariadne syntax

Version 0.1.0 (`LangVersion`). Go-dialect DSL for composing and filtering
tool calls: small scripts that decide *what* to call and *what* to keep.
Zero-CGO, single binary, deterministic. If it compiles, it runs.

```go
prog, _ := parser.Parse(`{ "hi" }`)
res, tr, _ := runtime.Run(ctx, `{ "hi" }`, prog, host, limit)
// res.Output == "hi", res.Truncated == false
// tr.ID() cites this exact execution; tr.Outcome == "ok"
```

The snippet above is illustrative (it omits host/limit setup): the
runnable form of every example on this page lives in
`internal/runtime/example_syntax_test.go` (`ExampleRun_*`, executed
by `go test` in CI), so documented outputs cannot drift from the
implementation.

Emission joins prints with the rendered final value, no separators:
`{ print(len([10, 20])) }` emits `"2nil"` (print `"2"` + final nil).

Prereqs: Go 1.27.3, `CGO_ENABLED=0`, module `github.com/Seinra/ariadne`.

## Quick path

1. Write a block: `{ for i in 3 { print(i) } }`.
2. Run it through `parser.Parse` → `checker.Check` (or `runtime.Run`, which pre-flights for you).
3. Read `Result{Value, Output, Truncated}` plus the `Trace`; cite `Trace.ID()`.

## Values and literals

| Value | Literal | Notes |
| --- | --- | --- |
| Int | `42`, decimal only | 64-bit; hex/float/runes rejected |
| String | `"a\nb"` or `'a\nb'` (same escapes `\\ \' \" \n \t \r`) | Raw when rendered (no quotes); bytes, not runes; both quote styles evaluate identically |
| Bool | `true`, `false` | Only strict bools in `if` |
| Nil | `nil` | Empty program and empty block yield nil |
| List | `[1, 2]` | Immutable; renders `[1 2]` |
| Dict | `{"a": 1}` | String keys only; renders `{"a": 1}`, keys sorted |
| Function | `def f(a) { a }` (no literal form) | Call-only value; rendering one refuses with `type-error` |

## Surface: what exists

| Form | Shape | Notes |
| --- | --- | --- |
| `=` | `name = value` | Declares and assigns in one step (no `:=`); top-level creates a global; reassignment needs no rule; use-before-assign is `undefined-name` |
| Comprehension | `[f(x) for x in xs if p(x)]`, `{k: v for ...}`, double `for` | List and dict; nested; each `for` may carry one `if`; bindings never leak |
| `for` | `for x in xs { }` | `xs` is an int (`0..n-1`), a list (elements), or a dict (keys, sorted); block-only (a top-level `for` is rejected) |
| `range()` | `range(stop)` / `range(start, stop)` / `range(start, stop, step)` | Starlark-style; arity 1..3 pinned; zero step is a typed error |
| `def` | `def f(a, b=2) { }` (colon after `)` tolerated) | Positional, defaulted, and keyword params (names must be unique, `rule: def`); kwargs by name any order; recursion; body value (last expr) is the return; `*args`/`**kwargs` not supported |
| Call | `name(args)` / `name(a=1)` | Arity/types checked against the host registry (`Host{Sigs}`); kwargs match `def` params by name (builtins stay positional-only); unlisted callees stay allow-gated, evaluated left to right |
| `print(x)` | 1 arg (checker-pinned builtin), yields nil | Appends the rendered arg to the output sink |
| `len(x)` | 1 arg (checker-pinned builtin) | Length of list/string, key count of dict |
| Index | `a[i]`, `a["k"]` | Lists/strings by int (bytes; negatives rejected); dicts by string key |
| `==`, `!=` | Deep equality | By value, including lists and dicts; functions by identity (`f == f` holds, distinct definitions differ) |
| Arithmetic | `+ - * / %`, comparisons, `&& \|\|` `!` | `&&`/`\|\|` short-circuit; `/` by zero is a typed error; `str * int` repeats (flood shape; non-positive yields `""`) |

## Surface: what does not exist

`load`, `import`, `while`, goroutines, free
imports, floats, methods (`.` stays a parse error), `*args`/`**kwargs`,
`return` (last expr returns). The words
`func import package go defer chan load lambda spawn race cancel
await yield class global nonlocal async` are reserved and rejected
with a positioned, word-specific error anywhere they appear.

## Errors

Every failure is a typed error naming its rule. Pre-flight
rejections come from the checker, quota refusals from the budget,
evaluation faults from the runtime — distinguishable with `errors.As`.
Positions are real: every error carries the byte offset and span plus
the true 1-based line and byte-column resolved through the executed
source (one shared table; see `internal/lexer/lines.go`).

| Rule | When | Phase |
| --- | --- | --- |
| `undefined-name` | Unknown identifier | Check |
| `unbound-callable` | Callee not in the allow hook | Check + eval |
| `arity-mismatch` | Arg count outside the registered `Sig` range (or ≠1 for `len`/`print`, outside 1..3 for `range`, or outside a `def` signature — `def` shape refused in Check and eval) | Check + eval |
| `out-of-scope` | `for`-var used outside its body, or shadowed outer binding (`def` params and comprehension bindings shadow the same way) | Check |
| `steps-exceeded` | Step quota spent (`limit` steps) | Budget |
| `mem-exceeded` | Byte quota spent (`limit` bytes, `need` bytes) | Budget |
| `out-exceeded` | Output quota spent (`limit` bytes, `need` bytes) | Budget |
| `cancelled` | Context done (beats every quota) | Budget |
| `not-iterable` | `for` over a non-int/list/dict (strings, bools, nil, calls) | Eval |
| `condition-not-bool` | `if` over a non-bool; non-bool comprehension filter | Eval |
| `type-error` | Wrong-type operation (bad index, key, operand; statically known host-arg of the wrong `Sig` type; unknown/duplicate kwargs; keyword args on builtins or host calls; calling a variable; non-string dict-comp key; `range` step of zero) | Check + eval |
| `division-by-zero` | `/` or `%` by zero | Eval |
| `int-out-of-range` | Literal outside int64 | Eval |

Precedence: `cancel > mem > steps > out`.

## Budget

One `Budget{Steps, Mem, Wall, Out}` travels with every run and is
enforced at a single point. Steps count evaluated AST nodes (1 each).
Mem counts allocated bytes (table below). Wall derives a run timeout.
Out is charged once, post-eval, on the total emission bytes.

Memory units, in bytes (charged exactly, never sampled):

| What | Bytes | Why |
| --- | --- | --- |
| Int value | 8 | One int64 |
| Bool value | 1 | One byte; Nil costs 0 |
| Block level | 32 | One interpreter frame; depth needs no magic cap because the quota bounds it |
| For binding | 16 + name length | One map entry per iteration (loop vars, comprehension clauses, call params alike) |
| Assignment / `def` binding | 16 + name length | One map entry per write (globals, locals, function names) |
| List element | 8 | One value slot (literals, comprehensions, and `range()` alike) |
| Dict entry | 16 + key length | One map entry, string keys only (literals and comprehensions alike) |
| Range element | 16 | One slot plus one int per produced element |
| String | Decoded length | Bytes out, never the source text (repetition charges the full new length) |

Fail-closed: the first breach aborts with the rule, the limit, and
the bytes needed. A zero quota denies the first charge.

## Tijera

Emission is capped at 16 KiB (`TijeraLimit`). Anything larger keeps
the first bytes minus the marker plus the verbatim marker
`...[tijera: truncated at 16384 bytes]`, cut back to a rune boundary,
with the `Truncated` flag authoritative — never sniff for the marker.

## Trace

Every run emits a canonical artifact for receipts to cite:

- `SourceHash`/`SourceLen`: sha256 and length of the source (never the text).
- `Steps`/`Mem`/`Out`: consumed quotas, exact.
- `Output`/`Truncated`: the Tijera-bounded emission and its flag.
- `Outcome`: `ok`, or the rule that stopped the run.
- `Version`: the `LangVersion` stamp (`0.1.0`).

`Trace.ID()` is the binding digest over a fixed-order, length-prefixed
encoding: the same source under the same limit always yields the
identical trace (replay is byte-comparable). Wall-clock never enters
it — timeouts surface as `cancelled`, never as bytes.

## Host registry

One `Host` per execution (no globals): `Allow` gates callees (nil opens
all), `Sigs` carries static signatures (`Sig{Params}`, `Param{Name,
Type, Required}` with types `int str bool nil list dict float any`;
`float` is unpassable). Arity is the range `[requiredCount, totalCount]`;
only fully-known argument types are checked (literals, `for`-bound idents
as `int`, calls as `nil` except `len` as `int` — the rest skips, never a
false positive). A callee with no entry stays a runtime gate (allow
decides): an allowed call evaluates its args and yields `nil`.
Dispatch (host function calls): `Impls` carries the runnable
implementations (`Provider`: `func(ctx, args, kwargs) (Value, error)`,
sync, honoring cancellation through the run context). An allowed call
to a registered name invokes its provider and yields the returned
value; an allowed call to a known tool (with a `Sig`) but no
implementation fails closed with `host-failure`, never a silent nil.
An `Impl` with no `Sig` is a host wiring bug: `Check` refuses it with
the same rule before any program check runs — one rule, `host-failure`,
for host faults in both phases. A provider error maps to that rule
naming the tool plus the cause, never the inputs (which may carry
secrets). Each dispatch charges 1 step plus `Alloc` of the measured
return (same unit table as eval, saturating); an exhausted quota or a
done context fails closed before the provider runs. Returns are
data-only (`Func` or foreign values refuse); a Go-nil return coerces
to `nil`. The trace cites each dispatch via its consumed steps plus
the outcome — tool names and inputs never enter the artifact (hashes
and lengths only). Provider-side JSON crosses through
`ValueFromJSON` (exact-or-refuse): decoded with `json.Number`
(never float64), numbers convert only when integral and in int64
range — parsed digit-by-digit, so hostile magnitudes refuse in
O(length) with no big-integer allocation; null/bool/string pass
through, arrays and objects convert recursively; fractional,
out-of-range, malformed, oversize (>1MB), and trailing-data payloads
refuse with `type-error` — the seam never invents precision and never
smuggles handles. Float literals stay rejected in the language; only
host JSON crosses here. Tuples
stay rejected (no value kind): the weave bridge already normalizes
them to lists, and no live script uses tuple form — a tuple kind
(fixed immutable, distinct from list) is deferred until a live
script exercises it.
`len`/`print`/`range` pin their arity as language builtins, outside
the registry (builtins take positionals only). `def` signatures check
before `Sigs`: a program function shadows any registry entry of the
same name, and its calls match positionals plus keywords by name.
Host calls with a `Sig` match positionals plus keywords by name too
(walk-parity with dispatch, which receives both); unknown or
duplicate keywords refuse with `type-error`, missing required params
with `arity-mismatch`. Keyword arguments on builtins still refuse with
`type-error` —
no silent drop. Calling a bound non-function (a variable or loop
binding) refuses with `type-error` in pre-flight; unknown names stay
allow-gated (host dispatch owns them, never this rule).
`Check` validates the registry itself first, in sorted-key order:
a `Sig`
that places a required param after an optional one is a host bug and
fails closed with `arity-mismatch` naming the `Sig` and both params —
before any program check runs.

## Astrin compatibility

| Astrin usage | In Ariadne | Notes |
| --- | --- | --- |
| `print(x)` | Runs | Sink + Tijera + Out quota |
| `tools.*` allowed | Runs, yields provider value | Registry entry required for dispatch (`WeaveSigs` mirrors `domains`/`manifest`/`schema`/`execute`); known tool without `Impl` fails `host-failure`, never silent nil |
| `tools.*` denied | Typed reject `unbound-callable` | Check + eval double-gate |
| `len(x)`, indexing, dict/list literals | Runs | Since 0.1.0 surface |
| `=` top-level + globals | Runs | Creates and reassigns; sequential pre-flight |
| Comprehensions (list+dict, nested, `if`) | Runs | Bindings never leak; non-bool filters refuse |
| `for` over list/dict + `range()` | Runs | Dicts iterate sorted keys; `range()` is Starlark-style 1–3 args |
| `def` + calls (defaults, kwargs, recursion) | Runs | Last expr returns; `execute(tool, input)` dispatches against registry + provider |
| Single-quotes | Runs | Identical to `"..."`, same escapes |
| String `*` int | Runs | Flood shape; quota-bounded |
| Host JSON payloads | Coerce-or-refuse | `ValueFromJSON`: exact integrals convert, fractional/oversize/trailing refuse with `type-error` |
| Dotted calls (`tools.*`), `import`, `load` | Typed reject | Methods stay rejected; bare-name weave tools (`domains`, `manifest`, `schema`, `execute`) dispatch with effects via `Impls` |
| Floats | Typed reject | Not in the minimal surface |
| Full Astrin weave scripts | Mostly run | `tools.*` chains parse and check; with `Impls` registered they dispatch, including bare-name `domains`/`manifest`/`schema`/`execute` |

## Legend

- *Rule*: kebab-case refusal name (`steps-exceeded`); every error carries one.
- *Pre-flight*: the checker pass before any evaluation; zero undefined at runtime.
- *Fail-closed*: breach aborts with rule + limit + bytes, no partial output.
- *Tijera*: the 16 KiB emission cap with its verbatim marker.
- *Trace*: the citable per-run artifact; *receipts* quote its ID.
- *Allow hook*: `Host.Allow func(tool string) bool` gating calls; nil opens all. *Registry*: `Host{Sigs map[string]Sig}` with `Sig{Params}` — see Host registry above.
