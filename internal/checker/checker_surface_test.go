package checker_test

import (
	"testing"

	"github.com/Seinra/ariadne/internal/checker"
)

// T17 R2 triangulate: `=` defines sequentially — use-before-assign
// stays undefined-name, reassignment needs no rule, and the value
// position rejects before the name exists.
func TestSurfaceAssignDefinesSequentially(t *testing.T) {
	for _, src := range []string{"x = 1\nx", "x = 1\nx = x + 1\nx", "{ x = 1\nx }", "{ for i in 2 { x = i } x }"} {
		if err := checker.Check(mustParse(t, src), checker.Host{}); err != nil {
			t.Fatalf("Check(%q) = %v, want nil", src, err)
		}
	}
}

func TestSurfaceAssignUseBeforeAssignIsUndefined(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"bare use", "x"},
		{"use before assign", "x\nx = 1"},
		{"self reference on first assign", "x = x + 1"},
		{"cond sees nothing", "{ if x { 1 } x = true }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkErr := mustCheckError(t, tc.src, nil)
			if checkErr.Rule != checker.RuleUndefinedName {
				t.Fatalf("Check(%q) rule = %q, want %q", tc.src, checkErr.Rule, checker.RuleUndefinedName)
			}
		})
	}
}

func intParamHost() checker.Host {
	return checker.Host{Sigs: map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "n", Type: checker.ValInt, Required: true}}},
	}}
}

func strParamHost() checker.Host {
	return checker.Host{Sigs: map[string]checker.Sig{
		"f": {Params: []checker.Param{{Name: "s", Type: checker.ValStr, Required: true}}},
	}}
}

// T17 R3 triangulate: range shape in prevuelo; for-var element types
// flow into host-signature checks.
func TestSurfaceRangeShape(t *testing.T) {
	if err := checker.Check(mustParse(t, "{ range(3) }"), checker.Host{}); err != nil {
		t.Fatalf("Check(range(3)) = %v, want nil", err)
	}
	for _, tc := range []struct{ name, src, rule string }{
		{"arity zero", "{ range() }", checker.RuleArityMismatch},
		{"arity four", "{ range(1, 2, 3, 4) }", checker.RuleArityMismatch},
		{"str arg", `{ range("a") }`, checker.RuleTypeError},
		{"step zero is runtime-owned", "{ range(1, 5, 0) }", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checker.Check(mustParse(t, tc.src), checker.Host{})
			if tc.rule == "" {
				if err != nil {
					t.Fatalf("Check(%q) = %v, want nil (step-zero refused at eval)", tc.src, err)
				}
				return
			}
			checkErr, ok := err.(*checker.Error)
			if !ok {
				t.Fatalf("Check(%q) err type = %T, want *checker.Error", tc.src, err)
			}
			if checkErr.Rule != tc.rule {
				t.Fatalf("Check(%q) rule = %q, want %q", tc.src, checkErr.Rule, tc.rule)
			}
		})
	}
}

func TestSurfaceForVarTypesFlowToSigs(t *testing.T) {
	// Dict keys are str; int ranges are int; lists infer uniform type.
	for _, tc := range []struct {
		name string
		src  string
		host checker.Host
		rule string
	}{
		{"dict key to str", `{ for k in {"a": 1} { f(k) } }`, strParamHost(), ""},
		{"dict key to int refuses", `{ for k in {"a": 1} { f(k) } }`, intParamHost(), checker.RuleTypeError},
		{"int range to int", `{ for x in 3 { f(x) } }`, intParamHost(), ""},
		{"int range to str refuses", `{ for x in 3 { f(x) } }`, strParamHost(), checker.RuleTypeError},
		{"str list to str", `{ for x in ["a"] { f(x) } }`, strParamHost(), ""},
		{"str list to int refuses", `{ for x in ["a"] { f(x) } }`, intParamHost(), checker.RuleTypeError},
		{"mixed list skips", `{ for x in [1, "a"] { f(x) } }`, intParamHost(), ""},
		{"range call to int", `{ for x in range(3) { f(x) } }`, intParamHost(), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checker.Check(mustParse(t, tc.src), tc.host)
			if tc.rule == "" {
				if err != nil {
					t.Fatalf("Check(%q) = %v, want nil", tc.src, err)
				}
				return
			}
			checkErr, ok := err.(*checker.Error)
			if !ok {
				t.Fatalf("Check(%q) err type = %T, want *checker.Error", tc.src, err)
			}
			if checkErr.Rule != tc.rule {
				t.Fatalf("Check(%q) rule = %q, want %q", tc.src, checkErr.Rule, tc.rule)
			}
		})
	}
}

