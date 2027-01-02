package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Only Studio-owned OAuth rows carry a refresh snapshot. OMP remains read-only.
type PvAccount struct {
	Credential PvCredential
	Expires    int64
	Row        int64
	Snapshot   string
}

func pvDue(account PvAccount, now int64) bool {
	return account.Credential.Oauth && !(account.Snapshot == "") && account.Expires > 0 && account.Expires < pvTotal(now, 60000)
}

func pvStored(db int, id string, local bool, now int64) ([]PvAccount, error) {
	var table string
	if local {
		table = "local_credentials"
	} else {
		table = "auth_credentials"
	}
	var data string
	if local {
		data = "c.data_json"
	} else {
		data = "c.data"
	}
	var blocked string
	matched := false
	if !local {
		v, err := hasBlockTable(db)
		if err != nil {
			return nil, err
		}
		if v {
			matched = true
			blocked = " AND NOT EXISTS (SELECT 1 FROM auth_credential_blocks WHERE credential_id=c.id AND blocked_until_ms>?2)"
		}
	}
	if !matched {
		blocked = ""
	}
	var snapshotValue string
	if local {
		snapshotValue = "CASE WHEN credential_type='oauth' AND length(json_extract(c.data_json,'$.refresh'))>0 THEN c.data_json ELSE '' END"
	} else {
		snapshotValue = "''"
	}
	sql := "SELECT credential_type,coalesce(nullif(json_extract(" + data + ",'$.access'),''),json_extract(" + data + ",'$.key')),coalesce(json_extract(" + data + ",'$.expires'),0),c.id," + snapshotValue + " FROM " + table + " c WHERE c.provider=?1 AND coalesce(c.disabled_cause,'')='' AND json_valid(" + data + ")" + blocked + " ORDER BY c.id"
	values := []Param{ParamText{id}}
	if !(blocked == "") {
		values = append(values, ParamInteger{now})
	}
	stmt, err := prepareBound(db, sql, values)
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var accounts []PvAccount
	for {
		v2, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v2 {
			break
		}
		credential := PvCredential{Token: columnText(stmt, 1), Oauth: columnText(stmt, 0) == "oauth"}
		account := PvAccount{Credential: credential, Expires: SqliteNumber(stmt, 2), Row: SqliteNumber(stmt, 3), Snapshot: columnText(stmt, 4)}
		if pvDue(account, now) || !(account.Credential.Token == "") && (account.Expires <= 0 || account.Expires > now) {
			accounts = append(accounts, account)
		}
	}
	return accounts, nil
}

// A single autocommit statement advances each provider's cursor across Studio processes.
func pvStart(db int, id string, count int) (int, error) {
	if count < 2 {
		return 0, nil
	}
	if err := execute(db, "CREATE TABLE IF NOT EXISTS provider_rotation(provider TEXT PRIMARY KEY, cursor INTEGER NOT NULL)"); err != nil {
		return 0, err
	}
	sql := "INSERT INTO provider_rotation VALUES(?1,1) ON CONFLICT(provider) DO UPDATE SET cursor=(cursor % ?2)+1 RETURNING cursor-1"
	stmt, err := prepareBound(db, sql, []Param{ParamText{id}, ParamInteger{int64(count)}})
	if err != nil {
		return 0, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return 0, err
	}
	if v {
		return int(SqliteNumber(stmt, 0)), nil
	}
	return 0, nil
}

// Take a bounded lease only if the account is still enabled and unchanged.
// No statement or transaction remains open while the provider is contacted.
func pvLease(db int, id string, a PvAccount, owner string, now int64) (bool, error) {
	if err := execute(db, "CREATE TABLE IF NOT EXISTS provider_refresh(row_id INTEGER PRIMARY KEY,owner TEXT NOT NULL,until_ms INTEGER NOT NULL)"); err != nil {
		return false, err
	}
	sql := "INSERT INTO provider_refresh SELECT id,?4,?5 FROM local_credentials WHERE id=?1 AND provider=?2 AND data_json=?3 AND credential_type='oauth' AND disabled_cause='' ON CONFLICT(row_id) DO UPDATE SET owner=excluded.owner,until_ms=excluded.until_ms WHERE until_ms<=?6 RETURNING row_id"
	stmt, err := prepareBound(db, sql, []Param{ParamInteger{a.Row}, ParamText{id}, ParamText{a.Snapshot}, ParamText{owner}, ParamInteger{pvTotal(now, 60000)}, ParamInteger{now}})
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return false, err
	}
	return v, nil
}

func pvSaveRefresh(h *Host, db int, id string, a PvAccount, owner string, data jsonx.Value) (bool, error) {
	sql := "UPDATE local_credentials SET data_json=?4,updated_at=?5 WHERE id=?1 AND provider=?2 AND data_json=?3 AND disabled_cause='' AND credential_type='oauth' AND EXISTS(SELECT 1 FROM provider_refresh WHERE row_id=?1 AND owner=?6) RETURNING id"
	stmt, err := prepareBound(db, sql, []Param{ParamInteger{a.Row}, ParamText{id}, ParamText{a.Snapshot}, ParamText{orderedJSON(data)}, ParamText{liveStamp(h)}, ParamText{owner}})
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return false, err
	}
	return v, nil
}

func pvRefreshAccount(h *Host, db int, id string, a PvAccount) error {
	rule, err := oauthRule(h, id)
	if err != nil {
		return err
	}
	owner, err := liveID(db)
	if err != nil {
		return err
	}
	now := h.Clock.Wall().Ns / 1000000
	v, err := pvLease(db, id, a, owner, now)
	if err != nil {
		return err
	}
	if !v {
		return nil
	}
	// Expired rows retain the lease as a short cooldown on failure.
	release := a.Expires > now
	defer func() {
		if release {
			rt.TryUnit(executeBound(db, "DELETE FROM provider_refresh WHERE row_id=?1 AND owner=?2", []Param{ParamInteger{a.Row}, ParamText{owner}}))
		}
	}()
	v2, err := jsonx.Parse(a.Snapshot)
	if err != nil {
		v2 = jsonx.Value{}
	}
	data, err := oauthRefresh(h, rule, v2)
	if err != nil {
		return err
	}
	v3, _ := data.Get("access")
	token := rt.Or(v3.AsString(), "")
	v4, _ := data.Get("expires")
	expires := rt.Or(v4.AsInt64(), 0)
	if token == "" || expires > 0 && expires <= h.Clock.Wall().Ns/1000000 {
		return nil
	}
	v5, err := pvSaveRefresh(h, db, id, a, owner, data)
	if err != nil {
		return err
	}
	release = v5
	return nil
}

func pvPick(h *Host, db int, id string, accounts []PvAccount) *PvCredential {
	start, _ := pvStart(db, id, len(accounts))
	for i := range len(accounts) {
		account := accounts[(start+i)%len(accounts)]
		now := h.Clock.Wall().Ns / 1000000
		if pvDue(account, now) {
			if rt.TryUnit(pvRefreshAccount(h, db, id, account)).Err != nil && account.Expires <= now {
				continue
			}
			// Re-read after either winning or losing the lease. A concurrent
			// disable, removal or refresh must supersede the original snapshot.
			current := h.Clock.Wall().Ns / 1000000
			v, _ := pvStored(db, id, true, current)
			for _, row := range v {
				if row.Row == account.Row && !(row.Credential.Token == "") && (row.Expires <= 0 || row.Expires > current) {
					return new(row.Credential)
				}
			}
		} else if account.Expires <= 0 || account.Expires > now {
			return new(account.Credential)
		}
	}
	return nil
}
