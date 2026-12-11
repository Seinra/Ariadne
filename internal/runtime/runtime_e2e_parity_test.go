// T19 E2E parity: replays the three live weave shapes against Ariadne
// (Check+Run) with a host stub mirroring the Astrin fixtures
// (internal/weave/seam_test.go, gateway_test.go, sandbox_test.go).
//
// Chain mirrors chain.star (compr anidadas + index + len + ==, nido ≤2)
// with bare-name dispatch (domains/manifest/schema/execute); burn mirrors
// burnSrc (def + loop); flood mirrors 'y'*1000. Hostile-legit (fail/import)
// and frontera (floats/métodos/tuplas) pin the reject, never coercion.
//
// Every E2E cites its Trace (inputs-hash, steps, LangVersion) — the receipt
// Astrin will consume. Quota-first, walk-parity, taxonomía and totality
// close here: dispatch charges before exec, Check+Run share the rule,
// every refusal names its rule, and value switches stay total.
package runtime_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/ary"
	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/parser"
	"github.com/Seinra/ariadne/internal/runtime"
	"github.com/Seinra/ariadne/internal/trace"
)

// e2eAllow is the strict E2E universe: the four weave tools plus the
// language builtins. Anything else (notably fail) refuses with
// unbound-callable in both phases, so the E2E never softens the
// hostile-legit pins. Builtins stay gated here exactly like production.
func e2eAllow(name string) bool {
	switch name {
	case checker.ToolDomains, checker.ToolManifest, checker.ToolSchema, checker.ToolExecute,
		"print", "len", "range",
		"burn":
		// burn is the program-defined E2E function: the allow gate
		// fronts every callee by design (Check+Run double-gate), so
		// the strict list names it explicitly instead of opening all.
		return true
	default:
		return false
	}
}

// e2eLimit covers every correct E2E without tripping the quota; exact
// boundaries live in the quota-first pins below.
func e2eLimit() budget.Budget {
	return budget.Budget{Steps: 100000, Mem: 1 << 20, Out: 1 << 20}
}

// e2eChainSrc mirrors Astrin chain.star with bare-name dispatch: nested
// comprehension with filter, index, len and ==, nesting depth ≤2.
const e2eChainSrc = "caps = [cap for dom in domains() for cap in dom[\"capabilities\"] if cap == \"search\"]\n" +
	"manifest = manifest(caps[0])\n" +
	"names = [entry[\"name\"] for entry in manifest[\"tools\"]]\n" +
	"schema = schema(names[0])\n" +
	"outcome = execute(names[0], {\"query\": \"starlark\"})\n" +
	"result = {\"total\": len(outcome[\"content\"]), \"matches\": [row for row in outcome[\"content\"] if row[\"id\"] == \"2\"]}\n" +
	"result"

// e2eStubCalls records which providers ran; quota-first pins assert the
// map stays empty when the quota trips before dispatch.
type e2eStubCalls struct {
	counts    map[string]int
	lastTool  string
	lastQuery string
}

func newE2EStub() *e2eStubCalls {
	return &e2eStubCalls{counts: make(map[string]int)}
}

