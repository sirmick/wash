package extract

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sirmick/wash/codeindex/model"
)

func TestJSShadowingReview(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			for _, tc := range []struct {
				name, source string
				targetCalls  int
			}{
				{"let-of", `for(let target of xs){target()} target()`, 1},
				{"const-in", `for(const target in xs){target()} target()`, 1},
				{"let-destructure", `for(let {x:target} of xs){target()} target()`, 1},
				{"const-array", `for(const [target] of xs){target()} target()`, 1},
				{"var-hoist", `function f(){target();for(var target of xs){target()}target()} target()`, 1},
				{"var-destructure", `function f(){for(var {target} of xs){target()}target()} target()`, 1},
				{"write-of", `for(target of xs){target()} target()`, 0},
				{"write-in", `for(target in xs){target()} target()`, 0},
				{"write-destructure", `for({x:target} of xs){target()} target()`, 0},
				{"write-array", `for([target] of xs){target()} target()`, 0},
				{"class-expression", `const C=class target {method(){target()}};target()`, 1},
				{"class-nested", `const C=class target {method(){function f(){target()}}};target()`, 1},
				{"escaped-parameter", `function f(targ\u0065t){target()} target()`, 1},
				{"escaped-codepoint", `function f(targ\u{65}t){target()} target()`, 1},
				{"escaped-local", `function f(){const targ\u0065t=other;target()} target()`, 1},
				{"escaped-import", `import {x as targ\u0065t} from './dep.js'; target()`, 0},
				{"escaped-loop", `for(let targ\u0065t of xs){target()} target()`, 1},
				{"escaped-write", `targ\u0065t=other; target()`, 0},
				{"escaped-class", `const C=class targ\u0065t {method(){target()}};target()`, 1},
				{"unrelated-loop", `for(let other of xs){target()} target()`, 2},
				{"unrelated-class", `const C=class Other {method(){target()}};target()`, 2},
				{"escaped-unrelated", `function f(oth\u0065r){target()} target()`, 2},
				{"escaped-call", `targ\u0065t()`, 1},
				{"complex-callee", `(/\d/.test)(value); target()`, 1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					source := "function target(){} function neighbor(){} neighbor();" + tc.source
					f := fixture(t, "a."+ext, source)
					if len(f.Diagnostics) != 0 {
						t.Fatalf("unexpected diagnostics: %+v", f.Diagnostics)
					}
					dep := fixture(t, "dep.js", "export const x=1")
					resolve := func(files []model.FileFacts) model.ResolutionResult {
						r, err := NewResolver().Resolve(context.Background(), files)
						if err != nil {
							t.Fatal(err)
						}
						return r
					}
					r := resolve([]model.FileFacts{f, dep})
					wanted := map[string]int{"target": tc.targetCalls, "neighbor": 1}
					got := map[string]int{}
					defs := map[model.ID]string{}
					for _, d := range f.Definitions {
						defs[d.ID] = d.Name
					}
					for _, e := range r.Edges {
						if e.Kind == model.Calls {
							if e.State == model.Confirmed {
								t.Fatal("confirmed call")
							}
							if e.State == model.Candidate {
								got[defs[e.To]]++
							}
						}
					}
					for name, n := range wanted {
						if got[name] != n {
							t.Fatalf("%s candidates=%d want=%d", name, got[name], n)
						}
					}
					canonical := func(v any) string {
						b, err := json.Marshal(v)
						if err != nil {
							t.Fatal(err)
						}
						return string(b)
					}
					if canonical(r) != canonical(resolve([]model.FileFacts{dep, f})) {
						t.Fatal("order changed results")
					}
					fresh := fixture(t, "a."+ext, source)
					if canonical(r) != canonical(resolve([]model.FileFacts{fresh, dep})) {
						t.Fatal("clean/reused recomputation differs")
					}
				})
			}
		})
	}
}

func TestJSIdentifierUncertainty(t *testing.T) {
	for _, raw := range []string{`bad\x65`, `bad\uD800`, `bad\u{110000}`, `bad\u{}`, `bad\u00`} {
		if _, ok := jsIdentifier(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}
