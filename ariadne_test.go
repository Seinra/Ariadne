package ariadne_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	ariadne "github.com/Seinra/ariadne"
)

func openHost() ariadne.Host {
	return ariadne.Host{Allow: func(string) bool { return true }}
}

func ampleBudget() ariadne.Budget {
	return ariadne.Budget{Steps: 10000, Mem: 1 << 20, Out: 1 << 20}
}

func TestFacadeLangVersion(t *testing.T) {
	if ariadne.LangVersion != "0.1.0" {
		t.Fatalf("LangVersion = %q, want %q", ariadne.LangVersion, "0.1.0")
	}
}

func TestFacadeParseRunHello(t *testing.T) {
	const src = `{ "hi" }`
	prog, err := ariadne.Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	res, tr, err := ariadne.Run(context.Background(), src, prog, openHost(), ampleBudget())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Output != "hi" || res.Truncated {
		t.Fatalf("Result = %+v, want Output %q Truncated false", res, "hi")
	}
	_ = tr
}

func TestFacadeValueFromJSON(t *testing.T) {
	cases := []struct {
		name  string
		json  string
		want  ariadne.Value
		wantT string
	}{
		{name: "int", json: `42`, want: ariadne.Int(42)},
		{name: "string", json: `"a"`, want: ariadne.String("a")},
		{name: "bool", json: `true`, want: ariadne.Bool(true)},
		{name: "nil", json: `null`, want: ariadne.Nil{}},
		{name: "list", json: `[1, 2]`, want: ariadne.List{ariadne.Int(1), ariadne.Int(2)}},
		{name: "dict", json: `{"k": 1}`, want: ariadne.Dict{"k": ariadne.Int(1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ariadne.ValueFromJSON([]byte(tc.json))
			if err != nil {
				t.Fatalf("ValueFromJSON(%s): %v", tc.json, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ValueFromJSON(%s) = %#v, want %#v", tc.json, got, tc.want)
			}
		})
	}
}

func TestFacadeWeaveSigs(t *testing.T) {
	sigs := ariadne.WeaveSigs()
	if len(sigs) != 4 {
		t.Fatalf("len(WeaveSigs()) = %d, want 4", len(sigs))
	}
	for _, name := range []string{"domains", "manifest", "schema", "execute"} {
		if _, ok := sigs[name]; !ok {
			t.Fatalf("WeaveSigs() missing %q", name)
		}
	}
}

func runSrc(t *testing.T, src string, host ariadne.Host, limit ariadne.Budget) error {
	t.Helper()
	prog, err := ariadne.Parse(src)
	if err != nil {
		return err
	}
	_, _, err = ariadne.Run(context.Background(), src, prog, host, limit)
	return err
}

func TestFacadeErrorsAs(t *testing.T) {
	t.Run("lexer", func(t *testing.T) {
		_, err := ariadne.Parse("if $")
		var target *ariadne.LexerError
		if !errors.As(err, &target) {
			t.Fatalf("Parse lexer fault: errors.As(%v) = false", err)
		}
	})
	t.Run("parser", func(t *testing.T) {
		_, err := ariadne.Parse("for x in xs { f(x) }")
		var target *ariadne.ParserError
		if !errors.As(err, &target) {
			t.Fatalf("Parse syntax fault: errors.As(%v) = false", err)
		}
	})
	t.Run("checker", func(t *testing.T) {
		err := runSrc(t, "{ y }", openHost(), ampleBudget())
		var target *ariadne.CheckerError
		if !errors.As(err, &target) {
			t.Fatalf("Run checker fault: errors.As(%v) = false", err)
		}
		if target.Rule != "undefined-name" {
			t.Fatalf("CheckerError.Rule = %q, want undefined-name", target.Rule)
		}
	})
	t.Run("runtime", func(t *testing.T) {
		err := runSrc(t, "1 / 0", openHost(), ampleBudget())
		var target *ariadne.RuntimeError
		if !errors.As(err, &target) {
			t.Fatalf("Run eval fault: errors.As(%v) = false", err)
		}
		if target.Rule != "division-by-zero" {
			t.Fatalf("RuntimeError.Rule = %q, want division-by-zero", target.Rule)
		}
	})
	t.Run("budget", func(t *testing.T) {
		err := runSrc(t, "1 + 1", openHost(), ariadne.Budget{Steps: 3, Mem: 1 << 20, Out: 1 << 20})
		var target *ariadne.BudgetError
		if !errors.As(err, &target) {
			t.Fatalf("Run quota fault: errors.As(%v) = false", err)
		}
		if target.Rule != "steps-exceeded" {
			t.Fatalf("BudgetError.Rule = %q, want steps-exceeded", target.Rule)
		}
	})
}
