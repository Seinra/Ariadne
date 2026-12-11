package runtime

import (
	"testing"

	"github.com/Seinra/ariadne/internal/lexer"
)

// fakeValue is a Value no program can build: the language only
// constructs Int/String/Bool/Nil/List/Dict. It pins the fail-closed
// default of renderValue — a future kind that reaches the default
// must error instead of silently rendering.
type fakeValue struct{}

func (fakeValue) valueNode() {}

func (fakeValue) HostValue() {}

// HostValue keeps fakeValue a valid seam value: the totality pin
// needs it to satisfy Value while staying unrenderable (the switch
// in renderValue matches concrete kinds, never the interface).

// TestRenderValueCoversAllKinds guards the render contract the
// examples and the trace depend on: every buildable kind renders,
// and anything else is a typed error (never "unknown" text).
func TestRenderValueCoversAllKinds(t *testing.T) {
	span := lexer.Span{Start: 0, End: 1}
	cases := []struct {
		name string
		val  Value
		want string
	}{
		{"int", Int(7), "7"},
		{"bool-true", Bool(true), "true"},
		{"bool-false", Bool(false), "false"},
		{"nil", Nil{}, "nil"},
		{"string", String("a\nb"), "a\nb"},
		{"list", List{Int(1), String("x")}, "[1 x]"},
		{"dict", Dict{"b": Int(2), "a": Int(1)}, `{"a": 1, "b": 2}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := renderValue(tc.val, lexer.NewLineTable(""), span)
			if err != nil {
				t.Fatalf("renderValue(%#v) unexpected error: %v", tc.val, err)
			}
			if got != tc.want {
				t.Fatalf("renderValue(%#v) = %q, want %q", tc.val, got, tc.want)
			}
		})
	}
}

// TestRenderValueUnknownFailsClosed pins the fail-closed default:
// an unhandled kind is a typed type-error, never silent text.
func TestRenderValueUnknownFailsClosed(t *testing.T) {
	span := lexer.Span{Start: 3, End: 4}
	_, err := renderValue(fakeValue{}, lexer.NewLineTable(""), span)
	if err == nil {
		t.Fatalf("renderValue(fake) expected type-error, got nil error")
	}
	if ruleOfArity(err) != "type-error" {
		t.Fatalf("rule = %q, want type-error", ruleOfArity(err))
	}
}

// ruleOfArity reads the S4 rule of a render refusal without importing
// the test-only helpers (internal package: direct errors.As).
func ruleOfArity(err error) string {
	if re, ok := err.(*Error); ok {
		return re.Rule
	}
	return ""
}
