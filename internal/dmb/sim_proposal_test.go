package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_SimProposal_SIMStagesANormalizedEditAndRecordsItOnlyOnceWithAllOutcomes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.FixedClock()
	root := "/.scratch/sim-case"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	args := SimArgs{
		Root:      root,
		RootCause: new("Missed alias lookup"),
		Files:     []string{"./AGENTS.md,AGENTS.md"},
		Predicted: []string{"b,a", "a"},
		Domain:    "tools",
		Policy:    "v1",
		What:      "Resolve aliases  before matching problems",
		Cmd:       "check",
		Role:      "proposer",
		Fmt:       "prompt",
		RoundNum:  1,
		Sample:    "s1",
		Split:     "evolve",
		Accepted:  true,
		Mode:      "full",
	}
	staged, err := simPropose(h, args)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(staged, "proposal_id", "") != "r1-s1-47b028d3c7" {
		t.Fatal("assert failed: boardDisplay(staged, \"proposal_id\", \"\") != \"r1-s1-47b028d3c7\"")
	}
	outcome := SimArgs{
		Root:     root,
		Passed:   new(int64(1)),
		Total:    new(int64(2)),
		Fixed:    new([]string{"a"}),
		Cmd:      "check",
		Role:     "proposer",
		Fmt:      "prompt",
		RoundNum: 1,
		Sample:   "s1",
		Split:    "evolve",
		Accepted: true,
		Mode:     "full",
	}
	recorded, err := simRecord(h, outcome)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := recorded.Get("updated_sim")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Or(v.AsBool(), false) {
		t.Fatal("assert failed: !rt.Or(v.AsBool(), false)")
	}
	if !simReadReceiptFresh(h, root, boardDisplay(recorded, "sim_sha256", "")) {
		t.Fatal("assert failed: !simReadReceiptFresh(h, root, boardDisplay(recorded, \"sim_sha256\", \"\"))")
	}
	path := nativeJoin(root, ".deepmodebot/sim/shards/r1-s1-47b028d3c7.json")
	v2, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	shard, err := jsonx.Parse(v2)
	if err != nil {
		t.Fatal(err)
	}
	v3, ok2 := shard.Get("attempt")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok3 := v3.Get("missed")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v4.Encode() != "[\"b\"]" {
		t.Fatal("assert failed: v4.Encode() != \"[\\\"b\\\"]\"")
	}
	if rt.Try(simRecord(h, outcome)).Err == nil {
		t.Fatal("assert failed: rt.Try(simRecord(h, outcome)).Err == nil")
	}
}

func Test_SimProposal_SIMOutcomeValidationDistinguishesUnspecifiedAndEmptyPredictions(t *testing.T) {
	failures, err := simTrials(SimArgs{
		Cmd:      "check",
		Root:     ".",
		Role:     "proposer",
		Fmt:      "prompt",
		RoundNum: 1,
		Sample:   "s1",
		Split:    "evolve",
		Accepted: true,
		Mode:     "full",
	}, []string{"a", "b"}, new(false))
	if err != nil {
		t.Fatal(err)
	}
	if !(failures.Passed == 0 && failures.Total == 1 && len(failures.Missed) == 2) {
		t.Fatal("assert failed: !(failures.Passed == 0 && failures.Total == 1 && len(failures.Missed) == 2)")
	}
	opts := SimArgs{
		Passed:   new(int64(1)),
		Total:    new(int64(2)),
		Fixed:    new([]string{"a"}),
		Missed:   new([]string{}),
		Cmd:      "check",
		Root:     ".",
		Role:     "proposer",
		Fmt:      "prompt",
		RoundNum: 1,
		Sample:   "s1",
		Split:    "evolve",
		Accepted: true,
		Mode:     "full",
	}
	if rt.Try(simTrials(opts, []string{"a", "b"}, nil)).Err == nil {
		t.Fatal("assert failed: rt.Try(simTrials(opts, []string{\"a\", \"b\"}, nil)).Err == nil")
	}
	opts.Missed = new([]string{"a"})
	if rt.Try(simTrials(opts, []string{"a"}, nil)).Err == nil {
		t.Fatal("assert failed: rt.Try(simTrials(opts, []string{\"a\"}, nil)).Err == nil")
	}
	if rt.Try(simProposalFiles([]string{"../AGENTS.md"})).Err == nil {
		t.Fatal("assert failed: rt.Try(simProposalFiles([]string{\"../AGENTS.md\"})).Err == nil")
	}
	if rt.Try(simProposalFiles([]string{"**/*"})).Err == nil {
		t.Fatal("assert failed: rt.Try(simProposalFiles([]string{\"**/*\"})).Err == nil")
	}
}

func Test_SimProposal_SIMProposalCitationsPreferAliasesAndNormalizeNames(t *testing.T) {
	data, err := jsonx.Parse(`{"aliases":{"P3":"P2"},"problems":[{"id":"P1","name":"other problem"},{"id":"P2","name":"alias issue"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	opts := SimArgs{
		Problem:   new("P3"),
		RootCause: new("other problem"),
		Cmd:       "check",
		Root:      ".",
		Role:      "proposer",
		Fmt:       "prompt",
		RoundNum:  1,
		Sample:    "s1",
		Split:     "evolve",
		Accepted:  true,
		Mode:      "full",
	}
	id, cause, err := simProposalCause(data, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Or(id, "") == "P2" && cause == "alias issue") {
		t.Fatal("assert failed: !(rt.Or(id, \"\") == \"P2\" && cause == \"alias issue\")")
	}
	opts.Problem = nil
	opts.RootCause = new("Alias    ISSUE")
	v, v2, err := simProposalCause(data, opts)
	if err != nil {
		t.Fatal(err)
	}
	_ = v2
	if rt.Or(v, "") != "P2" {
		t.Fatal("assert failed: rt.Or(v, \"\") != \"P2\"")
	}
}

func Test_SimProposal_SIMRejectsAlteredProposalsBeforeCreatingShardsAndRecordsRejectionWithoutTrials(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.FixedClock()
	root := "/.scratch/sim-tamper"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	opts := SimArgs{
		Root:       root,
		RootCause:  new("Missing provenance"),
		Files:      []string{"AGENTS.md"},
		Domain:     "tools",
		Policy:     "v1",
		What:       "Keep the provenance of every trial",
		ProposalID: new("case-1"),
		Cmd:        "check",
		Role:       "proposer",
		Fmt:        "prompt",
		RoundNum:   1,
		Sample:     "s1",
		Split:      "evolve",
		Accepted:   true,
		Mode:       "full",
	}
	staged, err := simPropose(h, opts)
	if err != nil {
		t.Fatal(err)
	}
	path, err := simProposalPath(h, root, opts.ProposalID)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(path, rt.Replace(staged.Encode(), "every trial", "every edit")); err != nil {
		t.Fatal(err)
	}
	opts.Passed = new(int64(1))
	opts.Total = new(int64(1))
	if rt.Try(simRecord(h, opts)).Err == nil {
		t.Fatal("assert failed: rt.Try(simRecord(h, opts)).Err == nil")
	}
	opts.Accepted = false
	opts.Passed = nil
	opts.Total = nil
	rejected, err := simRecord(h, opts)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := rejected.Get("updated_sim")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(false))")
	}
	v2, err := h.Fs.Exists(nativeJoin(root, simShards))
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
}
