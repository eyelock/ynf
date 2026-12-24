package policy

import (
	"fmt"
	"sync"

	"cel.dev/cel-go/cel"
)

var (
	celOnce sync.Once
	celEnv  *cel.Env
	celErr  error
	progs   sync.Map // expression -> cel.Program
)

// Guard evaluates a CEL guard over structured facts and the item. Free text is never in facts
// (ADR-006), so a ticket body cannot steer a guard.
func Guard(expr string, facts, item map[string]any) (bool, error) {
	if expr == "" {
		return true, nil
	}
	prg, err := compileGuard(expr)
	if err != nil {
		return false, err
	}
	out, _, err := prg.Eval(map[string]any{"facts": facts, "item": item})
	if err != nil {
		return false, fmt.Errorf("guard %q: %w", expr, err)
	}
	b, ok := out.Value().(bool)
	if !ok {
		return false, fmt.Errorf("guard %q returned %v, want bool", expr, out.Value())
	}
	return b, nil
}

// compileGuard is the program of a guard: the one compile step of a decision and of the check of a
// lanes file, so what one accepts the other does.
func compileGuard(expr string) (cel.Program, error) {
	if p, ok := progs.Load(expr); ok {
		return p.(cel.Program), nil
	}
	celOnce.Do(func() {
		celEnv, celErr = cel.NewEnv(
			cel.Variable("facts", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("item", cel.MapType(cel.StringType, cel.DynType)),
		)
	})
	if celErr != nil {
		return nil, celErr
	}
	ast, iss := celEnv.Compile(expr)
	if iss.Err() != nil {
		return nil, fmt.Errorf("guard %q: %w", expr, iss.Err())
	}
	if ast.OutputType() != cel.BoolType && ast.OutputType() != cel.DynType {
		return nil, fmt.Errorf("guard %q returns %s, want bool", expr, ast.OutputType())
	}
	prg, err := celEnv.Program(ast)
	if err != nil {
		return nil, fmt.Errorf("guard %q: %w", expr, err)
	}
	p, _ := progs.LoadOrStore(expr, prg)
	return p.(cel.Program), nil
}

// guardProblems is every lane's guard that does not compile, and the same as errors.
func (f *File) guardProblems() (problems []Problem, errs []error) {
	for _, name := range f.Names() {
		expr := f.Lanes[name].Guards.Eligible
		if expr == "" {
			continue
		}
		if _, err := compileGuard(expr); err != nil {
			errs = append(errs, fmt.Errorf("lane %s: guards.eligible: %w", name, err))
			problems = append(problems, Problem{Code: CodeBadGuard, Path: Pointer("lanes", name, "guards", "eligible"), Message: err.Error()})
		}
	}
	return problems, errs
}