// T17 R4 triangulate: comprehension bindings never leak, shadow like
// nested `for`, and resolve in clause order.
func TestSurfaceCompScoping(t *testing.T) {
	for _, src := range []string{
		`{ [x + 1 for x in [1, 2]] }`,
		`{ [x for x in range(5) if x] }`,
		`{ [y for x in [[1]] for y in x] }`,
		`{ {k: 1 for k in ["a"]} }`,
		`{ [z for y in [[1]] for z in y if z] }`,
	} {
		t.Run(src, func(t *testing.T) {
			if err := checker.Check(mustParse(t, src), checker.Host{}); err != nil {
				t.Fatalf("Check(%q) = %v, want nil", src, err)
			}
		})
	}
	for _, tc := range []struct{ name, src, rule string }{
		{"leak is undefined", `{ [x for x in [1]] x }`, checker.RuleUndefinedName},
		{"leak dict var", `{ {k: 1 for k in ["a"]} k }`, checker.RuleUndefinedName},
		{"self iter", `{ [x for x in x] }`, checker.RuleUndefinedName},
		{"shadow outer for", `{ for x in 2 { [x for x in [1]] } }`, checker.RuleOutOfScope},
		{"later clause sees earlier", `{ [y for x in y for y in x] }`, checker.RuleUndefinedName},
		{"if sees clause var", `{ [1 for x in [1] if x] }`, ""},
		{"if before binding", `{ [1 for x in [1] if y] }`, checker.RuleUndefinedName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checker.Check(mustParse(t, tc.src), checker.Host{})
			if tc.rule == "" {
				if err != nil {
					t.Fatalf("Check(%q) = %v, want nil", tc.src, err)
				}
				return
			}
			checkErr, ok := err.(*checker.Error)
			if !ok {
				t.Fatalf("Check(%q) err type = %T, want *checker.Error", tc.src, err)
			}
			if checkErr.Rule != tc.rule {
				t.Fatalf("Check(%q) rule = %q, want %q", tc.src, checkErr.Rule, tc.rule)
			}
		})
	}
}

// T17 R5 triangulate: def calls check shape (positionals, defaults,
// kwargs) in prevuelo; closures and recursion resolve.
func TestSurfaceDefCalls(t *testing.T) {
	for _, src := range []string{
		`{ def f(a) { a } f(1) }`,
		`{ def f(a, b) { a } f(1, 2) }`,
		`{ def f(a, b=2) { a } f(1) }`,
		`{ def f(a, b=2) { b } f(1, 3) }`,
		`{ def f(a, b=2) { b } f(1, b=3) }`,
		`{ def f(a, b=2) { a } f(b=3, a=1) }`,
		`{ def f(n) { if n <= 1 { 1 } else { n * f(n - 1) } } f(3) }`,
		`{ def outer() { x = 10 def inner() { x } inner() } outer() }`,
		`{ def f() { } f() }`,
		"f = 1\ndef f(a) { a }\nf(2)",
	} {
		t.Run(src, func(t *testing.T) {
			if err := checker.Check(mustParse(t, src), checker.Host{}); err != nil {
				t.Fatalf("Check(%q) = %v, want nil", src, err)
			}
		})
	}
	for _, tc := range []struct{ name, src, rule string }{
		{"too many positional", `{ def f(a) { a } f(1, 2) }`, checker.RuleArityMismatch},
		{"missing required", `{ def f(a, b) { a } f(1) }`, checker.RuleArityMismatch},
		{"missing required with kwarg", `{ def f(a, b) { a } f(a=1) }`, checker.RuleArityMismatch},
		{"unknown kwarg", `{ def f(a) { a } f(a=1, z=2) }`, checker.RuleTypeError},
		{"duplicate kwarg", `{ def f(a) { a } f(1, a=2) }`, checker.RuleTypeError},
		{"duplicate kwarg twice", `{ def f(a, b) { a } f(a=1, a=2) }`, checker.RuleTypeError},
		{"call unknown open host passes", `{ f(1) }`, ""},
		{"call var", `{ x = 1 x() }`, checker.RuleTypeError},
		{"call loop var", `{ for x in 2 { x() } }`, checker.RuleTypeError},
		{"kwarg on len", `{ len(x=[1]) }`, checker.RuleTypeError},
		{"kwarg on print", `{ print(x=1) }`, checker.RuleTypeError},
		{"kwarg on range", `{ range(stop=3) }`, checker.RuleTypeError},
		{"forward ref open host passes", `{ f() def f() { 1 } }`, ""},
		{"default sees enclosing", `{ y = 1 def f(a=y) { a } f() }`, ""},
		{"default own param invisible", `{ def f(a=y, y=1) { a } f() }`, checker.RuleUndefinedName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checker.Check(mustParse(t, tc.src), checker.Host{})
			if tc.rule == "" {
				if err != nil {
					t.Fatalf("Check(%q) = %v, want nil", tc.src, err)
				}
				return
			}
			checkErr, ok := err.(*checker.Error)
			if !ok {
				t.Fatalf("Check(%q) err type = %T, want *checker.Error", tc.src, err)
			}
			if checkErr.Rule != tc.rule {
				t.Fatalf("Check(%q) rule = %q, want %q", tc.src, checkErr.Rule, tc.rule)
			}
		})
	}
}