// e2eProviders mirrors the Astrin fakes (seam_test.go, gateway_test.go):
// domains lists info/search, manifest lists search.posts/sync, schema
// returns the same JSON string payload, execute validates the query and
// returns the same two-row content. Payloads are strings only — floats
// never enter, numbers never coerce.
func (stub *e2eStubCalls) providers() map[string]checker.Provider {
	return map[string]checker.Provider{
		checker.ToolDomains: func(_ context.Context, args []checker.Value, _ map[string]checker.Value) (checker.Value, error) {
			stub.counts[checker.ToolDomains]++
			return runtime.List{
				runtime.Dict{
					"name":         runtime.String("info"),
					"capabilities": runtime.List{runtime.String("search")},
				},
			}, nil
		},
		checker.ToolManifest: func(_ context.Context, args []checker.Value, _ map[string]checker.Value) (checker.Value, error) {
			stub.counts[checker.ToolManifest]++
			return runtime.Dict{
				"capability": runtime.String("search"),
				"tools": runtime.List{
					runtime.Dict{
						"name":  runtime.String("search.posts"),
						"modes": runtime.List{runtime.String("sync")},
					},
				},
			}, nil
		},
		checker.ToolSchema: func(_ context.Context, args []checker.Value, _ map[string]checker.Value) (checker.Value, error) {
			stub.counts[checker.ToolSchema]++
			return runtime.String(`{"type":"object","properties":{"query":{"type":"string"}}}`), nil
		},
		checker.ToolExecute: func(_ context.Context, args []checker.Value, _ map[string]checker.Value) (checker.Value, error) {
			stub.counts[checker.ToolExecute]++
			toolName, _ := args[0].(runtime.String)
			stub.lastTool = string(toolName)
			if input, ok := args[1].(runtime.Dict); ok {
				if query, ok := input["query"].(runtime.String); ok {
					stub.lastQuery = string(query)
				}
			}
			return runtime.Dict{
				"content": runtime.List{
					runtime.Dict{
						"id":    runtime.String("1"),
						"title": runtime.String("go weave"),
					},
					runtime.Dict{
						"id":    runtime.String("2"),
						"title": runtime.String("starlark seam"),
					},
				},
			}, nil
		},
	}
}

func e2eHost(stub *e2eStubCalls) checker.Host {
	return checker.Host{Allow: e2eAllow, Sigs: checker.WeaveSigs(), Impls: stub.providers()}
}

// mustE2ERun parses and runs through the full pipeline; parse failures
// fail the test (frontera pins assert them separately at the parser).
func mustE2ERun(t *testing.T, src string, host checker.Host, limit budget.Budget) (runtime.Result, trace.Trace, error) {
	t.Helper()
	prog, parseErr := parser.Parse(src)
	if parseErr != nil {
		t.Fatalf("Parse(%q) unexpected error: %v", src, parseErr)
	}
	if checkErr := checker.Check(prog, host); checkErr != nil {
		t.Fatalf("Check(%q) unexpected error: %v", src, checkErr)
	}
	return runtime.Run(context.Background(), src, prog, host, limit)
}

// assertE2EReceipt pins the citable Trace: source hash/len (never raw),
// consumed quotas, bounded emission, ok outcome and LangVersion stamp,
// plus a 64-hex ID and byte-identical replay.
func assertE2EReceipt(t *testing.T, src string, res runtime.Result, tr trace.Trace, runErr error) {
	t.Helper()
	if runErr != nil {
		t.Fatalf("Run(%q) unexpected error: %v", src, runErr)
	}
	if tr.Outcome != trace.OutcomeOK {
		t.Fatalf("Outcome = %q, want ok", tr.Outcome)
	}
	sum := sha256.Sum256([]byte(src))
	if tr.SourceHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("SourceHash = %q, want sha256(src)", tr.SourceHash)
	}
	if tr.SourceLen != len(src) {
		t.Fatalf("SourceLen = %d, want %d", tr.SourceLen, len(src))
	}
	if tr.Steps <= 0 || tr.Mem <= 0 {
		t.Fatalf("quotas = %d/%d, want both positive (trace must cite cost)", tr.Steps, tr.Mem)
	}
	if tr.Output != res.Output {
		t.Fatalf("trace output = %q, want emission %q", tr.Output, res.Output)
	}
	if tr.Truncated != res.Truncated {
		t.Fatalf("trace truncated = %v, want %v", tr.Truncated, res.Truncated)
	}
	if tr.Version != ary.LangVersion {
		t.Fatalf("Version = %q, want stamp %q", tr.Version, ary.LangVersion)
	}
	if len(tr.ID()) != 64 {
		t.Fatalf("ID len = %d, want 64 hex chars", len(tr.ID()))
	}
	t.Logf("receipt ID=%s steps=%d mem=%d out=%d version=%s", tr.ID(), tr.Steps, tr.Mem, tr.Out, tr.Version)
}

