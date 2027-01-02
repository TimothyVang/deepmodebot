package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func outcomeDisplayScalar(value jsonx.Value) string {
	if value.IsString() {
		text := value.Text()
		return text
	}
	if value.IsNull() {
		return "None"
	}
	if value.IsBool() {
		b := value.Truth()
		if b {
			return "True"
		}
		return "False"
	}
	if !evalInteger(value) {
		if found := value.AsFloat(); found != nil {
			return pythonJSONFloat(*found)
		}
	}
	return orderedJSON(value)
}

func outcomeJudgeField(v jsonx.Value, key string) string {
	v2, _ := v.Get(key)
	return outcomeDisplayScalar(v2)
}

func outcomeJudgeStrings(v jsonx.Value, key string) ([]string, error) {
	data, ok := v.Get(key)
	if !ok {
		return nil, UsageError{Message: "missing field `" + key + "`"}
	}
	v2, err := jsonx.Decode[[]string](data.Encode())
	if err != nil {
		return nil, UsageError{Message: "expected a list of strings for " + key}
	}
	return v2, nil
}

func outcomeJudgeBlock(reply string) (string, error) {
	pos := 0
	last := ""
	for pos < len(reply) {
		start, ok := rt.FindFrom(reply, "```json", pos)
		if !ok {
			break
		}
		pos = start + 7
		body := rt.TrimStart(reply[pos:len(reply)])
		if !strings.HasPrefix(body, "{") {
			continue
		}
		end := pos
		for end < len(reply) {
			fence, ok2 := rt.FindFrom(reply, "```", end)
			if !ok2 {
				break
			}
			chunk := rt.Trim(reply[pos:fence])
			if strings.HasSuffix(chunk, "}") {
				last = chunk
				pos = fence + 3
				break
			}
			end = fence + 1
		}
	}
	if last == "" {
		return "", UsageError{Message: "no fenced json block in the reply"}
	}
	return last, nil
}

func outcomeJudgeParse(reply string, letters []string, count int) (jsonx.Value, error) {
	raw, err := outcomeJudgeBlock(reply)
	if err != nil {
		return jsonx.Value{}, err
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		errValue := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: "json does not parse: " + guardJSONError(raw, errValue)}
	}
	if !data.IsObject() {
		return jsonx.Value{}, UsageError{Message: "json is not an object"}
	}
	var result rt.Map[string, jsonx.Value]
	for _, letter := range letters {
		entry, _ := data.Get(letter)
		scores, _ := entry.Get("scores")
		row := rulesRows(entry, "scores")
		if !scores.IsList() || len(row) != count {
			return jsonx.Value{}, UsageError{Message: letter + ": needs a list of " + strconv.Itoa(count) + " scores, got " + orderedJSON(scores)}
		}
		var cells []jsonx.Value
		total := 0
		for _, score := range row {
			number := rt.Or(score.AsFloat(), -1.0)
			if number != 0.0 && number != 1.0 && number != 2.0 {
				return jsonx.Value{}, UsageError{Message: letter + ": every score must be 0, 1 or 2, got " + orderedJSON(scores)}
			}
			total += int(number)
			cells = append(cells, cockpitNum(int(number)))
		}
		var notes string
		v, v2 := entry.Get("notes")
		if result2 := rt.TryOK(v, v2, rt.NotFound{}); result2.Err == nil {
			notes = outcomeDisplayScalar(result2.Value)
		} else {
			notes = ""
		}
		result.Insert(letter, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "scores", B: tourRows(cells)}, rt.Tuple2[string, jsonx.Value]{A: "total", B: cockpitNum(total)}, rt.Tuple2[string, jsonx.Value]{A: "notes", B: cockpitStr(notes)}}))
	}
	return rulesObj(result), nil
}

func outcomeJudgeRanks(values []int64) []float64 {
	order := slices.Clone(values)
	rt.Sort(order)
	var rank rt.Map[int64, float64]
	start := 0
	for start < len(order) {
		end := start + 1
		for end < len(order) && order[end] == order[start] {
			end++
		}
		rank.Insert(order[start], float64(start+end+1)/2.0)
		start = end
	}
	var result []float64
	for _, value := range values {
		v, _ := rank.Get(value)
		result = append(result, v)
	}
	return result
}

