package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ProviderConfig struct {
	DBPath      string `json:"db_path,required"`
	OmpAgentDir string `json:"omp_agent_dir,required"`
}

func providerOutput(h *Host, exe, home string, env, args []string) (string, error) {
	argv := []string{"providers"}
	for _, arg := range args {
		argv = append(argv, arg)
	}
	result, err := isolatedRun(h, exe, argv, home, env, 15000000000)
	if err != nil {
		return "", err
	}
	if err := require(!strings.Contains(result.Out+result.Err, "private-fixture"), "provider command disclosed a fixture value"); err != nil {
		return "", err
	}
	v, err := success(result)
	if err != nil {
		return "", err
	}
	return v, nil
}

func account(catalog jsonx.Value, id string, index int) (jsonx.Value, error) {
	if !catalog.IsList() {
		return jsonx.Value{}, Failure{Message: "expected provider list"}
	}
	items := catalog.Items()
	for i := range len(items) {
		var provider jsonx.Value = items[i]
		v, err := field(provider, "id")
		if err != nil {
			return jsonx.Value{}, err
		}
		if !rt.Equal(v.AsString(), new(id)) {
			continue
		}
		v2, err := field(provider, "accounts")
		if err != nil {
			return jsonx.Value{}, err
		}
		if !v2.IsList() {
			return jsonx.Value{}, Failure{Message: "missing accounts for " + id}
		}
		accounts := v2.Items()
		if err := require(len(accounts) > index, "missing "+id+" account "+strconv.Itoa(index)); err != nil {
			return jsonx.Value{}, err
		}
		return accounts[index], nil
	}
	return jsonx.Value{}, Failure{Message: "missing provider " + id}
}

func providers(h *Host, pair Pair, home string) error {
	agent, err := fixture(h, home, "agent")
	if err != nil {
		return err
	}
	db := join(home, "studio.db")
	config := ProviderConfig{DBPath: db, OmpAgentDir: agent}
	if err := h.Fs.WriteText(join(home, "runtime.json"), jsonx.Encode(config)); err != nil {
		return err
	}
	env := []string{"HOME=" + home, "USERPROFILE=" + home, "DEEPMODEBOT_HOME=" + home, "DMB_STUDIO_DB=" + db, "TEMP=" + home, "TMP=" + home, "TMPDIR=" + home, "OPENAI_API_KEY=private-fixture-env"}
	for _, key := range []string{"PATH", "SystemRoot"} {
		if found := h.Env.Var(key); found != nil {
			env = append(env, key+"="+*found)
		}
	}
	if _, err := providerOutput(h, pair.Reference, home, env, []string{"list"}); err != nil {
		return err
	}
	if err := seed(db, strings.Join([]string{"INSERT INTO local_credentials(provider,credential_type,data_json,identity_key,disabled_cause,created_at,updated_at)", `  VALUES ('anthropic','oauth','{"email":"example@invalid.test","access":"private-fixture-token","expires":1700000000000,"organizationName":"Fixture"}','test-local','','t','t'),`, `  ('google','api_key','{"key":"private-fixture-disabled"}','test-disabled','revoked','t','t')`}, "\n")); err != nil {
		return err
	}
	if err := seed(join(agent, "agent.db"), strings.Join([]string{"CREATE TABLE auth_credentials(id INTEGER PRIMARY KEY,provider TEXT,credential_type TEXT,data TEXT,identity_key TEXT,disabled_cause TEXT);", "  CREATE TABLE auth_credential_blocks(credential_id INTEGER,blocked_until_ms INTEGER);", "  INSERT INTO auth_credentials VALUES", `  (1,'openrouter','api_key','{"key":"private-fixture-blocked"}','blocked',NULL),`, `  (2,'anthropic','api_key','{"key":"private-fixture-omp"}','available',NULL);`, "  INSERT INTO auth_credential_blocks VALUES(1,4102444800000)"}, "\n")); err != nil {
		return err
	}
	args := []string{"list", "--json"}
	v, err := providerOutput(h, pair.Reference, home, env, args)
	if err != nil {
		return err
	}
	expected, err := parse(v)
	if err != nil {
		return err
	}
	v2, err := providerOutput(h, pair.Candidate, home, env, args)
	if err != nil {
		return err
	}
	actual, err := parse(v2)
	if err != nil {
		return err
	}
	if !expected.IsList() {
		return Failure{Message: "expected reference catalog"}
	}
	items := expected.Items()
	if err := require(len(items) == 109 && equivalent(actual, expected), "provider catalog changed"); err != nil {
		return err
	}
	v3, err := account(actual, "anthropic", 0)
	if err != nil {
		return err
	}
	v4, err := field(v3, "expired")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsBool(), new(true)), "expected expired local account"); err != nil {
		return err
	}
	v5, err := account(actual, "anthropic", 1)
	if err != nil {
		return err
	}
	v6, err := field(v5, "source")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v6.AsString(), new("omp")), "expected OMP account"); err != nil {
		return err
	}
	v7, err := account(actual, "openrouter", 0)
	if err != nil {
		return err
	}
	v8, err := field(v7, "active")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v8.AsBool(), new(false)), "blocked account marked active"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: provider catalog, account display fields and active flags\n")); err != nil {
		return err
	}
	cases := [][]string{[]string{}, []string{"list", "--connected"}, []string{"-connected", "-json"}}
	for _, flags := range cases {
		reference, err := providerOutput(h, pair.Reference, home, env, flags)
		if err != nil {
			return err
		}
		v9, err := providerOutput(h, pair.Candidate, home, env, flags)
		if err != nil {
			return err
		}
		if err := require(v9 == reference, "providers output mismatch for "+jsonx.Encode(flags)); err != nil {
			return err
		}
	}
	if err := h.Stdio.Write([]byte("ok: connected filter, aliases and column formatting\n")); err != nil {
		return err
	}
	return nil
}
