# Ariadne

Go-dialect DSL (Go 1.27.3, zero-CGO, single binary) for composing and filtering tool calls. Replaces Starlark-Go in the Astrin weave sandbox.

Status: spike — MVP is bounded in-process memory, total pre-flight rejection, a single `Budget{steps,mem,wall,out}`, and a canonical trace per execution.

Toolchain: Go 1.27.3 · `CGO_ENABLED=0` always.