func outcomeJudgeReal(number float64) jsonx.Value {
	v, err := jsonx.Parse(pythonJSONFloat(number))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func outcomeJudgeRound(value float64, digits int) jsonx.Value {
	rounded, err := rt.ParseFloat(rt.Fixed(value, digits))
	if err != nil {
		rounded = value
	}
	return outcomeJudgeReal(rounded)
}

func outcomeJudgeSpearman(first, second []int64) jsonx.Value {
	a := outcomeJudgeRanks(first)
	b := outcomeJudgeRanks(second)
	mean := (float64(len(a)) + 1.0) / 2.0
	var covariance float64
	var aa float64
	var bb float64
	for i := range len(a) {
		x := a[i] - mean
		y := b[i] - mean
		covariance += x * y
		aa += x * x
		bb += y * y
	}
	spread := math.Sqrt(aa * bb)
	if spread == 0.0 {
		return jsonx.Value{}
	}
	return outcomeJudgeRound(covariance/spread, 3)
}

type OutcomeJudgeScore struct {
	Scores []byte `json:"scores,required"`
	Total  int64  `json:"total,required"`
}

func outcomeJudgeReadScore(data jsonx.Value, letter string) (OutcomeJudgeScore, error) {
	row, _ := data.Get(letter)
	v, err := jsonx.Decode[OutcomeJudgeScore](row.Encode())
	if err != nil {
		return OutcomeJudgeScore{}, UsageError{Message: letter + ": invalid score"}
	}
	return v, nil
}

func outcomeJudgeAgreement(first, second jsonx.Value, letters []string) (jsonx.Value, error) {
	cells := 0
	exact := 0
	near := 0
	var difference float64
	var firstTotals []int64
	var secondTotals []int64
	for _, letter := range letters {
		a, err := outcomeJudgeReadScore(first, letter)
		if err != nil {
			return jsonx.Value{}, err
		}
		b, err := outcomeJudgeReadScore(second, letter)
		if err != nil {
			return jsonx.Value{}, err
		}
		if len(a.Scores) != len(b.Scores) {
			return jsonx.Value{}, UsageError{Message: letter + ": score lengths differ"}
		}
		for i := range len(a.Scores) {
			delta := int64(a.Scores[i]) - int64(b.Scores[i])
			cells++
			if delta == 0 {
				exact++
			}
			if delta >= -1 && delta <= 1 {
				near++
			}
		}
		firstTotals = append(firstTotals, a.Total)
		secondTotals = append(secondTotals, b.Total)
		if a.Total < 0 == (b.Total < 0) {
			difference += math.Abs(float64(a.Total - b.Total))
		} else {
			difference += math.Abs(float64(a.Total) - float64(b.Total))
		}
	}
	if cells == 0 {
		return jsonx.Value{}, UsageError{Message: "agreement requires at least one score cell"}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "exact_cells", B: outcomeJudgeRound(float64(exact)/float64(cells), 3)}, rt.Tuple2[string, jsonx.Value]{A: "within_one_cells", B: outcomeJudgeRound(float64(near)/float64(cells), 3)}, rt.Tuple2[string, jsonx.Value]{A: "mean_abs_total_diff", B: outcomeJudgeRound(difference/float64(len(letters)), 2)}, rt.Tuple2[string, jsonx.Value]{A: "spearman_totals", B: outcomeJudgeSpearman(firstTotals, secondTotals)}}), nil
}

func outcomeJudgeExecution(row jsonx.Value) bool {
	specs, _ := row.Get("specs_after")
	ok3 := mcpBool(row, "process_finished")
	if ok3 {
		v, _ := row.Get("exit")
		ok3 = rt.Equal(v.AsFloat(), new(float64(0.0)))
	}
	ok5 := ok3
	if ok5 {
		v2, _ := row.Get("contaminated")
		ok5 = rt.Equal(v2.AsBool(), new(false))
	}
	ok7 := ok5
	if ok7 {
		v3, _ := row.Get("hidden")
		ok7 = mcpBool(v3, "approved")
	}
	ok9 := ok7 && mcpBool(specs, "valid")
	if ok9 {
		v4, _ := specs.Get("fail")
		ok9 = rt.Equal(v4.AsFloat(), new(float64(0.0)))
	}
	ok11 := ok9
	if ok11 {
		v5, _ := specs.Get("pass")
		ok11 = rt.Or(v5.AsFloat(), 0.0) > 0.0
	}
	return ok11
}