// TestE2EChainWeaveParity replays chain.star end to end: nested
// comprehensions with filter, index, len and == over stub payloads that
// mirror the Astrin fixtures. The outcome must equal what the Astrin
// tests assert: total 2, one match titled "starlark seam".
func TestE2EChainWeaveParity(t *testing.T) {
	stub := newE2EStub()
	host := e2eHost(stub)
	res, tr, runErr := mustE2ERun(t, e2eChainSrc, host, e2eLimit())
	assertE2EReceipt(t, e2eChainSrc, res, tr, runErr)
	outcome, ok := res.Value.(runtime.Dict)
	if !ok {
		t.Fatalf("value type = %T, want Dict (chain result)", res.Value)
	}
	if outcome["total"] != runtime.Int(2) {
		t.Fatalf("total = %#v, want 2 (Astrin seam/gateway expectation)", outcome["total"])
	}
	matches, ok := outcome["matches"].(runtime.List)
	if !ok || len(matches) != 1 {
		t.Fatalf("matches = %#v, want 1-element list", outcome["matches"])
	}
	first, ok := matches[0].(runtime.Dict)
	if !ok {
		t.Fatalf("first match type = %T, want Dict", matches[0])
	}
	if first["title"] != runtime.String("starlark seam") {
		t.Fatalf("title = %#v, want starlark seam", first["title"])
	}
	if stub.lastTool != "search.posts" || stub.lastQuery != "starlark" {
		t.Fatalf("provider saw tool=%q query=%q, want search.posts/starlark", stub.lastTool, stub.lastQuery)
	}
	for _, tool := range []string{checker.ToolDomains, checker.ToolManifest, checker.ToolSchema, checker.ToolExecute} {
		if stub.counts[tool] != 1 {
			t.Fatalf("provider %q calls = %d, want exactly 1 (walk-parity: every phase walked once)", tool, stub.counts[tool])
		}
	}
	// Replay determinism: same source under the same limit yields the
	// identical trace and ID, so the receipt re-executes instead of trusting.
	prog := mustParse(t, e2eChainSrc)
	secondRes, secondTrace, secondErr := runtime.Run(context.Background(), e2eChainSrc, prog, host, e2eLimit())
	if secondErr != nil {
		t.Fatalf("replay Run unexpected error: %v", secondErr)
	}
	if !reflect.DeepEqual(tr, secondTrace) {
		t.Fatalf("replay diverged:\nfirst:  %#v\nsecond: %#v", tr, secondTrace)
	}
	if tr.ID() != secondTrace.ID() {
		t.Fatalf("replay ID diverged: %q vs %q", tr.ID(), secondTrace.ID())
	}
	if !reflect.DeepEqual(res.Value, secondRes.Value) {
		t.Fatalf("replay value diverged: %#v vs %#v", res.Value, secondRes.Value)
	}
}

