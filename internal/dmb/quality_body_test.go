package dmb

import (
	"testing"
)

func Test_QualityBody_BraceMetricsCountNestedAlternativesBooleanRunsAndIndependentPaths(t *testing.T) {
	nested := cqBodyFixture("{ if (a) { if (b) { if (c) { return 1; } else { return 2; } } else { return 3; } } else { return 4; } }", ".ts", []string{})
	if !(nested.Cognitive == 9 && nested.Nesting == 3 && nested.Cyclomatic == 4) {
		t.Fatal("assert failed: !(nested.Cognitive == 9 && nested.Nesting == 3 && nested.Cyclomatic == 4)")
	}
	if !(nested.Npath == 4 && nested.Exits == 5) {
		t.Fatal("assert failed: !(nested.Npath == 4 && nested.Exits == 5)")
	}
	chain := cqBodyFixture("{ if (a && b && c || d) x(); else if (e) y(); else x(); }", ".js", []string{})
	if !(chain.Cognitive == 5 && chain.Cyclomatic == 6 && chain.Npath == 6 && chain.FanOut == 2) {
		t.Fatal("assert failed: !(chain.Cognitive == 5 && chain.Cyclomatic == 6 && chain.Npath == 6 && chain.FanOut == 2)")
	}
	goValue := cqBodyFixture("{ if a { x() } if b { y() } if c { z() } return res }", ".go", []string{})
	if !(goValue.Npath == 8 && goValue.Cyclomatic == 4 && goValue.FanOut == 3) {
		t.Fatal("assert failed: !(goValue.Npath == 8 && goValue.Cyclomatic == 4 && goValue.FanOut == 3)")
	}
}

func Test_QualityBody_GoErrorExitsAreFreeAndEveryOtherBranchStillCounts(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		ext       string
		cognitive int
	}{
		{"plain exit", "{ if err != nil { return err } return nil }", ".go", 0},
		{"scoped exit", "{ if err := f(); err != nil { return err } return nil }", ".go", 0},
		{"named error", "{ if readErr != nil { return readErr } return nil }", ".go", 0},
		{"exit after cleanup", "{ if err != nil { f.Close(); return err } return nil }", ".go", 0},
		{"exit in a loop", "{ for { if err != nil { continue } } }", ".go", 1},
		{"ordinary nil check", "{ if user != nil { return user } return nil }", ".go", 1},
		{"error absent", "{ if err == nil { return nil } return err }", ".go", 1},
		{"extra condition", "{ if err != nil && strict { return err } return nil }", ".go", 2},
		{"leading condition", "{ if strict && err != nil { return err } return nil }", ".go", 2},
		{"leaves only sometimes", "{ if err != nil { if a { return err } } return nil }", ".go", 3},
		{"handled in place", "{ if err != nil { count() } return nil }", ".go", 1},
		{"else branch", "{ if err != nil { return err } else { g() } return nil }", ".go", 2},
		{"branch inside the exit", "{ if err != nil { return func() error { if a { return err } return nil }() } return nil }", ".go", 2},
		{"another language", "{ if err != nil { return err } return nil }", ".swift", 1},
	}
	for _, c := range cases {
		got := cqBodyFixture(c.text, c.ext, []string{})
		if got.Cognitive != c.cognitive {
			t.Errorf("%s: cognitive = %d, want %d", c.name, got.Cognitive, c.cognitive)
		}
	}
	exit := cqBodyFixture("{ if err != nil { return err } return nil }", ".go", []string{})
	if exit.Cyclomatic != 2 || exit.Npath != 2 || exit.Nesting != 1 || exit.Exits != 3 {
		t.Errorf("the other measures must not change: %+v", exit)
	}
}

func Test_QualityBody_BraceMetricsDistinguishMatchArmsSwitchDefaultsAndFinallyPaths(t *testing.T) {
	arms := cqBodyFixture("{ match x { 1 => f(a,b), 2 => { g() }, 3 => h(), _ => f() } }", ".rs", []string{})
	if !(arms.Cognitive == 1 && arms.Cyclomatic == 4 && arms.Npath == 4 && arms.FanOut == 3) {
		t.Fatal("assert failed: !(arms.Cognitive == 1 && arms.Cyclomatic == 4 && arms.Npath == 4 && arms.FanOut == 3)")
	}
	sw := cqBodyFixture("{ switch(x) { case 1: if (b) a(); break; case 2: b(); default: c(); } }", ".java", []string{})
	if !(sw.Cognitive == 3 && sw.Cyclomatic == 4 && sw.Npath == 4 && sw.Nesting == 2) {
		t.Fatal("assert failed: !(sw.Cognitive == 3 && sw.Cyclomatic == 4 && sw.Npath == 4 && sw.Nesting == 2)")
	}
	caught := cqBodyFixture("{ try { f(); } catch (e) { throw e; } finally { if (a) g(); } }", ".js", []string{})
	if !(caught.Npath == 4 && caught.Cyclomatic == 3 && caught.Exits == 2) {
		t.Fatal("assert failed: !(caught.Npath == 4 && caught.Cyclomatic == 3 && caught.Exits == 2)")
	}
	loops := cqBodyFixture("{ do { while (b) f(); } while (a && b); }", ".java", []string{})
	if !(loops.Npath == 4 && loops.Cognitive == 4 && loops.Nesting == 2) {
		t.Fatal("assert failed: !(loops.Npath == 4 && loops.Cognitive == 4 && loops.Nesting == 2)")
	}
}

func Test_QualityBody_BraceMetricsSeparateRustPropagationJSGeneratorsCallbacksAndWrappers(t *testing.T) {
	result := cqBodyFixture("{ return load(x)?.fetch()?; }", ".rs", []string{"x"})
	if !(result.Cognitive == 0 && result.Cyclomatic == 3 && result.Exits == 1) {
		t.Fatal("assert failed: !(result.Cognitive == 0 && result.Cyclomatic == 3 && result.Exits == 1)")
	}
	gen := cqBodyFixture("{ function* inner() { if (a) yield f(); } const cb = () => { if (x) g(); }; }", ".js", []string{})
	if !(gen.Cognitive == 2 && gen.Nesting == 2 && gen.FanOut == 1 && gen.Npath == 1) {
		t.Fatal("assert failed: !(gen.Cognitive == 2 && gen.Nesting == 2 && gen.FanOut == 1 && gen.Npath == 1)")
	}
	if !cqBodyFixture("{ return service.send(y,x); }", ".ts", []string{"x", "y"}).TrivialWrapper {
		t.Fatal("assert failed: !cqBodyFixture(\"{ return service.send(y,x); }\", \".ts\", []string{\"x\", \"y\"}).TrivialWrapper")
	}
	if cqBodyFixture("{ return String(x); }", ".ts", []string{"x"}).TrivialWrapper {
		t.Fatal("assert failed: cqBodyFixture(\"{ return String(x); }\", \".ts\", []string{\"x\"}).TrivialWrapper")
	}
	if cqBodyFixture("{ return service.send(x+1); }", ".ts", []string{"x"}).TrivialWrapper {
		t.Fatal("assert failed: cqBodyFixture(\"{ return service.send(x+1); }\", \".ts\", []string{\"x\"}).TrivialWrapper")
	}
}
