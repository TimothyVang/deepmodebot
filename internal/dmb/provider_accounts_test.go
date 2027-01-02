package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ProviderAccounts_StudioRotatesEligibleAccountsAndRespectsTheProactiveRefreshBoundary(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`{"access":"a","refresh":"r","expires":90000}`, `{"access":"b","expires":30000}`, `{"access":"c"}`} {
		v, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := oauthPersist(h, db, "demo", "oauth", v); err != nil {
			t.Fatal(err)
		}
	}
	if err := execute(db, "UPDATE local_credentials SET disabled_cause='off' WHERE id=3"); err != nil {
		t.Fatal(err)
	}
	accounts, err := pvStored(db, "demo", true, 30000)
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 1 {
		t.Fatal("assert failed: len(accounts) != 1")
	}
	if pvDue(accounts[0], 30000) {
		t.Fatal("assert failed: pvDue(accounts[0], 30000)")
	}
	if !pvDue(accounts[0], 30001) {
		t.Fatal("assert failed: !pvDue(accounts[0], 30001)")
	}
	if !pvDue(accounts[0], 90000) {
		t.Fatal("assert failed: !pvDue(accounts[0], 90000)")
	}
	v, err := pvStart(db, "demo", 2)
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	v2, err := pvStart(db, "demo", 2)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	v3, err := pvStart(db, "other", 2)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
	v4, err := pvStart(db, "demo", 2)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
}

func Test_ProviderAccounts_StudioRefreshLeasesRecoverAfterExpiryAndRejectStaleOrDisabledWrites(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(`{"access":"a","refresh":"r","expires":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := oauthPersist(h, db, "demo", "oauth", v); err != nil {
		t.Fatal(err)
	}
	v2, err := pvStored(db, "demo", true, 100)
	if err != nil {
		t.Fatal(err)
	}
	a := v2[0]
	v3, err := pvLease(db, "demo", a, "first", 100)
	if err != nil {
		t.Fatal(err)
	}
	if !v3 {
		t.Fatal("assert failed: !v3")
	}
	v4, err := pvLease(db, "demo", a, "next", 60099)
	if err != nil {
		t.Fatal(err)
	}
	if v4 {
		t.Fatal("assert failed: v4")
	}
	v5, err := pvLease(db, "demo", a, "next", 60100)
	if err != nil {
		t.Fatal(err)
	}
	if !v5 {
		t.Fatal("assert failed: !v5")
	}
	data, err := jsonx.Parse(`{"access":"b","refresh":"r2","expires":200000}`)
	if err != nil {
		t.Fatal(err)
	}
	v6, err := pvSaveRefresh(h, db, "demo", a, "first", data)
	if err != nil {
		t.Fatal(err)
	}
	if v6 {
		t.Fatal("assert failed: v6")
	}
	v7, err := pvSaveRefresh(h, db, "demo", a, "next", data)
	if err != nil {
		t.Fatal(err)
	}
	if !v7 {
		t.Fatal("assert failed: !v7")
	}
	v8, err := pvLease(db, "demo", a, "stale", 200000)
	if err != nil {
		t.Fatal(err)
	}
	if v8 {
		t.Fatal("assert failed: v8")
	}
	v9, err := pvStored(db, "demo", true, 130000)
	if err != nil {
		t.Fatal(err)
	}
	updated := v9[0]
	if updated.Credential.Token != "b" {
		t.Fatal("assert failed: updated.Credential.Token != \"b\"")
	}
	v10, err := pvLease(db, "demo", updated, "owner", 150000)
	if err != nil {
		t.Fatal(err)
	}
	if !v10 {
		t.Fatal("assert failed: !v10")
	}
	if err := execute(db, "UPDATE local_credentials SET disabled_cause='off'"); err != nil {
		t.Fatal(err)
	}
	v11, err := pvSaveRefresh(h, db, "demo", updated, "owner", data)
	if err != nil {
		t.Fatal(err)
	}
	if v11 {
		t.Fatal("assert failed: v11")
	}
	v12, err := pvStored(db, "demo", true, 150000)
	if err != nil {
		t.Fatal(err)
	}
	if len(v12) != 0 {
		t.Fatal("assert failed: len(v12) != 0")
	}
}

func Test_ProviderAccounts_OMPAccountProjectionOmitsRefreshDataAndSkipsBlockedOrExpiredRows(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE auth_credentials(id INTEGER,provider TEXT,credential_type TEXT,data TEXT,disabled_cause TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "CREATE TABLE auth_credential_blocks(credential_id INTEGER,blocked_until_ms INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO auth_credential_blocks VALUES (2,500)"); err != nil {
		t.Fatal(err)
	}
	for n := 1; n < 4; n++ {
		if err := executeBound(db, "INSERT INTO auth_credentials VALUES(?1,'demo','oauth',?2,'')", []Param{ParamInteger{int64(n)}, ParamText{`{"access":"a","refresh":"r","expires":400}`}}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := pvStored(db, "demo", false, 300)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(rows) == 2 && rows[0].Snapshot == "" && rows[1].Row == 3) {
		t.Fatal("assert failed: !(len(rows) == 2 && rows[0].Snapshot == \"\" && rows[1].Row == 3)")
	}
	v, err := pvStored(db, "demo", false, 400)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
}