func TestSurfaceDefWithHostSig(t *testing.T) {
	host := checker.Host{
		Allow: allowAll,
		Sigs: map[string]checker.Sig{
			"execute": {Params: []checker.Param{
				{Name: "tool", Type: checker.ValStr, Required: true},
				{Name: "input", Type: checker.ValDict, Required: true},
			}},
		},
	}
	okSrc := `{ def run(tool, input) { execute(tool, input) } run("search.posts", {"query": "x"}) }`
	if err := checker.Check(mustParse(t, okSrc), host); err != nil {
		t.Fatalf("Check execute-shape = %v, want nil", err)
	}
	// T17: unknown names stay allow-gated even when defined later —
	// sequential Starlark order: a call before its `def` resolves
	// through the host gate, never the later definition.
	open := `{ f() def f() { 1 } }`
	if err := checker.Check(mustParse(t, open), checker.Host{Allow: allowAll}); err != nil {
		t.Fatalf("Check(%q) = %v, want nil (host gate owns unknown names)", open, err)
	}
	bad := `{ execute("search.posts") }`
	err := checker.Check(mustParse(t, bad), host)
	checkErr, ok := err.(*checker.Error)
	if !ok {
		t.Fatalf("Check(%q) err type = %T, want *checker.Error", bad, err)
	}
	if checkErr.Rule != checker.RuleArityMismatch {
		t.Fatalf("Check(%q) rule = %q, want %q", bad, checkErr.Rule, checker.RuleArityMismatch)
	}
}

// JD-A-003 RED: defaults evaluate in the defining scope at definition
// time, before the new name binds (mirroring evalDef) — so a default
// that calls the function being defined resolves through the host
// gate, exactly like eval sees it. Prevuelo and eval coincide by
// construction; recursion in the body still resolves.
func TestSurfaceDefSelfDefaultSeesDefiningScope(t *testing.T) {
	// Self-call with a shape no def signature could take: prevuelo
	// must see the host gate (like eval), not the new signature.
	self := `{ def f(a=f(1, 2)) { a } }`
	if err := checker.Check(mustParse(t, self), checker.Host{Allow: allowAll}); err != nil {
		t.Fatalf("Check(%q) = %v, want nil (default sees defining scope, not the new sig)", self, err)
	}
	// A default calling an EARLIER def still checks against that sig.
	earlier := `{ def g(a) { a } def f(b=g()) { b } }`
	checkErr := mustCheckError(t, earlier, allowAll)
	if checkErr.Rule != checker.RuleArityMismatch {
		t.Fatalf("Check(%q) rule = %q, want %q", earlier, checkErr.Rule, checker.RuleArityMismatch)
	}
	// A denied callee refuses typed in prevuelo, mirroring eval.
	denied := `{ def f(a=f(1)) { a } }`
	deniedErr := mustCheckError(t, denied, denyAll)
	if deniedErr.Rule != checker.RuleUnboundCallable {
		t.Fatalf("Check(%q) rule = %q, want %q", denied, deniedErr.Rule, checker.RuleUnboundCallable)
	}
}
