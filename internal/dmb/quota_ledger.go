package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ProviderQuota struct {
	Provider    string  `json:"provider,required"`
	Requests    int     `json:"requests,required"`
	Tokens      int     `json:"tokens,required"`
	CostUsd     float64 `json:"cost_usd,required"`
	LimitUsd    float64 `json:"limit_usd,required"`
	RateLimited bool    `json:"rate_limited,required"`
	LastUpdated string  `json:"last_updated,required"`
}

type QuotaLedger struct {
	ActiveProvider string                        `json:"active_provider,required"`
	FailoverOrder  []string                      `json:"failover_order,required"`
	Providers      rt.Map[string, ProviderQuota] `json:"providers,required"`
}

type QuotaLedgerArgs struct {
	Root     string
	Provider *string
	Tokens   int
	Cost     float64
	Limit    *float64
	Limited  bool
	JSON     bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *QuotaLedgerArgs) SetDefaults() {
	v.Root = "."
}

func quotaDefaultLedger() QuotaLedger {
	return QuotaLedger{ActiveProvider: "agy", FailoverOrder: []string{"agy", "claude", "codex"}, Providers: rt.Map[string, ProviderQuota]{}}
}

func quotaLoadLedger(h *Host, root string) (string, string, QuotaLedger, error) {
	base, err := proofRoot(h, root)
	if err != nil {
		return "", "", QuotaLedger{}, err
	}
	dir, err := proofContained(h, nativeJoin(base, ".scratch/quota-guard"), base)
	if err != nil {
		return "", "", QuotaLedger{}, err
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return "", "", QuotaLedger{}, DbError{Message: gateMapError(failure.Kind)}
	}
	path, err := proofContained(h, nativeJoin(dir, "ledger.json"), base)
	if err != nil {
		return "", "", QuotaLedger{}, err
	}
	ledger := quotaDefaultLedger()
	if fileExists(h, path) {
		raw, err := h.Fs.ReadText(path)
		if err != nil {
			switch failure := err.(type) {
			case sys.IoError:
				return "", "", QuotaLedger{}, DbError{Message: gateMapError(failure.Kind)}
			default:
				return "", "", QuotaLedger{}, DbError{Message: "stream did not contain valid UTF-8"}
			}
		}
		v, err := jsonx.Decode[QuotaLedger](raw)
		if err != nil {
			v = quotaDefaultLedger()
		}
		ledger = v
	}
	return base, path, ledger, nil
}

func quotaNewProvider(provider string) ProviderQuota {
	return ProviderQuota{Provider: provider, Requests: 0, Tokens: 0, CostUsd: 0.0, LimitUsd: 50.0, RateLimited: false, LastUpdated: ""}
}

func quotaAmount(flag, raw string) (float64, error) {
	invalid := "invalid " + flag + ": must be a finite non-negative number"
	if ciIn([]string{"nan", "+nan", "-nan", "inf", "+inf", "-inf", "infinity", "+infinity", "-infinity"}, rt.AsciiLower(raw)) {
		return 0, UsageError{Message: invalid}
	}
	value, err := rt.ParseFloat(raw)
	if err != nil {
		return 0, UsageError{Message: "invalid " + flag}
	}
	if !rt.IsFinite(value) || value < 0.0 {
		return 0, UsageError{Message: invalid}
	}
	return value, nil
}

func quotaLedgerArgs(cmd string, args []string) (QuotaLedgerArgs, error) {
	opts := QuotaLedgerArgs{Root: "."}
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" {
			opts.JSON = true
			continue
		}
		if cmd == "record" && flag == "--rate-limited" {
			opts.Limited = true
			continue
		}
		known := flag == "--root" || flag == "--provider" && (cmd == "check" || cmd == "record") || cmd == "record" && ciIn([]string{"--tokens", "--cost-usd", "--limit-usd"}, flag) || cmd == "failover" && flag == "--from"
		if !known {
			return QuotaLedgerArgs{}, UsageError{Message: "quota " + cmd + ": unknown arg " + jsonx.Encode(flag)}
		}
		if i == len(args) {
			return QuotaLedgerArgs{}, UsageError{Message: "missing value for " + flag}
		}
		value := args[i]
		i++
		switch flag {
		case "--root":
			opts.Root = value
		case "--tokens":
			var n string
			if strings.HasPrefix(value, "+") {
				n = value[1:]
			} else {
				n = value
			}
			v, err := rt.ParseCount(n)
			if err != nil {
				return QuotaLedgerArgs{}, UsageError{Message: "invalid --tokens"}
			}
			opts.Tokens = v
		case "--cost-usd":
			v2, err := quotaAmount(flag, value)
			if err != nil {
				return QuotaLedgerArgs{}, err
			}
			opts.Cost = v2
		case "--limit-usd":
			v3, err := quotaAmount(flag, value)
			if err != nil {
				return QuotaLedgerArgs{}, err
			}
			opts.Limit = new(v3)
		default:
			opts.Provider = new(value)
		}
	}
	return opts, nil
}

func quotaRecord(h *Host, ledger *QuotaLedger, opts QuotaLedgerArgs) string {
	name := rt.Or(opts.Provider, "agy")
	row, ok := ledger.Providers.Get(name)
	if !ok {
		row = quotaNewProvider(name)
	}
	row.Requests = quotaAdd(row.Requests, 1)
	row.Tokens = quotaAdd(row.Tokens, opts.Tokens)
	row.CostUsd += opts.Cost
	if opts.Limit != nil {
		row.LimitUsd = *opts.Limit
	}
	row.RateLimited = opts.Limited
	row.LastUpdated = cqIso(h)
	if ledger.ActiveProvider == "" {
		ledger.ActiveProvider = name
	}
	ledger.Providers.Insert(name, row)
	return name
}