func outcomeJudgeCounts(key, measurements jsonx.Value) (int, int, error) {
	candidates, _ := key.Get("candidates")
	if !candidates.IsObject() {
		return 0, 0, UsageError{Message: "missing candidate assignments"}
	}
	keys := slices.Clone(decisionFields(candidates).Keys())
	approved := 0
	for _, id := range keys {
		v, _ := measurements.Get(id)
		if outcomeJudgeExecution(v) {
			approved++
		}
	}
	return len(keys), approved, nil
}

func outcomeJudgeVerdict(packet jsonx.Value) (jsonx.Value, error) {
	meta, _ := packet.Get("meta")
	hits, _ := packet.Get("hits")
	if !hits.IsList() {
		return jsonx.Value{}, UsageError{Message: "outside paths must be an array"}
	}
	pack, ok3 := meta.Get("pack")
	if !ok3 {
		return jsonx.Value{}, UsageError{Message: "missing judge pack"}
	}
	scores, _ := packet.Get("scores")
	exitCode, _ := meta.Get("exit")
	dirty := !(len(rulesRows(packet, "hits")) == 0)
	eligible := !dirty && rt.Equal(exitCode.AsFloat(), new(float64(0.0))) && !scores.IsNull()
	v, _ := packet.Get("cost")
	v3 := rt.Tuple2[string, jsonx.Value]{A: "cost", B: v}
	v2, _ := packet.Get("models")
	v5 := rt.Tuple2[string, jsonx.Value]{A: "models", B: v2}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "exit", B: exitCode}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "pack", B: pack}
	var v4 jsonx.Value
	if eligible {
		v4 = scores
	} else {
		v4 = jsonx.Value{}
	}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "scores", B: v4}
	v10 := rt.Tuple2[string, jsonx.Value]{A: "raw_scores", B: scores}
	v8, _ := packet.Get("error")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, v5, v6, v7, v9, v10, rt.Tuple2[string, jsonx.Value]{A: "parse_error", B: v8}, rt.Tuple2[string, jsonx.Value]{A: "outside_paths", B: hits}, rt.Tuple2[string, jsonx.Value]{A: "contaminated", B: jsonx.Bool(dirty)}, rt.Tuple2[string, jsonx.Value]{A: "eligible", B: jsonx.Bool(eligible)}}), nil
}

func outcomeJudgeScores(h *Host, args []string) (jsonx.Value, error) {
	if len(args) != 1 || !ciIn([]string{"parse", "agreement", "execution-passed", "execution-summary", "verdict"}, args[0]) {
		return jsonx.Value{}, UsageError{Message: "expected a judge scoring action and a JSON packet on stdin"}
	}
	packet, err := controlPacket(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	if args[0] == "execution-passed" {
		return jsonx.Bool(outcomeJudgeExecution(packet)), nil
	}
	if args[0] == "execution-summary" {
		v, _ := packet.Get("key")
		v2, _ := packet.Get("measurements")
		assigned, approved, err := outcomeJudgeCounts(v, v2)
		if err != nil {
			return jsonx.Value{}, err
		}
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "assigned", B: cockpitNum(assigned)}, rt.Tuple2[string, jsonx.Value]{A: "execution_approved", B: cockpitNum(approved)}}), nil
	}
	if args[0] == "verdict" {
		v3, err := outcomeJudgeVerdict(packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	}
	letters, err := outcomeJudgeStrings(packet, "letters")
	if err != nil {
		return jsonx.Value{}, err
	}
	if args[0] == "agreement" {
		v4, _ := packet.Get("first")
		v5, _ := packet.Get("second")
		v6, err := outcomeJudgeAgreement(v4, v5, letters)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v6, nil
	}
	v7, _ := packet.Get("reply")
	found := v7.AsString()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "expected a reply string"}
	}
	reply := *found
	v8, _ := packet.Get("count")
	found2 := v8.AsInt()
	if found2 == nil {
		return jsonx.Value{}, UsageError{Message: "expected a score count"}
	}
	count := *found2
	subject := rt.Try(outcomeJudgeParse(reply, letters, count))
	if subject.Err == nil {
		return tourRows([]jsonx.Value{subject.Value, jsonx.Value{}}), nil
	}
	errValue := subject.Err.(UsageError)
	return tourRows([]jsonx.Value{jsonx.Value{}, cockpitStr(errValue.Message)}), nil
}
