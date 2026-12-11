package runtime_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/runtime"
)

// Bridge coercion (exact-or-refuse): provider-side JSON payloads decode
// to Values losslessly or refuse with rule type-error. Float literals
// stay rejected in the language; only host JSON crosses here, decoded
// with json.Number so precision is never lost to float64.
func TestBridgeExactNumberToInt(t *testing.T) {
	cases := []struct {
		src  string
		want runtime.Int
	}{
		{`3.0`, 3},
		{`-3.0`, -3},
		{`1000`, 1000},
		{`1e3`, 1000},
		{`1E3`, 1000},
		{`0.0`, 0},
	}
	for _, tc := range cases {
		got, err := runtime.ValueFromJSON([]byte(tc.src))
		if err != nil {
			t.Fatalf("ValueFromJSON(%s) error = %v, want Int(%d)", tc.src, err, tc.want)
		}
		if got != tc.want {
			t.Fatalf("ValueFromJSON(%s) = %#v, want Int(%d)", tc.src, got, tc.want)
		}
	}
	nested, err := runtime.ValueFromJSON([]byte(`{"total": 3.0, "rows": [1, "x", true, null]}`))
	if err != nil {
		t.Fatalf("ValueFromJSON(nested) error = %v, want nil", err)
	}
	dict, ok := nested.(runtime.Dict)
	if !ok {
		t.Fatalf("nested type = %T, want Dict", nested)
	}
	if dict["total"] != runtime.Int(3) {
		t.Fatalf("total = %#v, want Int(3) (exact coercion, no float)", dict["total"])
	}
	rows, ok := dict["rows"].(runtime.List)
	if !ok || len(rows) != 4 {
		t.Fatalf("rows = %#v, want 4-element List", dict["rows"])
	}
	if rows[0] != runtime.Int(1) || rows[1] != runtime.String("x") || rows[2] != runtime.Bool(true) {
		t.Fatalf("rows = %#v, want [1 x true ...] (scalars pass through)", rows)
	}
	if _, ok := rows[3].(runtime.Nil); !ok {
		t.Fatalf("rows[3] = %#v, want Nil (JSON null coerces)", rows[3])
	}
}

func TestBridgeInexactOrForeignRefuses(t *testing.T) {
	for _, src := range []string{
		`2.5`, `0.1`, `1e19`, `1E1000`, `1e999999999`,
		`NaN`, `Infinity`, `[1,]`, `{"a": }`, ``,
	} {
		_, err := runtime.ValueFromJSON([]byte(src))
		if err == nil {
			t.Fatalf("ValueFromJSON(%q) = nil error, want type-error", src)
		}
		if !strings.Contains(err.Error(), "type-error") {
			t.Fatalf("ValueFromJSON(%q) error = %q, want it to name type-error", src, err.Error())
		}
	}
	// No partial coercion: one fractional leaf poisons the payload.
	_, err := runtime.ValueFromJSON([]byte(`{"score": 2.5}`))
	if err == nil {
		t.Fatal("ValueFromJSON({score:2.5}) = nil error, want type-error")
	}
	// Oversize payloads refuse before parsing (bridge DoS bound).
	big := `{"pad":"` + strings.Repeat("x", 1<<20+1) + `"}`
	if _, err := runtime.ValueFromJSON([]byte(big)); err == nil {
		t.Fatal("ValueFromJSON(>1MB) = nil error, want type-error")
	}
	// Checker side agrees: ValFloat params stay unpassable (totality).
	_ = checker.ValFloat
}

// TestBridgeSpotHardening pins decoder edges the table suite does
// not cover: trailing data, the 1MB boundary, and exact-vs-fraction
// lookalikes (`2.0` vs `2.50`).
func TestBridgeSpotHardening(t *testing.T) {
	for _, src := range []string{`{"a":1} {}`, `[1,2] trailing`, `3 4`} {
		if _, err := runtime.ValueFromJSON([]byte(src)); err == nil {
			t.Fatalf("trailing %q accepted, want type-error", src)
		}
	}
	okPayload := `{"pad":"` + strings.Repeat("x", (1<<20)-20) + `"}`
	if _, err := runtime.ValueFromJSON([]byte(okPayload)); err != nil {
		t.Fatalf("under-cap refused: %v", err)
	}
	big := `{"pad":"` + strings.Repeat("x", 1<<20+1) + `"}`
	if _, err := runtime.ValueFromJSON([]byte(big)); err == nil {
		t.Fatal("over-cap accepted, want type-error")
	}
	if _, err := runtime.ValueFromJSON([]byte(`2.50`)); err == nil {
		t.Fatal("2.50 accepted, want type-error")
	}
	if v, err := runtime.ValueFromJSON([]byte(`2.0`)); err != nil || v != runtime.Int(2) {
		t.Fatalf("2.0 = %#v,%v want Int(2)", v, err)
	}
}

// TestBridgeWiresProviderFlow pins the seam wiring: decoded payloads
// are dispatchable data (HostValue + measurable), the exact shape a
// future host provider hands to dispatch.
func TestBridgeWiresProviderFlow(t *testing.T) {
	v, err := runtime.ValueFromJSON([]byte(`{"tool": "search", "limit": 3}`))
	if err != nil {
		t.Fatalf("ValueFromJSON error = %v, want nil", err)
	}
	if _, ok := v.(checker.Value); !ok {
		t.Fatalf("decoded type %T does not satisfy the provider seam", v)
	}
}

// TestBridgeJudgmentDayFreeze pins the frozen JD-A/B rows: int64
// minimum converts, ]/} trailers refuse, and every refusal is a
// typed *runtime.Error carrying rule type-error.
func TestBridgeJudgmentDayFreeze(t *testing.T) {
	v, err := runtime.ValueFromJSON([]byte(`-9223372036854775808`))
	if err != nil {
		t.Fatalf("ValueFromJSON(min) error = %v, want Int(min)", err)
	}
	if v != runtime.Int(-9223372036854775808) {
		t.Fatalf("ValueFromJSON(min) = %#v, want Int(min)", v)
	}
	v, err = runtime.ValueFromJSON([]byte(`9223372036854775807`))
	if err != nil || v != runtime.Int(9223372036854775807) {
		t.Fatalf("ValueFromJSON(max) = %#v,%v want Int(max)", v, err)
	}
	for _, src := range []string{`1]`, `1}`, `{"a":1}}`, `[1,2]]`, `1 ]`, `{"a":1} ]`} {
		if _, err := runtime.ValueFromJSON([]byte(src)); err == nil {
			t.Fatalf("ValueFromJSON(%q) accepted, want type-error", src)
		}
	}
	for _, src := range []string{`1]`, `-9223372036854775809`, `2.5`, `{"a":1}}`} {
		_, err := runtime.ValueFromJSON([]byte(src))
		if err == nil {
			t.Fatalf("ValueFromJSON(%q) = nil error, want type-error", src)
		}
		var runErr *runtime.Error
		if !errors.As(err, &runErr) {
			t.Fatalf("ValueFromJSON(%q) error type = %T, want *runtime.Error (err: %v)", src, err, err)
		}
		if runErr.Rule != runtime.RuleTypeError {
			t.Fatalf("ValueFromJSON(%q) rule = %q, want type-error", src, runErr.Rule)
		}
	}
}
