package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ContractCase struct {
	Input    jsonx.Value
	Expected jsonx.Value
	Repeat   bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ContractCase) SetDefaults() {
	v.Expected = jsonx.Value{}
}

func contractFields(row jsonx.Value, fields []string) error {
	keys := ompKeys(row)
	if !row.IsObject() || len(keys) != len(fields) {
		return UsageError{Message: "expected fields: " + strings.Join(fields, ", ")}
	}
	for _, key := range fields {
		if !slices.Contains(keys, key) {
			return UsageError{Message: "missing contract field " + key}
		}
	}
	return nil
}

func contractRows(row jsonx.Value, key string) ([]jsonx.Value, error) {
	v, _ := row.Get(key)
	v2, err := impactSummaryArray(v, key+" must be an array")
	if err != nil {
		return nil, err
	}
	return v2, nil
}

func contractInteger(value jsonx.Value) (int64, error) {
	if !evalInteger(value) {
		return 0, UsageError{Message: "expected integer boundary"}
	}
	found := value.AsInt64()
	if found == nil {
		return 0, UsageError{Message: "integer boundary out of range"}
	}
	return *found, nil
}

func contractRange(prop jsonx.Value, cases *[]ContractCase) error {
	if err := contractFields(prop, []string{"kind", "min", "max", "invalid"}); err != nil {
		return err
	}
	v, _ := prop.Get("min")
	low, err := contractInteger(v)
	if err != nil {
		return err
	}
	v2, _ := prop.Get("max")
	high, err := contractInteger(v2)
	if err != nil {
		return err
	}
	if low > high || low == int64(math.MinInt64) || high == int64(math.MaxInt64) {
		return UsageError{Message: "invalid integer range"}
	}
	if low <= int64(math.MaxInt64)-252 && high > low+252 {
		return UsageError{Message: "integer range exceeds probe budget"}
	}
	n := low - 1
	for {
		if len(*cases) >= 256 {
			return UsageError{Message: "integer range exceeds probe budget"}
		}
		input, err := jsonx.Parse(strconv.FormatInt(n, 10))
		if err != nil {
			return UsageError{Message: "invalid range"}
		}
		*cases = append(*cases, ContractCase{Input: input, Expected: jsonx.Bool(n >= low && n <= high)})
		if n == high+1 {
			break
		}
		n++
	}
	v3, err := contractRows(prop, "invalid")
	if err != nil {
		return err
	}
	for _, value := range v3 {
		if result := rt.Try(contractInteger(value)); result.Err == nil && low <= result.Value && result.Value <= high {
			return UsageError{Message: "invalid inputs overlap integer range"}
		}
		if len(*cases) >= 256 {
			return UsageError{Message: "invalid inputs exceed probe budget"}
		}
		*cases = append(*cases, ContractCase{Input: value, Expected: jsonx.Bool(false)})
	}
	return nil
}

func contractExamples(spec jsonx.Value) ([]ContractCase, error) {
	var cases []ContractCase
	for _, key := range []string{"examples", "assumptions"} {
		v, err := contractRows(spec, key)
		if err != nil {
			return nil, err
		}
		for _, item := range v {
			if err := contractFields(item, []string{"input", "output"}); err != nil {
				return nil, err
			}
			if len(cases) >= 256 {
				return nil, UsageError{Message: "examples exceed probe budget"}
			}
			v2, _ := item.Get("input")
			v3, _ := item.Get("output")
			cases = append(cases, ContractCase{Input: v2, Expected: v3})
		}
	}
	return cases, nil
}

