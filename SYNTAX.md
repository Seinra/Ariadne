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
| String | `"a\nb"` (`\\ \" \n \t \r`) | Raw when rendered (no quotes); bytes, not runes |
| Bool | `true`, `false` | Only strict bools in `if` |
| Nil | `nil` | Empty program and empty block yield nil |
| List | `[1, 2]` | Immutable; renders `[1 2]` |
| Dict | `{"a": 1}` | String keys only; renders `{"a": 1}`, keys sorted |

## Surface: what exists

| Form | Shape | Notes |
| --- | --- | --- |
| Block | `{ stmt1 stmt2 }` | Value is the last statement |
| `if` | `if cond { }` (cond must be Bool) | No else; yields nil when skipped |
| `for` | `for x in N { }` | `N` is an int, range `0..n-1`; block-only; `n<=0` runs zero times |
| Call | `name(args)` | Arity/types checked against the host registry (`Host{Sigs}`); unlisted callees stay allow-gated, evaluated left to right |
| `print(x)` | 1 arg (checker-pinned builtin), yields nil | Appends the rendered arg to the output sink |
| `len(x)` | 1 arg (checker-pinned builtin) | Length of list/string, key count of dict |
| Index | `a[i]`, `a["k"]` | Lists/strings by int (bytes; negatives rejected); dicts by string key |
| `==`, `!=` | Deep equality | By value, including lists and dicts |
| Arithmetic | `+ - * / %`, comparisons, `&& \|\|` `!` | `&&`/`\|\|` short-circuit; `/` by zero is a typed error |

## Surface: what does not exist

`def`, `load`, `import`, assignment (`=`), `while`, goroutines, free
imports, floats, comprehensions, methods, `range`. The words
`func import package go defer chan load def lambda spawn race cancel
await yield class global nonlocal async` are reserved and rejected
with a positioned, word-specific error anywhere they appear.

## Errors

Every failure is a typed error naming its rule (S4 shape). Pre-flight
rejections come from the checker, quota refusals from the budget,
evaluation faults from the runtime — distinguishable with `errors.As`.
Positions are real: every error carries the byte offset and span plus
the true 1-based line and byte-column resolved through the executed
source (one shared table; see `internal/lexer/lines.go`).

| Rule | When | Phase |
| --- | --- | --- |
| `undefined-name` | Unknown identifier | Check |
| `unbound-callable` | Callee not in the allow hook | Check + eval |
| `arity-mismatch` | Arg count outside the registered `Sig` range (or ≠1 for `len`/`print`) | Check |
| `out-of-scope` | `for`-var used outside its body, or shadowed outer binding | Check |
| `steps-exceeded` | Step quota spent (`limit` steps) | Budget |
| `mem-exceeded` | Byte quota spent (`limit` bytes, `need` bytes) | Budget |
| `out-exceeded` | Output quota spent (`limit` bytes, `need` bytes) | Budget |
| `cancelled` | Context done (beats every quota) | Budget |
| `not-iterable` | `for` over a non-int | Eval |
| `condition-not-bool` | `if` over a non-bool | Eval |
| `type-error` | Wrong-type operation (bad index, key, operand; statically known host-arg of the wrong `Sig` type) | Check + eval |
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
| For binding | 16 + name length | One map entry per iteration |
| List element | 8 | One value slot |
| Dict entry | 16 + key length | One map entry, string keys only |
| String | Decoded length | Bytes out, never the source text |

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
- `Outcome`: `ok`, or the S4 rule that stopped the run.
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
decides). No dispatch: an allowed call yields `nil` (S5-exec parked).
`len`/`print` pin arity 1 as language builtins, outside the registry.
`Check` validates the registry itself first, in sorted-key order: a `Sig`
that places a required param after an optional one is a host bug and
fails closed with `arity-mismatch` naming the `Sig` and both params —
before any program check runs.

## Astrin compatibility

| Astrin usage | In Ariadne | Notes |
| --- | --- | --- |
| `print(x)` | Runs | Sink + Tijera + Out quota |
| `tools.*` allowed | Runs, yields nil | Registry entry optional (arity/types checked when present); no provider dispatch yet (S5) |
| `tools.*` denied | Typed reject `unbound-callable` | Check + eval double-gate |
| `len(x)`, indexing, dict/list literals | Runs | Since 0.1.0 surface |
| Comprehensions, `def`, `range`, `import`, `=` | Typed reject | Reserved or unsupported-node |
| Floats, methods | Typed reject | Not in the minimal surface |
| Full Astrin weave scripts | Do not run end to end | Needs S5 providers + comprehension-class syntax |

## Legend

- *Rule*: kebab-case refusal name (`steps-exceeded`); every error carries one.
- *Pre-flight*: the checker pass before any evaluation; zero undefined at runtime.
- *Fail-closed*: breach aborts with rule + limit + bytes, no partial output.
- *Tijera*: the 16 KiB emission cap with its verbatim marker.
- *Trace*: the citable per-run artifact; *receipts* quote its ID.
- *Allow hook*: `Host.Allow func(tool string) bool` gating calls; nil opens all. *Registry*: `Host{Sigs map[string]Sig}` with `Sig{Params}` — see Host registry above.

## Checklist

- [ ] My script parses: no reserved words, `for` only inside blocks.
- [ ] Every call is allowed or intentionally denied (typed reject, not a crash).
- [ ] Quotas fit the job: steps for nodes, mem for bytes, out for emission.
- [ ] I cite `Trace.ID()`, never raw source, in receipts.

## Next step

Wire provider dispatch for `tools.*` (S5) to run real Astrin scripts, or
cite `Trace.ID()` from receipts as execution evidence.
