package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_TournamentCLI_TournamentCLIResolvesAliasesAndPreservesDuplicatePitchReceipts(t *testing.T) {
	opts, err := tourParse("submit", []string{"--dir", "d", "--entrant", "a", "--title", "t", "--thesis", "idea", "--gap-kind", "research", "--receipt", "r1", "--receipt", "r2"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Cmd == "pitch" && strings.Join(opts.Receipts, ",") == "r1,r2") {
		t.Fatal("assert failed: !(opts.Cmd == \"pitch\" && strings.Join(opts.Receipts, \",\") == \"r1,r2\")")
	}
	v, err := tourParse("rank", []string{"--dir", "d"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Cmd != "status" {
		t.Fatal("assert failed: v.Cmd != \"status\"")
	}
	if rt.Try(tourParse("rebut", []string{"--dir", "d"})).Err == nil {
		t.Fatal("assert failed: rt.Try(tourParse(\"rebut\", []string{\"--dir\", \"d\"})).Err == nil")
	}
	if rt.Try(tourParse("init", []string{"--entrants", "invalid"})).Err == nil {
		t.Fatal("assert failed: rt.Try(tourParse(\"init\", []string{\"--entrants\", \"invalid\"})).Err == nil")
	}
	if rt.Try(tourParse("route", []string{"foo", "bar"})).Err == nil {
		t.Fatal("assert failed: rt.Try(tourParse(\"route\", []string{\"foo\", \"bar\"})).Err == nil")
	}
}