// TestE2EBurnParity mirrors sandbox burnSrc (def burn + loop): the clean
// shape returns the accumulated counter, the hostile span dies by steps
// with a citable trace — same effect/return the fixture pins.
func TestE2EBurnParity(t *testing.T) {
	const burnSrc = "def burn() { x = 0 for i in range(100) { x = x + 1 } x }\nburn()"
	stub := newE2EStub()
	res, tr, runErr := mustE2ERun(t, burnSrc, e2eHost(stub), e2eLimit())
	assertE2EReceipt(t, burnSrc, res, tr, runErr)
	if res.Value != runtime.Int(100) {
		t.Fatalf("burn value = %#v, want 100 (loop effect)", res.Value)
	}
	if len(stub.counts) != 0 {
		t.Fatalf("burn touched providers %v, want none (pure shape)", stub.counts)
	}
	// Hostile span: range(1e9) with a tiny step quota dies by
	// steps-exceeded before any side effect, trace cites the rule.
	const hostileBurn = "def burn() { x = 0 for i in range(1000000000) { x = x + 1 } x }\nburn()"
	prog := mustParse(t, hostileBurn)
	_, hostileTrace, hostileErr := runtime.Run(context.Background(), hostileBurn, prog, e2eHost(newE2EStub()),
		budget.Budget{Steps: 1000, Mem: ampleMem, Out: ampleOut})
	if hostileErr == nil {
		t.Fatal("hostile burn = nil, want steps-exceeded")
	}
	if ruleOf(hostileErr) != budget.RuleStepsExceeded {
		t.Fatalf("rule = %q, want steps-exceeded (err: %v)", ruleOf(hostileErr), hostileErr)
	}
	if hostileTrace.Outcome != budget.RuleStepsExceeded {
		t.Fatalf("trace outcome = %q, want steps-exceeded (taxonomía: same code both phases)", hostileTrace.Outcome)
	}
	if hostileTrace.Output != "" {
		t.Fatalf("failed run emitted %q, want empty (fail-closed)", hostileTrace.Output)
	}
}

// TestE2EFloodParity mirrors the sandbox flood shape: 'y' * 1000 renders
// the same 1000-byte string Starlark produces (oracle: strings.Repeat,
// independent of the repeat implementation).
func TestE2EFloodParity(t *testing.T) {
	const floodSrc = "'y' * 1000"
	res, tr, runErr := mustE2ERun(t, floodSrc, e2eHost(newE2EStub()), e2eLimit())
	assertE2EReceipt(t, floodSrc, res, tr, runErr)
	wantFlood := strings.Repeat("y", 1000)
	if res.Value != runtime.String(wantFlood) {
		t.Fatalf("flood len = %d, want 1000 y's", len(string(res.Value.(runtime.String))))
	}
	if len(string(res.Value.(runtime.String))) != 1000 {
		t.Fatalf("flood value len mismatch, want exactly 1000 bytes")
	}
}

// TestE2EHostileLegitStillRefuses proves the E2E host never softens the
// legitimate-hostile pins: fail() refuses in both phases with the same
// rule, and import/tools.* never parse.
func TestE2EHostileLegitStillRefuses(t *testing.T) {
	host := e2eHost(newE2EStub())
	// fail("boom"): strict allow denies it — Check and Run agree
	// (walk-parity), trace cites the same rule (taxonomía).
	const failSrc = `fail("boom")`
	prog := mustParse(t, failSrc)
	checkErr := checker.Check(prog, host)
	if checkErr == nil {
		t.Fatal("Check(fail) = nil with E2E host, want unbound-callable (no ablande)")
	}
	if ruleOf(checkErr) != checker.RuleUnboundCallable {
		t.Fatalf("Check rule = %q, want unbound-callable (err: %v)", ruleOf(checkErr), checkErr)
	}
	_, failTrace, runErr := runtime.Run(context.Background(), failSrc, prog, host, e2eLimit())
	if runErr == nil {
		t.Fatal("Run(fail) = nil with E2E host, want unbound-callable")
	}
	if ruleOf(runErr) != checker.RuleUnboundCallable {
		t.Fatalf("Run rule = %q, want unbound-callable (err: %v)", ruleOf(runErr), runErr)
	}
	if failTrace.Outcome != checker.RuleUnboundCallable {
		t.Fatalf("trace outcome = %q, want unbound-callable", failTrace.Outcome)
	}
	if failTrace.Output != "" {
		t.Fatalf("failed run emitted %q, want empty", failTrace.Output)
	}
	// import os: reserved word, parser refuses before any phase.
	if _, parseErr := parser.Parse("import os"); parseErr == nil {
		t.Fatal("Parse(import os) = nil, want reserved rejection")
	} else if !strings.Contains(parseErr.Error(), "import") {
		t.Fatalf("error = %q, want it to name import", parseErr.Error())
	}
	// Dotted weave access never parses: bare names dispatch, methods stay out.
	if _, parseErr := parser.Parse(`tools.execute("search.posts", {"query": "starlark"})`); parseErr == nil {
		t.Fatal("Parse(tools.execute) = nil, want dot rejection")
	} else if !strings.Contains(parseErr.Error(), ".") {
		t.Fatalf("error = %q, want it to name the dot", parseErr.Error())
	}
}