func contractCases(spec jsonx.Value) ([]string, []ContractCase, error) {
	if err := contractFields(spec, []string{"command", "examples", "assumptions", "properties"}); err != nil {
		return nil, nil, err
	}
	argv, err := outcomeJudgeStrings(spec, "command")
	if err != nil {
		return nil, nil, err
	}
	if len(argv) == 0 {
		return nil, nil, UsageError{Message: "command must be a nonempty argv array"}
	}
	for _, arg := range argv {
		if arg == "" || strings.Contains(arg, "\x00") {
			return nil, nil, UsageError{Message: "invalid program argument"}
		}
	}
	cases, err := contractExamples(spec)
	if err != nil {
		return nil, nil, err
	}
	extra := 0
	v, err := contractRows(spec, "properties")
	if err != nil {
		return nil, nil, err
	}
	for _, prop := range v {
		subject := boardDisplay(prop, "kind", "")
		switch subject {
		case "integer_range":
			if err := contractRange(prop, &cases); err != nil {
				return nil, nil, err
			}
		case "idempotent":
			if err := contractFields(prop, []string{"kind", "inputs"}); err != nil {
				return nil, nil, err
			}
			inputs, err := contractRows(prop, "inputs")
			if err != nil {
				return nil, nil, err
			}
			if len(inputs) == 0 || len(inputs) > 128 {
				return nil, nil, UsageError{Message: "idempotent requires 1..128 inputs"}
			}
			extra += len(inputs)
			for _, input := range inputs {
				cases = append(cases, ContractCase{Input: input, Repeat: true, Expected: jsonx.Value{}})
			}
		default:
			return nil, nil, UsageError{Message: "unknown property kind"}
		}
		if len(cases)+extra > 256 {
			return nil, nil, UsageError{Message: "properties exceed probe budget"}
		}
	}
	if len(cases) == 0 {
		return nil, nil, UsageError{Message: "probe budget must be between 1 and 256 invocations"}
	}
	return argv, cases, nil
}

func contractObserve(h *Host, root string, argv []string, input jsonx.Value) (jsonx.Value, error) {
	cmd := sys.NewCommand(argv[0])
	cmd.Args = slices.Clone(argv[1:len(argv)])
	cmd.Cwd = root
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "program could not produce an observation"}
	}
	out := []byte(nil)
	errValue := []byte(nil)
	raw := impactCanonical(input, false, true)
	if rt.TryUnit(routePump(h, child, raw, h.Clock.Now()+5000000000, &out, &errValue, true, math.MaxInt)).Err != nil {
		child.Abort()
		return jsonx.Value{}, UsageError{Message: "program could not produce an observation"}
	}
	result := rt.Try(child.CloseExit())
	if result.Err != nil {
		return jsonx.Value{}, UsageError{Message: "program failed: " + mutationTail(rt.Lossy(errValue))}
	}
	if !result.Value.Exited() {
		return jsonx.Value{}, UsageError{Message: "program failed: " + mutationTail(rt.Lossy(errValue))}
	}
	if result.Value.Number != 0 {
		return jsonx.Value{}, UsageError{Message: "program failed: " + mutationTail(rt.Lossy(errValue))}
	}
	v, _ := rt.Text(out)
	v2, err := jsonx.Parse(v)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid JSON observation"}
	}
	return v2, nil
}

func contractProbe(h *Host, root string, args []string) error {
	if len(args) != 3 || args[0] != "--trust-programs" {
		return UsageError{Message: "expected --trust-programs SPEC MARKER"}
	}
	v, err := impactReadCorpus(h, args[1])
	if err != nil {
		return err
	}
	argv, cases, err := contractCases(v)
	if err != nil {
		return err
	}
	for _, item := range cases {
		actual, expected, err := func() (jsonx.Value, jsonx.Value, error) {
			first, err := contractObserve(h, root, argv, item.Input)
			if err != nil {
				return jsonx.Value{}, jsonx.Value{}, err
			}
			if item.Repeat {
				v2, err := contractObserve(h, root, argv, first)
				if err != nil {
					return jsonx.Value{}, jsonx.Value{}, err
				}
				return v2, first, nil
			}
			return first, item.Expected, nil
		}()
		if err != nil {
			failure := err.(UsageError)
			if !fileExists(h, args[2]) {
				if err := workflowWriteNew(h, args[2], []byte(failure.Message)); err != nil {
					return err
				}
			}
			return UsageError{Message: failure.Message}
		}
		if impactCanonical(actual, false, false) != impactCanonical(expected, false, false) {
			var v2 string
			if item.Repeat {
				v2 = "idempotence violated"
			} else {
				v2 = "unexpected observation"
			}
			return UsageError{Message: v2}
		}
	}
	return nil
}
