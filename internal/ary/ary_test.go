package ary_test

import (
	"testing"

	"github.com/Seinra/ariadne/internal/ary"
)

func TestLangVersionPinned(t *testing.T) {
	if ary.LangVersion == "" {
		t.Fatal("LangVersion must never be empty: every Trace stamps it (S8)")
	}
	if ary.LangVersion != "0.1.0" {
		t.Fatalf("LangVersion = %q, want %q (MVP pin)", ary.LangVersion, "0.1.0")
	}
}
