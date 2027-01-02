package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ChartCheck_StatechartCheckDefaultsToAnAdjacentConfigAndValidatesExplicitPaths(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	file, config, output, _, err := chartCheckArgs([]string{"check", "example.tla"})
	if err != nil {
		t.Fatal(err)
	}
	if !(file == "example.tla" && config == "example.cfg" && output == "") {
		t.Fatal("assert failed: !(file == \"example.tla\" && config == \"example.cfg\" && output == \"\")")
	}
	_, custom, _, _, err := chartCheckArgs([]string{"check", "a.tla", "--config", "other.cfg"})
	if err != nil {
		t.Fatal(err)
	}
	if custom != "other.cfg" {
		t.Fatal("assert failed: custom != \"other.cfg\"")
	}
	_, adjacent, folder, _, err := chartCheckArgs([]string{"dir/a.tla"})
	if err != nil {
		t.Fatal(err)
	}
	if !(adjacent == "dir/a.cfg" && folder == "dir/a-chart") {
		t.Fatal("assert failed: !(adjacent == \"dir/a.cfg\" && folder == \"dir/a-chart\")")
	}
	_, cfg, out, _, err := chartCheckArgs([]string{"a.tla", "--out", "output", "--config", "x.cfg"})
	if err != nil {
		t.Fatal(err)
	}
	if !(cfg == "x.cfg" && out == "output") {
		t.Fatal("assert failed: !(cfg == \"x.cfg\" && out == \"output\")")
	}
	if rt.Try4(chartCheckArgs([]string{"a.tla", "--out", "dir", "--out", "other"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"a.tla\", \"--out\", \"dir\", \"--out\", \"other\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"check", "a.tla", "--config"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"check\", \"a.tla\", \"--config\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"check", "a.tla", "--out", "dir"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"check\", \"a.tla\", \"--out\", \"dir\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"check", "a.cfg"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"check\", \"a.cfg\"})).Err == nil")
	}
}

func Test_ChartCheck_StatechartAcceptsOptionsBeforeTheSpecExplicitSeparatorsAndLiteralEqualsInPaths(t *testing.T) {
	spec, cfg, out, view, err := chartCheckArgs([]string{"--view=a=b.json", "--config=x=y.cfg", "--out", "new=chart", "--", "--a.tla"})
	if err != nil {
		t.Fatal(err)
	}
	if !(spec == "--a.tla" && cfg == "x=y.cfg" && out == "new=chart" && view == "a=b.json") {
		t.Fatal("assert failed: !(spec == \"--a.tla\" && cfg == \"x=y.cfg\" && out == \"new=chart\" && view == \"a=b.json\")")
	}
	_, _, folder, _, err := chartCheckArgs([]string{"--config", "b.cfg", "a.tla"})
	if err != nil {
		t.Fatal(err)
	}
	if folder != "a-chart" {
		t.Fatal("assert failed: folder != \"a-chart\"")
	}
	if rt.Try4(chartCheckArgs([]string{"--view=a.json", "a.tla", "--view", "b.json"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"--view=a.json\", \"a.tla\", \"--view\", \"b.json\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"check", "--out=o", "a.tla"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"check\", \"--out=o\", \"a.tla\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"a.tla", "--config="})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"a.tla\", \"--config=\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"--", "a.tla", "--out=o"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"--\", \"a.tla\", \"--out=o\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"--config", "--out", "a.tla"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"--config\", \"--out\", \"a.tla\"})).Err == nil")
	}
	if rt.Try4(chartCheckArgs([]string{"a.tla", "b.tla"})).Err == nil {
		t.Fatal("assert failed: rt.Try4(chartCheckArgs([]string{\"a.tla\", \"b.tla\"})).Err == nil")
	}
}
