package main

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Inert scanner inputs. The fixture never invokes a language interpreter.
func qualitySources(h *Host, repo string) error {
	if err := writeJSON(h, repo, "src/lib.rs", `/* nested /* if false { } */ still comment */
pub fn dispatch(code: u32) -> &'static str {
    match code { 1 => "one", 2 => "two", 3 => "three", _ => "other" }
}
pub fn longest<'a, 'b>(x: &'a str, y: &'b str) -> &'a str {
    if x.len() > y.len() { x } else { y }
}
`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/order.ts", `export function cost(o: Order): number {
  if (o.paid) {
    if (o.inStock) {
      if (o.express) { return 20; } else { return 5; }
    } else { return 0; }
  } else { return 0; }
}
export const activeNames = (users: User[]) => {
  return users.filter(u => u.active).map(u => u.name);
};
`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/filter.js", `export function normalize(x) { return clean(x); }
export function find(items, enabled) {
  // if (x) { return fake(); }
  for (const item of items) {
    if (enabled && item.ready || item.force) return normalize(item);
  }
  return null;
}
`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/service.py", `class Service:
    async def fetch(self, key, fallback=None):
        """if this is a string: return fake()"""
        if key and key.isalpha():
            return await lookup(key)
        elif fallback is not None:
            return fallback
        raise ValueError(key)

def positive(items):
    return [x for x in items if x > 0]
`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/store.go", `func (s *Store) Check(a bool, b bool) int {
  if a { return 1 }
  if b { return 2 }
  return 0
}
`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/abs.c", "int abs_value(int n) {\n    return n < 0 ? -n : n;\n}\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/order.spec.ts", "function testOrder() { return cost({}); }\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "tests/demo.rs", "fn test_demo() { assert_eq!(dispatch(2), \"two\"); }\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/test_service.py", `from service import positive

def test_positive():
    assert positive([-1, 0, 3]) == [3]
`); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "node_modules/pkg/index.js", "function vendorOnly() {}\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/app.min.js", "function bundledOnly() {}\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "target/built.rs", "fn generated_only() {}\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "src/notes.txt", "function thisIsNotCode() {}\n"); err != nil {
		return err
	}
	return nil
}

func scanCases(h *Host, c *Quality, label string) error {
	if label == "languages" {
		report, err := qualityScan(h, c, []string{"--json"}, 0, false)
		if err != nil {
			return err
		}
		v, err := field(report, "overview")
		if err != nil {
			return err
		}
		if err := count(v, "files", 6); err != nil {
			return err
		}
		v2, err := field(report, "overview")
		if err != nil {
			return err
		}
		if err := count(v2, "test_files", 3); err != nil {
			return err
		}
		v3, err := field(report, "overview")
		if err != nil {
			return err
		}
		if err := count(v3, "functions", 10); err != nil {
			return err
		}
		v4, err := field(report, "functions")
		if err != nil {
			return err
		}
		functions, err := arrayOf(v4)
		if err != nil {
			return err
		}
		var cost jsonx.Value = jsonx.Value{}
		var active jsonx.Value = jsonx.Value{}
		var dispatch jsonx.Value = jsonx.Value{}
		var longest jsonx.Value = jsonx.Value{}
		var normalize jsonx.Value = jsonx.Value{}
		service := false
		for i := range len(functions) {
			var fnc jsonx.Value = functions[i]
			v5, err := field(fnc, "name")
			if err != nil {
				return err
			}
			name := rt.Or(v5.AsString(), "")
			if name == "cost" {
				cost = fnc
			}
			if name == "activeNames" {
				active = fnc
			}
			if name == "dispatch" {
				dispatch = fnc
			}
			if name == "longest" {
				longest = fnc
			}
			if name == "normalize" {
				normalize = fnc
			}
			v6, err := field(fnc, "file")
			if err != nil {
				return err
			}
			if rt.Or(v6.AsString(), "") == "src/service.py" {
				v7, err := field(fnc, "cognitive")
				if err != nil {
					return err
				}
				if rt.Or(v7.AsInt64(), 0) > 0 {
					service = true
				}
			}
		}
		if err := count(cost, "cognitive", 9); err != nil {
			return err
		}
		if err := count(cost, "nesting", 3); err != nil {
			return err
		}
		if err := count(active, "cognitive", 0); err != nil {
			return err
		}
		if err := count(dispatch, "cyclomatic", 4); err != nil {
			return err
		}
		if err := count(longest, "params", 2); err != nil {
			return err
		}
		v5, err := field(normalize, "trivial_wrapper")
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v5.AsBool(), new(true)), "normalize is not trivial"); err != nil {
			return err
		}
		if err := require(service, "Python service was not scanned"); err != nil {
			return err
		}
		all, err := qualityScan(h, c, []string{"--include-tests", "--json"}, 0, false)
		if err != nil {
			return err
		}
		v6, err := field(all, "overview")
		if err != nil {
			return err
		}
		if err := count(v6, "test_files", 0); err != nil {
			return err
		}
		v7, err := field(all, "overview")
		if err != nil {
			return err
		}
		if err := count(v7, "files", 9); err != nil {
			return err
		}
		v8, err := field(all, "overview")
		if err != nil {
			return err
		}
		if err := count(v8, "functions", 13); err != nil {
			return err
		}
		alias, err := qualityScan(h, c, []string{"--json"}, 0, true)
		if err != nil {
			return err
		}
		if err := require(equivalent(alias, report), "codequality alias differs"); err != nil {
			return err
		}
	} else if label == "selection" {
		pair, err := qualityScan(h, c, []string{"--json", "src/lib.rs", "src/order.ts", "src/lib.rs"}, 0, false)
		if err != nil {
			return err
		}
		v, err := field(pair, "overview")
		if err != nil {
			return err
		}
		if err := count(v, "files", 2); err != nil {
			return err
		}
		v2, err := field(pair, "overview")
		if err != nil {
			return err
		}
		if err := count(v2, "functions", 4); err != nil {
			return err
		}
		only, err := qualityScan(h, c, []string{"--json", "tests"}, 0, false)
		if err != nil {
			return err
		}
		v3, err := field(only, "overview")
		if err != nil {
			return err
		}
		if err := count(v3, "test_files", 1); err != nil {
			return err
		}
		v4, err := field(only, "functions")
		if err != nil {
			return err
		}
		v5, err := arrayOf(v4)
		if err != nil {
			return err
		}
		if err := require(len(v5) == 0, "tests should have no functions"); err != nil {
			return err
		}
		empty, err := qualityScan(h, c, []string{"--json", "missing.py", "README.md"}, 0, false)
		if err != nil {
			return err
		}
		v6, err := field(empty, "files")
		if err != nil {
			return err
		}
		v7, err := arrayOf(v6)
		if err != nil {
			return err
		}
		if err := require(len(v7) == 0, "missing inputs were selected"); err != nil {
			return err
		}
		text, err := qualityScan(h, c, []string{"--functions", "README.md"}, 0, false)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(text.AsString(), ""), "no functions found"), "empty function report missing"); err != nil {
			return err
		}
	} else if label == "text" {
		overview, err := qualityScan(h, c, []string{}, 0, false)
		if err != nil {
			return err
		}
		sections := rt.SplitN(rt.Or(overview.AsString(), ""), "Overview", 2)
		if err := require(len(sections) == 2 && strings.Contains(sections[1], "Complexity") && !strings.HasPrefix(sections[1], "Complexity"), "overview text missing"); err != nil {
			return err
		}
		files, err := qualityScan(h, c, []string{"--files", "--top=2"}, 0, false)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(files.AsString(), ""), "2 of 6"), "file ranking missing"); err != nil {
			return err
		}
		all, err := qualityScan(h, c, []string{"--files", "--all", "--top", "1", "--include-tests"}, 0, false)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(all.AsString(), ""), "9 of 9"), "all file ranking missing"); err != nil {
			return err
		}
		metrics, err := qualityScan(h, c, []string{"--functions", "--metrics", " NPATH, cognitive,params,fan_out", "--top", "3"}, 0, false)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(metrics.AsString(), ""), "worst npath first (3 of 10)"), "metric ranking missing"); err != nil {
			return err
		}
		wrappers, err := qualityScan(h, c, []string{"--functions", "--all", "--metrics=lines,exits,nesting,cyclomatic"}, 0, false)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(wrappers.AsString(), ""), "[wrapper]"), "wrapper marker missing"); err != nil {
			return err
		}
		zero, err := qualityScan(h, c, []string{"--functions", "--top", "0"}, 0, false)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(zero.AsString(), ""), "0 of 10"), "zero ranking missing"); err != nil {
			return err
		}
	} else if label == "arguments" {
		v, err := qualityScan(h, c, []string{"--help"}, 0, false)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(v.AsString(), ""), "Usage:"), "help text missing"); err != nil {
			return err
		}
		cases := []rt.Tuple2[[]string, string]{rt.Tuple2[[]string, string]{A: []string{"--files", "--functions"}, B: "mutually exclusive"}, rt.Tuple2[[]string, string]{A: []string{"--metrics", "bad,cognitive,other"}, B: "unknown metric"}, rt.Tuple2[[]string, string]{A: []string{"--metrics"}, B: "metrics"}, rt.Tuple2[[]string, string]{A: []string{"--top", "-1"}, B: "invalid --top"}, rt.Tuple2[[]string, string]{A: []string{"--top"}, B: "top"}, rt.Tuple2[[]string, string]{A: []string{"--root", "absent"}, B: "root does not exist"}, rt.Tuple2[[]string, string]{A: []string{"--root"}, B: "root"}, rt.Tuple2[[]string, string]{A: []string{"--unknown"}, B: "unknown flag"}}
		for _, item := range cases {
			errValue, err := qualityScan(h, c, item.A, 2, false)
			if err != nil {
				return err
			}
			if err := require(strings.Contains(rt.Or(errValue.AsString(), ""), item.B), "missing argument error "+item.B); err != nil {
				return err
			}
		}
	}
	return nil
}