func quotaExhausted(usage *ProviderQuota) bool {
	if usage == nil {
		return false
	}
	return usage.RateLimited || !rt.IsFinite(usage.CostUsd) || !rt.IsFinite(usage.LimitUsd) || usage.CostUsd < 0.0 || usage.LimitUsd < 0.0 || usage.LimitUsd > 0.0 && usage.CostUsd >= usage.LimitUsd
}

func quotaFailover(h *Host, ledger *QuotaLedger, current string) *string {
	row, ok := ledger.Providers.Get(current)
	if !ok {
		row = quotaNewProvider(current)
	}
	row.RateLimited = true
	row.LastUpdated = cqIso(h)
	ledger.Providers.Insert(current, row)
	for _, name := range ledger.FailoverOrder {
		if name == current {
			continue
		}
		v, v2 := ledger.Providers.Get(name)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil && (result.Value.RateLimited || !(result.Value.LimitUsd <= 0.0 || result.Value.CostUsd < result.Value.LimitUsd)) {
			continue
		}
		ledger.ActiveProvider = name
		return new(name)
	}
	return nil
}

type QuotaCheck struct {
	Provider     string         `json:"provider,required"`
	OK           bool           `json:"ok,required"`
	Exhausted    bool           `json:"exhausted,required"`
	Usage        *ProviderQuota `json:"usage"`
	OuterHarness string         `json:"outer_harness,required"`
}

type QuotaStatus struct {
	ActiveProvider string                        `json:"active_provider,required"`
	FailoverOrder  []string                      `json:"failover_order,required"`
	OuterHarness   string                        `json:"outer_harness,required"`
	Providers      rt.Map[string, ProviderQuota] `json:"providers,required"`
}

type QuotaSwitch struct {
	Switched       bool    `json:"switched,required"`
	From           string  `json:"from,required"`
	To             *string `json:"to"`
	ActiveProvider string  `json:"active_provider,required"`
}

func quotaJSON(raw string) string {
	doc, err := jsonx.Parse(raw)
	if err != nil {
		return prettyJSON(raw)
	}
	return prettyJSON(orderedJSON(doc))
}

func quotaLedgerRun(h *Host, cmd string, opts QuotaLedgerArgs) (byte, string, error) {
	base, path, ledger, err := quotaLoadLedger(h, opts.Root)
	if err != nil {
		return 0, "", err
	}
	if cmd == "status" {
		if !opts.JSON {
			return 0, "quota status: active=" + ledger.ActiveProvider + " providers=" + strconv.Itoa(ledger.Providers.Len()), nil
		}
		status := QuotaStatus{
			ActiveProvider: ledger.ActiveProvider,
			FailoverOrder:  ledger.FailoverOrder,
			OuterHarness:   detectOuterHarness(h, opts.Root, "auto"),
			Providers:      ledger.Providers,
		}
		return 0, quotaJSON(jsonx.Encode(status)), nil
	}
	target := rt.Or(opts.Provider, ledger.ActiveProvider)
	if cmd == "check" {
		var usage *ProviderQuota
		v, v2 := ledger.Providers.Get(target)
		subject := rt.TryOK(v, v2, rt.NotFound{})
		if subject.Err == nil {
			usage = new(subject.Value)
		} else {
			usage = nil
		}
		exhausted := quotaExhausted(usage)
		var code byte
		if exhausted {
			code = 1
		} else {
			code = 0
		}
		ok := !exhausted
		if !opts.JSON {
			return code, "quota check: provider=" + target + " ok=" + strconv.FormatBool(ok), nil
		}
		check := QuotaCheck{Provider: target, OK: ok, Exhausted: exhausted, Usage: usage, OuterHarness: detectOuterHarness(h, opts.Root, "auto")}
		return code, quotaJSON(jsonx.Encode(check)), nil
	}
	if cmd == "record" {
		name := quotaRecord(h, &ledger, opts)
		raw := jsonx.Encode(ledger)
		if err := proofWrite(h, path, base, prettyJSON(raw)+"\n"); err != nil {
			return 0, "", err
		}
		if opts.JSON {
			return 0, quotaJSON(raw), nil
		}
		return 0, "quota recorded for " + name, nil
	}
	next := quotaFailover(h, &ledger, target)
	if err := proofWrite(h, path, base, prettyJSON(jsonx.Encode(ledger))+"\n"); err != nil {
		return 0, "", err
	}
	switched := next != nil
	var code2 byte
	if switched {
		code2 = 0
	} else {
		code2 = 1
	}
	if !opts.JSON {
		return code2, "quota failover: switched=" + strconv.FormatBool(switched) + " active=" + ledger.ActiveProvider, nil
	}
	result := QuotaSwitch{Switched: switched, From: target, To: next, ActiveProvider: ledger.ActiveProvider}
	return code2, quotaJSON(jsonx.Encode(result)), nil
}

func quotaLedgerCLI(h *Host, cmd string, args []string) (byte, error) {
	opts, err := quotaLedgerArgs(cmd, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	code, output, err := quotaLedgerRun(h, cmd, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("quota " + cmd + ": " + failure.Message)
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	return code, nil
}
