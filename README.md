# Ariadne

Go-dialect DSL (Go 1.27.3, zero-CGO) for composing and
filtering tool calls — your binary stays single, no runtime beside it. You write small scripts that decide *what* to
call and *what* to keep; Ariadne embeds in your Go binary,
no sidecar runtime, no external evaluator.

If it compiles, it runs: every script clears a total pre-flight
before a single node evaluates, draws from one
`Budget{Steps, Mem, Wall, Out}`, and emits a canonical `Trace` your
receipts cite by ID. `main` is green.

Version `0.1.0` (`LangVersion`) · Go 1.27.3 · `CGO_ENABLED=0` always ·
module `github.com/Seinra/ariadne`.

## Run your first script in under 5 minutes

You need Go 1.27.3 and this repo. Every example below runs in CI —
the expected outputs cannot drift from the implementation.

```go
import (
	"context"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/parser"
	"github.com/Seinra/ariadne/internal/runtime"
}

prog, err := parser.Parse(`{ print(len([10, 20])) }`)
if err != nil {
	// parse failure: positioned, typed, before anything runs
}
host := checker.Host{Allow: func(string) bool { return true }}
limit := budget.Budget{Steps: 10000, Mem: 1 << 20, Out: 1 << 20}
res, tr, err := runtime.Run(context.Background(), `{ print(len([10, 20])) }`, prog, host, limit)
if err != nil {
	// typed refusal naming its rule — never a crash, never partial output
}
// res.Output == "2nil", res.Truncated == false
// tr.Outcome == "ok"; tr.ID() cites this exact execution
```

You compose builtins (`len` counts the list, `print` emits it) and
the emission joins prints with the rendered final value. Verify it
yourself:

```sh
CGO_ENABLED=0 go test ./internal/runtime/ -run 'ExampleRun_composeFilter' -v
```

## Where to go next

- You learn by doing: [docs/quickstart.md](docs/quickstart.md) walks
  you from zero to your first script with `=`, comprehensions,
  `for`, `def`, and real tool dispatch, each step with its expected
  output.
- You look up the full surface: [SYNTAX.md](SYNTAX.md) is the
  language reference — values, surface forms, errors, budget units,
  Tijera, trace, host registry, and Astrin compatibility.
- You understand the design: [docs/architecture.md](docs/architecture.md)
  explains the pipeline, the single budget, the citable trace, and
  host dispatch — no history, only the design as it stands.
- You track what landed: [CHANGELOG.md](CHANGELOG.md) records every
  release from seed to JSON bridge.

## Pins

- Toolchain: Go 1.27.3, `CGO_ENABLED=0` on every command.
- Language: `LangVersion = "0.1.0"`, stamped on every trace.
- Emission cap: 16 KiB (`TijeraLimit`); the `Truncated` flag is
  authoritative.
- Registry: one `Host` per execution (no globals); unknown tools
  stay allow-gated and fail closed, never silent nil.