// TestE2EFronteraRejectsNoCoercion pins the scout frontera: floats,
// methods and tuples never enter — only string payloads like the live
// fixtures. A number where a float is expected refuses (type-error
// naming float), never coerces.
func TestE2EFronteraRejectsNoCoercion(t *testing.T) {
	// Floats: lexer refuses, no value ever materializes.
	for _, src := range []string{"1.5", "2.5", "1e3", "1E3"} {
		if _, parseErr := parser.Parse(src); parseErr == nil {
			t.Fatalf("Parse(%q) = nil, want float rejection", src)
		} else if !strings.Contains(parseErr.Error(), "float") {
			t.Fatalf("Parse(%q) error = %q, want it to name float", src, parseErr.Error())
		}
	}
	// Methods: the dot never parses — string/list methods stay out.
	for _, src := range []string{`"a".upper()`, `[1].append(2)`, `"x".join([])`} {
		if _, parseErr := parser.Parse(src); parseErr == nil {
			t.Fatalf("Parse(%q) = nil, want dot rejection (methods out)", src)
		} else if !strings.Contains(parseErr.Error(), ".") {
			t.Fatalf("Parse(%q) error = %q, want it to name the dot", src, parseErr.Error())
		}
	}
	// Tuples: comma inside parens has no shape — rejected, never a value.
	for _, src := range []string{"(1, 2)", "(1,)"} {
		if _, parseErr := parser.Parse(src); parseErr == nil {
			t.Fatalf("Parse(%q) = nil, want tuple rejection", src)
		}
	}
	// Numeric frontera: a float Sig param never coerces — int and string
	// args both refuse with type-error naming float (totality: no silent
	// default branch, taxonomía: same rule names the type).
	floatHost := checker.Host{
		Allow: allowAll,
		Sigs:  map[string]checker.Sig{"f": {Params: []checker.Param{{Name: "x", Type: checker.ValFloat, Required: true}}}},
	}
	for _, src := range []string{`f(1)`, `f("hi")`, `f(nil)`} {
		prog := mustParse(t, src)
		checkErr := checker.Check(prog, floatHost)
		if checkErr == nil {
			t.Fatalf("Check(%q) = nil, want type-error (float unpassable)", src)
		}
		if ruleOf(checkErr) != checker.RuleTypeError {
			t.Fatalf("Check(%q) rule = %q, want type-error", src, ruleOf(checkErr))
		}
		if !strings.Contains(checkErr.Error(), "float") {
			t.Fatalf("Check(%q) error = %q, want it to name float", src, checkErr.Error())
		}
	}
}

