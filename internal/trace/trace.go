// Package trace is the canonical per-execution artifact: the inputs
// hash, the consumed quotas, the truncated output, the outcome, and
// the language version stamp. One execution always yields the
// identical Trace from the same inputs (deterministic replay), and
// receipts cite it by ID. Construction is pure and deterministic:
// Emit takes primitives only (never a live machine, never a clock),
// so the same inputs always yield the identical Trace and replay is
// byte-comparable. Wall-clock is excluded by construction — no Wall
// field exists — so timeouts affect the outcome (cancelled) but
// never the artifact bytes.
package trace

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/Seinra/ariadne/internal/ary"
)

// OutcomeOK marks a clean run; any other outcome is the S4 rule that
// stopped it (checker, budget, or runtime rule name).
const OutcomeOK = "ok"

// EmitParams carries the execution facts Emit binds into a Trace.
// A struct, not positional arguments: Steps/Mem/Out share integer
// types and Src/Output/Outcome are all strings, so transposing two
// arguments would still compile while silently misattributing the
// artifact. Named fields make that impossible.
type EmitParams struct {
	Src       string
	Steps     int
	Mem       int64
	Out       int
	Output    string
	Truncated bool
	Outcome   string
}

// Trace is the canonical execution artifact. SourceHash/SourceLen
// identify the executed source without carrying secrets in the
// clear; Steps/Mem/Out are the consumed quotas; Output is the
// Tijera-bounded emission with its Truncated flag authoritative;
// Outcome is OutcomeOK or the stopping S4 rule; Version stamps
// ary.LangVersion (S8).
type Trace struct {
	SourceHash string
	SourceLen  int
	Steps      int
	Mem        int64
	Out        int
	Output     string
	Truncated  bool
	Outcome    string
	Version    string
}

// Emit builds the artifact from execution primitives. It hashes the
// source text (never stored raw) and stamps the language version; it
// reads no clock and touches no map, so output is deterministic.
func Emit(p EmitParams) Trace {
	sum := sha256.Sum256([]byte(p.Src))
	return Trace{
		SourceHash: hex.EncodeToString(sum[:]),
		SourceLen:  len(p.Src),
		Steps:      p.Steps,
		Mem:        p.Mem,
		Out:        p.Out,
		Output:     p.Output,
		Truncated:  p.Truncated,
		Outcome:    p.Outcome,
		Version:    ary.LangVersion,
	}
}

// field prefixes one variable-length field with its byte length so
// the encoding is unambiguous without escaping.
func field(s string) string {
	return strconv.Itoa(len(s)) + ":" + s
}

// encode lays the artifact out in fixed order over length-prefixed
// fields and decimal quotas. The layout is the receipt contract:
// change it and the golden test breaks loudly instead of silently
// forking verification.
func (t Trace) encode() []byte {
	var b strings.Builder
	b.WriteString("ariadne-trace/v1|")
	b.WriteString(field(t.SourceHash))
	b.WriteString("|")
	b.WriteString(strconv.Itoa(t.SourceLen))
	b.WriteString("|")
	b.WriteString(strconv.Itoa(t.Steps))
	b.WriteString("|")
	b.WriteString(strconv.FormatInt(t.Mem, 10))
	b.WriteString("|")
	b.WriteString(strconv.Itoa(t.Out))
	b.WriteString("|")
	b.WriteString(field(t.Output))
	b.WriteString("|")
	if t.Truncated {
		b.WriteString("1")
	} else {
		b.WriteString("0")
	}
	b.WriteString("|")
	b.WriteString(field(t.Outcome))
	b.WriteString("|")
	b.WriteString(field(t.Version))
	return []byte(b.String())
}

// ID is the binding digest over the canonical encoding: the single
// hash a receipt cites for this exact execution.
func (t Trace) ID() string {
	sum := sha256.Sum256(t.encode())
	return hex.EncodeToString(sum[:])
}
