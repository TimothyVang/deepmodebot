package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactTransferParityReceiptsTests_ImpactTransferLifecycleExportsOnlyPublicDataAndAdvisesTheRecipientProject(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	receiver := nativeJoin(root, "receiver.db")
	target := nativeJoin(root, "target")
	v, err := transferRecommend(h, receiver, target, "backend")
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
	bundle, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := trTestImport(h, root, bundle)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Action = "export"
	cfg.Bundle = dest.Bundle
	cfg.Output = nativeJoin(root, "public.json")
	if _, err := transferExecute(h, cfg); err != nil {
		t.Fatal(err)
	}
	text, err := h.Fs.ReadText(cfg.Output)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"private", "secret source", "command", cfg.Project, cfg.Task} {
		if strings.Contains(text, item) {
			t.Fatal("assert failed: strings.Contains(text, item)")
		}
	}
	dest.Bundle = cfg.Output
	if _, err := transferExecute(h, dest); err != nil {
		t.Fatal(err)
	}
	v2, err := transferRecommend(h, receiver, cfg.Project, "backend")
	if err != nil {
		t.Fatal(err)
	}
	if len(v2) != 0 {
		t.Fatal("assert failed: len(v2) != 0")
	}
	v3, err := transferRecommend(h, receiver, target, "frontend")
	if err != nil {
		t.Fatal(err)
	}
	if len(v3) != 0 {
		t.Fatal("assert failed: len(v3) != 0")
	}
	v4, err := transferRecommend(h, receiver, target, "backend")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v4, []string{"boundary-validation: Validate untrusted inputs at the boundary and test rejected inputs."}) {
		t.Fatal("assert failed: !rt.Equal(v4, []string{\"boundary-validation: Validate untrusted inputs at the boundary and test rejected inputs.\"})")
	}
	defaults, err := transferConfig(target, "../receiver.db", "recommend", []string{"--lane", "backend"})
	if err != nil {
		t.Fatal(err)
	}
	v5, err := transferExecute(h, defaults)
	if err != nil {
		t.Fatal(err)
	}
	v6, err := transferRecommend(h, receiver, target, "backend")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v5, outcomeModelList(v6)) {
		t.Fatal("assert failed: !rt.Equal(v5, outcomeModelList(v6))")
	}
	db, err := openDB(receiver, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	stmt, err := prepareBound(db, "SELECT * FROM accepted", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v7, err := nextRow(db, stmt)
	if err != nil {
		t.Fatal(err)
	}
	if !v7 {
		t.Fatal("assert failed: !v7")
	}
	for i := range 4 {
		field := columnText(stmt, int32(i))
		if !(!strings.Contains(field, "secret source") && !strings.Contains(field, cfg.Project)) {
			t.Fatal("assert failed: !(!strings.Contains(field, \"secret source\") && !strings.Contains(field, cfg.Project))")
		}
	}
}

func Test_ImpactTransferParityReceiptsTests_ImpactTransferLifecyclePreservesCLIExportImportAndArgumentErrors(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := trTestImport(h, root, v)
	if err != nil {
		t.Fatal(err)
	}
	exportCode, _, _, _ := transferCLI(h, root, []string{"transfer", "--store", "issuer.db", "export", "--authorize", "--project", "private-source", "--failure-store", "failures.db", "--candidate", "candidate.json", "--bundle", "bundle.json", "--output", "export.json"}, []string{})
	if exportCode != 0 {
		t.Fatal("assert failed: exportCode != 0")
	}
	importCode, _, _, _ := transferCLI(h, root, []string{"transfer", "--store", "receiver.db", "import", "--authorize", "--authorize-source", "--project", "target", "--source-store", "issuer.db", "--source-project", "private-source", "--failure-store", "failures.db", "--candidate", "candidate.json", "--bundle", "export.json"}, []string{})
	if !(importCode == 0 && fileExists(h, dest.Store)) {
		t.Fatal("assert failed: !(importCode == 0 && fileExists(h, dest.Store))")
	}
	code, out, _, _ := transferCLI(h, root, []string{"transfer", "--store", "receiver.db", "recommend", "--lane", "backend", "--project", "target"}, []string{})
	if code != 0 {
		t.Fatal("assert failed: code != 0")
	}
	v2, err := jsonx.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	v3, ok := v2.At(0)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !strings.Contains(rt.Or(v3.AsString(), ""), "Validate untrusted inputs") {
		t.Fatal("assert failed: !strings.Contains(rt.Or(v3.AsString(), \"\"), \"Validate untrusted inputs\")")
	}
	invalid := [][]string{[]string{"transfer", "--store", "receiver.db", "recommend"}, []string{"transfer", "--store", "receiver.db", "recommend", "--lane", "backend", "--command", "echo"}}
	for _, args := range invalid {
		bad, _, _, _ := transferCLI(h, root, args, []string{})
		if bad != 2 {
			t.Fatal("assert failed: bad != 2")
		}
	}
}

func Test_ImpactTransferParityReceiptsTests_ImpactTransferLifecycleIgnoresAlteredLocalAcceptance(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := trTestImport(h, root, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transferExecute(h, dest); err != nil {
		t.Fatal(err)
	}
	changed := tourPut(bundle, "lesson", cockpitStr("resource-lifecycle"))
	db, err := openDB(dest.Store, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := executeBound(db, "UPDATE accepted SET payload=?", []Param{ParamText{impactCanonical(changed, false, false)}}); err != nil {
		t.Fatal(err)
	}
	v, err := transferRecommend(h, dest.Store, dest.Project, "backend")
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
}

func Test_ImpactTransferParityReceiptsTests_ImpactTransferLifecycleRejectsOutOfWindowReceiptsAndExpiredAcceptedAdvice(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Env = sys.SystemEnv()
	root, err := trTestRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	cfg, err := trTestReady(h, root, "boundary-validation", "backend", false)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := transferExecute(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := bundle.Get("issued")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	now := rt.Or(v.AsInt(), 0)
	key, err := transferKey(h, cfg.Store)
	if err != nil {
		t.Fatal(err)
	}
	for _, issued := range []int{now - transferTtl - 1, now + 1000} {
		fields := decisionFields(bundle)
		fields.Remove("signature")
		fields.Insert("issued", cockpitNum(issued))
		fields.Insert("expires", cockpitNum(issued+transferTtl))
		body := rulesObj(fields)
		signed := tourPut(body, "signature", cockpitStr(transferSign(key, body)))
		changed, err := trTestImport(h, root, signed)
		if err != nil {
			t.Fatal(err)
		}
		result := rt.Try(transferExecute(h, changed))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok2 := result.Err.(UsageError)
		if !(ok2 && failure.Message == "ValueError") {
			t.Fatal("assert failed: !(ok2 && failure.Message == \"ValueError\")")
		}
	}
	dest, err := trTestImport(h, root, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transferExecute(h, dest); err != nil {
		t.Fatal(err)
	}
	stale := tourPut(tourPut(bundle, "issued", cockpitNum(1)), "expires", cockpitNum(1+transferTtl))
	v2, err := transferProject(h, dest.Project)
	if err != nil {
		t.Fatal(err)
	}
	packet := tourRows([]jsonx.Value{cockpitStr(v2), stale})
	v3, err := transferKey(h, dest.Store)
	if err != nil {
		t.Fatal(err)
	}
	seal := transferSign(v3, packet)
	db, err := openDB(dest.Store, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := executeBound(db, "UPDATE accepted SET payload=?,seal=?", []Param{ParamText{impactCanonical(stale, false, false)}, ParamText{seal}}); err != nil {
		t.Fatal(err)
	}
	v4, err := transferRecommend(h, dest.Store, dest.Project, "backend")
	if err != nil {
		t.Fatal(err)
	}
	if len(v4) != 0 {
		t.Fatal("assert failed: len(v4) != 0")
	}
}