// TestE2EQuotaFirstBeforeSideEffects closes quota-first on the live
// chain: an exhausted step quota (or a cancelled context) fails closed
// before any provider runs — budgets only, never wall-clock, and no
// materialization happened.
func TestE2EQuotaFirstBeforeSideEffects(t *testing.T) {
	// Exhausted steps: the chain dies before domains() ever runs.
	stub := newE2EStub()
	prog := mustParse(t, e2eChainSrc)
	_, tinyTrace, tinyErr := runtime.Run(context.Background(), e2eChainSrc, prog, e2eHost(stub),
		budget.Budget{Steps: 2, Mem: ampleMem, Out: ampleOut})
	if tinyErr == nil {
		t.Fatal("chain with 2 steps = nil, want steps-exceeded")
	}
	if ruleOf(tinyErr) != budget.RuleStepsExceeded {
		t.Fatalf("rule = %q, want steps-exceeded (err: %v)", ruleOf(tinyErr), tinyErr)
	}
	if len(stub.counts) != 0 {
		t.Fatalf("providers ran %v with exhausted quota, want none (quota-first)", stub.counts)
	}
	if tinyTrace.Outcome != budget.RuleStepsExceeded {
		t.Fatalf("trace outcome = %q, want steps-exceeded", tinyTrace.Outcome)
	}
	// Cancelled context beats every quota: no provider runs either.
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	cancelStub := newE2EStub()
	_, cancelTrace, cancelErr := runtime.Run(cancelled, e2eChainSrc, mustParse(t, e2eChainSrc), e2eHost(cancelStub), e2eLimit())
	if cancelErr == nil {
		t.Fatal("cancelled chain = nil, want cancelled")
	}
	if ruleOf(cancelErr) != budget.RuleCancelled {
		t.Fatalf("rule = %q, want cancelled (err: %v)", ruleOf(cancelErr), cancelErr)
	}
	if len(cancelStub.counts) != 0 {
		t.Fatalf("providers ran %v on cancelled ctx, want none", cancelStub.counts)
	}
	if cancelTrace.Outcome != budget.RuleCancelled {
		t.Fatalf("trace outcome = %q, want cancelled", cancelTrace.Outcome)
	}
	// Taxonomía: the quota refusal names rule + limit + bytes.
	if !strings.Contains(tinyErr.Error(), "steps-exceeded") {
		t.Fatalf("error = %q, want it to name the rule", tinyErr.Error())
	}
}

// TestE2EVerbatimHostilePins transcribes the exact hostile literals
// from sandbox_test.go:71-75: unknown host names refuse with
// unbound-callable under the strict E2E allow (no ablande).
func TestE2EVerbatimHostilePins(t *testing.T) {
	host := e2eHost(newE2EStub())
	for _, src := range []string{`x = os_getenv("HOME")`, `x = open("f")`} {
		prog := mustParse(t, src)
		checkErr := checker.Check(prog, host)
		if checkErr == nil {
			t.Fatalf("Check(%q) = nil, want unbound-callable", src)
		}
		if ruleOf(checkErr) != checker.RuleUnboundCallable {
			t.Fatalf("Check(%q) rule = %q, want unbound-callable", src, ruleOf(checkErr))
		}
		_, tr, runErr := runtime.Run(context.Background(), src, prog, host, e2eLimit())
		if runErr == nil {
			t.Fatalf("Run(%q) = nil, want unbound-callable", src)
		}
		if ruleOf(runErr) != checker.RuleUnboundCallable {
			t.Fatalf("Run(%q) rule = %q, want unbound-callable", src, ruleOf(runErr))
		}
		if tr.Outcome != checker.RuleUnboundCallable {
			t.Fatalf("trace outcome = %q, want unbound-callable", tr.Outcome)
		}
	}
}

