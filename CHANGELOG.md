# Changelog

You track here what each slice put in your hands. One entry per
slice, newest last, with the landing commit so you can verify any
claim against history.

Version `0.1.0` (`LangVersion`) · Go 1.27.3 · `CGO_ENABLED=0` ·
module `github.com/Seinra/ariadne`.

## T0 — Seed + pinned version (`b6143ec`)

You get the repo and the promise: `LangVersion = "0.1.0"` with a test
that refuses silent bumps, so every trace your receipts cite carries
a version you can trust.

## T1 — Lexer core (`406333d`)

You get the scanner: tokens with byte spans and fail-closed lexical
errors. Nothing parses yet — you get positions every later error
will stand on.

## T2 — Lexer words (`1b6f905`)

You get reserved keywords (`true`, `false`, `nil`), decimal-only
ints, and pinned literal boundaries: hex, floats, runes, and bad
escapes refuse with positioned errors instead of surprising you at
runtime.

## T3 — Parser core (`3074b8f`)

You get the AST and the recursive-descent parser: `if`, calls,
literals, blocks. Structure only — you still get no evaluation and no
type checks.

## T4 — Parser filter (`9791dac`)

You get iteration confined to blocks: `for x in xs { }` parses only
inside block bodies, and a program-level `for` refuses by name. The
hostile surface (`load`, `import`, `spawn`, `await`, and friends)
becomes one reserved kind the parser never sees as identifiers.

## T5 — Checker rules (`6e3f75b`)

You get total pre-flight: unbound names, unlisted callees, and
out-of-scope loop variables refuse as typed errors carrying their
rule — before anything evaluates.

## T6 — Hostile corpus (`dc8dccd`)

You get the adversarial tables that pin the T5 rejections: 23 hostile
subcases that must refuse, so future changes cannot soften the
pre-flight by accident.

## T7 — Runtime eval + steps/wall (`b7ecc0b`)

You get evaluation over checked ASTs plus the first two budget
dimensions: steps per node and a wall-clock derived from the run
context.

## T8 — Memory fail-closed (`5cd9a3d`)

You get byte-exact memory accounting: every allocation charges
against the quota and the first breach aborts with the rule, the
limit, and the bytes needed. A zero quota denies the first charge.

## T9 — Output quota + Tijera (`08e7d91`)

You get bounded emission: output charges once, post-eval, and
anything past 16 KiB keeps the head plus the verbatim marker
`...[tijera: truncated at 16384 bytes]`, with the `Truncated` flag —
not the marker — as your authority.

## T10 — Canonical trace (`129e028`)

You change one signature and get citable executions: `Run` returns
`(Result, Trace, error)` together, and `Trace.ID()` is byte-identical
for the same source under the same limit. Receipts quote the ID,
never raw source.

## T11 — Dicts, lists, index, `len` (`f2f3922`)

You get the first composite values: immutable dicts (string keys,
sorted render) and lists, byte-based indexing (negatives refused),
`len` over lists, strings, and dict keys, and deep `==`.

## T12 — Syntax reference (`aabc8de`)

You get [SYNTAX.md](SYNTAX.md): the stranger-tested language
reference with CI-executed examples, plus the compat matrix showing
where the live weave stands.

## T13 — Hardening, no behavior change (`e5f6889`)

You get the same behavior with stronger bones: shared helpers, exact
byte-level index pins, caller-bug messages, and a trace header free
of internal names. Nothing you wrote changes meaning.

## T14 — Host registry + static arity (`56c0cde`)

You declare tool signatures and the checker enforces them: `Host{Sigs}`
with named, required-or-optional params, unknown-argument conservatism,
and a new `arity-mismatch` rule. Your checker stands at 100%.

## T15 — True line/column + registry validation (`7da265b`)

You get real positions on every error — 1-based line and byte-column
through one shared table — and a host that validates itself first:
a miswired `Sig` fails closed naming the `Sig` and both params before
any program check runs.

## T17 — Full surface (`6b03baf`)

You get the surface the weave actually needs: top-level `=` globals,
nested list/dict comprehensions with `if`, `for` over lists, dicts,
and `range()` (1–3 args), `def` with defaults, kwargs, and recursion,
and single-quotes identical to double. (T16 mapped the gaps
read-only; T17 closed them.)

## T18 — Real dispatch (`76c8365`)

You wire implementations and your tools run: `Host{Impls}` maps each
registered name to a sync provider, the four weave tools (`domains`,
`manifest`, `schema`, `execute`) dispatch through `WeaveSigs()`, and
a known tool with no implementation fails closed with `host-failure`
instead of a silent nil. Each dispatch charges 1 step plus the
measured return; provider errors name the tool plus the cause, never
your inputs.

## T19 — E2E parity (`5b4fd04`)

You get the proof your scripts survive contact with the weave:
chain, burn, and flood fixtures mirror the live shapes end to end —
dispatch, quotas, hostile legs that still refuse, and replay
determinism — with zero engine changes.

## T20 — JSON bridge (`625f574`)

You cross provider JSON without inventing precision: `ValueFromJSON`
converts exact integrals in int64 range and refuses fractional,
out-of-range, malformed, oversize, and trailing-data payloads with
`type-error`. Float literals stay rejected in the language; only host
JSON crosses here.

## T21 — Public docs (`c925932`)

You get the stranger-tested public surface: README + quickstart +
architecture + CHANGELOG with SYNTAX de-jargonized and 4 runnable
Examples green in CI. Docs carry no verbatim chat strings.

## T22 — Report leg (`2f9a654`)

You get CI reporting to the PR: the report leg resolves the open
PR for the current branch and posts the verdict — steps, budget
consumption, trace IDs — failing closed with a typed refusal when
no PR is open. Auth state reports ok with no secrets on disk;
SYNTAX normalized to LF.

## v0.1.1 — Public facade + doc fixes (unreleased)

You get the top-level `ariadne` package: the smallest public facade
an external module can import — `Parse`, `Run`, `Host`, `Provider`,
`Sig`, `Param` (+ `ParserParam`, `FuncParam`), `Value` with the
concrete types, the five typed errors (`LexerError`, `ParserError`,
`CheckerError`, `RuntimeError`, `BudgetError`), `ValueFromJSON`,
`Budget` + `Tracker`, `WeaveSigs`, and `LangVersion`. Re-export
only: every wrapper returns internal errors intact, so `errors.As`
keeps matching, and no evaluation semantics changes. `LangVersion`
stays `"0.1.0"`. Docs: T22 rewritten to behavior, the release
record no longer names SHAs or internal announce steps, the README
landing drops pilot jargon, and quickstart duplicates defer to
SYNTAX.
