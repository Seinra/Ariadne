package runtime_test

import (
	"context"
	"fmt"

	"github.com/Seinra/ariadne/internal/budget"
	"github.com/Seinra/ariadne/internal/checker"
	"github.com/Seinra/ariadne/internal/parser"
	"github.com/Seinra/ariadne/internal/runtime"
)

// Runnable SYNTAX.md examples: every Example below is executed by
// `go test` (CI), so the documented outputs cannot drift from the
// implementation. They pin the happy path only; boundaries and
// refusals live in the table tests.

func runSrc(src string, host checker.Host, limit budget.Budget) (runtime.Result, string, error) {
	prog, err := parser.Parse(src)
	if err != nil {
		return runtime.Result{}, "", err
	}
	res, tr, err := runtime.Run(context.Background(), src, prog, host, limit)
	if err != nil {
		return runtime.Result{}, "", err
	}
	return res, tr.Outcome, nil
}

// ExampleRun_helloWorld evaluates a lone string: no prints, so the
// emission is just the rendered final value.
func ExampleRun_helloWorld() {
	res, outcome, err := runSrc(`{ "hi" }`, checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Println(res.Output, res.Truncated, outcome)
	// Output: hi false ok
}

// ExampleRun_composeFilter composes builtins: len counts a list and
// print emits it. The emission joins prints with the rendered final
// value (here nil), with no separators.
func ExampleRun_composeFilter() {
	res, outcome, err := runSrc(`{ print(len([10, 20])) }`, checker.Host{Allow: allowAll},
		budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Println(res.Output, res.Truncated, outcome)
	// Output: 2nil false ok
}

// ExampleRun_budgetFailClosed spends a 3-step budget on a 4-step
// program: the run aborts with the typed rule and the trace carries
// the stopping outcome with the steps consumed so far.
func ExampleRun_budgetFailClosed() {
	_, _, err := runSrc("1 + 1", checker.Host{Allow: allowAll},
		budget.Budget{Steps: 3, Mem: ampleMem, Out: ampleOut})
	fmt.Println(err)
	// The 4th charge is the right operand at offset 4: Program(1) +
	// Binary(1) + left Int(1) spend the 3 steps.
	// Output: budget: steps exhausted (rule: steps-exceeded, limit: 3 steps) at line 1 column 5 (offset 4) (rule: steps-exceeded)
}

// ExampleRun_traceCite shows the receipt story: the same source
// under the same limit yields byte-identical trace IDs.
func ExampleRun_traceCite() {
	limit := budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut}
	prog, err := parser.Parse("1 + 1")
	if err != nil {
		fmt.Println("parse error:", err)
		return
	}
	_, first, err := runtime.Run(context.Background(), "1 + 1", prog, checker.Host{Allow: allowAll}, limit)
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	_, second, err := runtime.Run(context.Background(), "1 + 1", prog, checker.Host{Allow: allowAll}, limit)
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Println(first.ID() == second.ID(), first.Outcome)
	// Output: true ok
}

// ExampleRun_surfaceT17 composes the T17 surface: a `def` with a
// default, a filtered comprehension over `range()`, and a top-level
// global. The body value (last expr) is the return.
func ExampleRun_surfaceT17() {
	res, outcome, err := runSrc(`{ def total(xs, keep=1) { total = 0 for x in xs { if x % 2 == keep { total = total + x } } total } total([y for y in range(6)]) }`,
		checker.Host{Allow: allowAll}, budget.Budget{Steps: ampleSteps, Mem: ampleMem, Out: ampleOut})
	if err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Println(res.Output, res.Truncated, outcome)
	// Output: 9 false ok
}