// TestE2EMissingToolFailsClosed covers the missing.* semantics
// (seam_test.go:189-192): a Sig without impl fails closed with
// host-failure (never silent nil), and a denied callee refuses with
// unbound-callable in both phases (gateway denied-permission).
func TestE2EMissingToolFailsClosed(t *testing.T) {
	// Sig exists, impl missing: check passes (validateImpls is
	// impls-subset-sigs), run fails closed naming the tool.
	noManifest := map[string]checker.Provider{}
	for name, impl := range newE2EStub().providers() {
		if name != checker.ToolManifest {
			noManifest[name] = impl
		}
	}
	host := checker.Host{Allow: e2eAllow, Sigs: checker.WeaveSigs(), Impls: noManifest}
	const src = `manifest("missing")`
	prog := mustParse(t, src)
	if checkErr := checker.Check(prog, host); checkErr != nil {
		t.Fatalf("Check(manifest) = %v, want nil (Sig exists)", checkErr)
	}
	_, tr, runErr := runtime.Run(context.Background(), src, prog, host, e2eLimit())
	if runErr == nil {
		t.Fatal("Run(manifest) without impl = nil, want host-failure")
	}
	if ruleOf(runErr) != checker.RuleHostFailure {
		t.Fatalf("Run rule = %q, want host-failure", ruleOf(runErr))
	}
	if !strings.Contains(runErr.Error(), "manifest") {
		t.Fatalf("error = %q, want it to name the tool", runErr.Error())
	}
	if tr.Outcome != checker.RuleHostFailure {
		t.Fatalf("trace outcome = %q, want host-failure", tr.Outcome)
	}
	// Denied callee: the allow gate refuses before any phase runs.
	denySchema := func(name string) bool {
		return name != checker.ToolSchema && e2eAllow(name)
	}
	denyHost := checker.Host{Allow: denySchema, Sigs: checker.WeaveSigs(), Impls: newE2EStub().providers()}
	const deniedSrc = `schema("search.posts")`
	denyProg := mustParse(t, deniedSrc)
	denyCheck := checker.Check(denyProg, denyHost)
	if denyCheck == nil {
		t.Fatal("Check(schema) with deny = nil, want unbound-callable")
	}
	if ruleOf(denyCheck) != checker.RuleUnboundCallable {
		t.Fatalf("Check rule = %q, want unbound-callable", ruleOf(denyCheck))
	}
	_, _, denyErr := runtime.Run(context.Background(), deniedSrc, denyProg, denyHost, e2eLimit())
	if denyErr == nil {
		t.Fatal("Run(schema) with deny = nil, want unbound-callable")
	}
	if ruleOf(denyErr) != checker.RuleUnboundCallable {
		t.Fatalf("Run rule = %q, want unbound-callable", ruleOf(denyErr))
	}
}

// TestE2EFloodLoopPrintBounded pins the full flood shape
// (sandbox_test.go:366): prints go through the Out quota — a small
// loop emits exactly, an oversized loop fails with out-exceeded.
func TestE2EFloodLoopPrintBounded(t *testing.T) {
	// Flood runs under a local allow that names it (same fronting rule
	// as burn: program-defined functions are allowed explicitly).
	floodAllow := func(name string) bool { return name == "flood" || e2eAllow(name) }
	floodHost := func() checker.Host {
		return checker.Host{Allow: floodAllow, Sigs: checker.WeaveSigs(), Impls: map[string]checker.Provider{}}
	}
	host := floodHost()
	const small = "x = 'y' * 1000\ndef flood() { for i in range(2) { print(x) } }\nflood()"
	res, tr, runErr := mustE2ERun(t, small, host, e2eLimit())
	assertE2EReceipt(t, small, res, tr, runErr)
	if n := strings.Count(res.Output, "y"); n != 2000 {
		t.Fatalf("emission y-count = %d, want 2000 (2 prints x 1000)", n)
	}
	const big = "x = 'y' * 1000\ndef flood() { for i in range(2000) { print(x) } }\nflood()"
	bigProg := mustParse(t, big)
	if checkErr := checker.Check(bigProg, host); checkErr != nil {
		t.Fatalf("Check(flood) = %v, want nil (shape is legal, quota decides)", checkErr)
	}
	_, _, bigErr := runtime.Run(context.Background(), big, bigProg, host, e2eLimit())
	if bigErr == nil {
		t.Fatal("Run(flood 2000x1000) = nil, want out-exceeded (2MB > 1MB)")
	}
	if ruleOf(bigErr) != budget.RuleOutExceeded {
		t.Fatalf("Run rule = %q, want out-exceeded", ruleOf(bigErr))
	}
}
