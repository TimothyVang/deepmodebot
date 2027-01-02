package dmb

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type DlMeasurement struct {
	Mean      float64
	Deviation float64
	Absmax    float64
	ZeroPct   float64
	L2Norm    float64
	Rank      *float64
}

func dlMeasure(tensor DlTensor, ranks bool) DlMeasurement {
	stats := DlMeasurement{}
	if ranks && len(tensor.Shape) == 2 && tensor.Shape[0] <= 1024 && tensor.Shape[1] <= 1024 {
		if result := rt.Try(dlEffRank(tensor)); result.Err == nil {
			stats.Rank = new(result.Value)
		}
	}
	if len(tensor.Data) == 0 {
		return stats
	}
	count := float64(len(tensor.Data))
	zeros := 0
	var sum float64
	var norm float64
	for _, value := range tensor.Data {
		x := float64(value)
		sum += x
		norm += x * x
		if x == 0.0 {
			zeros++
		}
		if math.Abs(x) > stats.Absmax {
			stats.Absmax = math.Abs(x)
		}
	}
	stats.Mean = sum / count
	stats.ZeroPct = 100.0 * float64(zeros) / count
	stats.L2Norm = math.Sqrt(norm)
	var variance float64
	for _, value2 := range tensor.Data {
		delta := float64(value2) - stats.Mean
		variance += delta * delta
	}
	stats.Deviation = math.Sqrt(variance / count)
	return stats
}

func dlSha16(tensor DlTensor) string {
	hash := sha256.New()
	chunk := []byte(nil)
	for _, value := range tensor.Data {
		chunk = binary.LittleEndian.AppendUint32(chunk, math.Float32bits(value))
		if len(chunk) == 65536 {
			hash.Write(chunk)
			chunk = chunk[:0]
		}
	}
	hash.Write(chunk)
	hexValue := hex.EncodeToString(hash.Sum(nil))
	return hexValue[:16]
}

func dlWeightJSON(name string, tensor DlTensor, stats DlMeasurement) jsonx.Value {
	var er jsonx.Value
	if stats.Rank != nil {
		er = dlReal(*stats.Rank)
	} else {
		er = jsonx.Value{}
	}
	shape, err := jsonx.Parse(jsonx.Encode(tensor.Shape))
	if err != nil {
		shape = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(name)}, rt.Tuple2[string, jsonx.Value]{A: "shape", B: shape}, rt.Tuple2[string, jsonx.Value]{A: "size", B: cockpitNum(len(tensor.Data))}, rt.Tuple2[string, jsonx.Value]{A: "mean", B: dlReal(stats.Mean)}, rt.Tuple2[string, jsonx.Value]{A: "std", B: dlReal(stats.Deviation)}, rt.Tuple2[string, jsonx.Value]{A: "absmax", B: dlReal(stats.Absmax)}, rt.Tuple2[string, jsonx.Value]{A: "zero_pct", B: dlReal(stats.ZeroPct)}, rt.Tuple2[string, jsonx.Value]{A: "eff_rank", B: er}, rt.Tuple2[string, jsonx.Value]{A: "sha16", B: cockpitStr(dlSha16(tensor))}})
}

func dlWeightLine(fields []string) string {
	widths := []int{48, 16, 9, 9, 9, 6, 8}
	var line strings.Builder
	for i := range len(fields) {
		lenValue := utf8.RuneCountInString(fields[i])
		var pad string
		if lenValue >= widths[i] {
			pad = ""
		} else {
			pad = strings.Repeat(" ", widths[i]-lenValue)
		}
		if i != 0 {
			line.WriteString(" ")
			line.WriteString(pad)
		}
		line.WriteString(fields[i])
		if i == 0 {
			line.WriteString(pad)
		}
	}
	return line.String()
}

func dlWeightText(name string, tensor DlTensor, stats DlMeasurement) string {
	var dims []string
	for _, dim := range tensor.Shape {
		dims = append(dims, strconv.Itoa(dim))
	}
	shape := strings.Join(dims, ", ")
	var er string
	if stats.Rank != nil {
		er = rt.Fixed(*stats.Rank, 1)
	} else {
		er = ""
	}
	return dlWeightLine([]string{firstChars(name, 48), "(" + shape + ")", rt.Fixed(stats.Mean, 4), rt.Fixed(stats.Deviation, 4), rt.Fixed(stats.Absmax, 4), rt.Fixed(stats.ZeroPct, 1), er})
}

func dlInspectReport(weights rt.Map[string, DlTensor], ranks, json bool) string {
	names := slices.Clone(weights.Keys())
	rt.Sort(names)
	lines := []string{dlWeightLine([]string{"name", "shape", "mean", "std", "absmax", "zero%", "effrank"})}
	var rows []jsonx.Value
	total := 0
	for _, name := range names {
		found := weights.Lookup(name)
		if found == nil {
			continue
		}
		tensor := *found
		stats := dlMeasure(tensor, ranks)
		if json {
			rows = append(rows, dlWeightJSON(name, tensor, stats))
		} else {
			lines = append(lines, dlWeightText(name, tensor, stats))
			total += len(tensor.Data)
		}
	}
	if json {
		return prettyJSON(orderedJSON(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tensors", B: tourRows(rows)}})))
	}
	lines = append(lines, "total parameters: "+strconv.Itoa(total))
	return strings.Join(lines, "\n")
}

func dlInspectCLI(h *Host, args []string) (byte, error) {
	target := ""
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-") && target == "" {
			target = arg
		}
	}
	if target == "" {
		h.Stdio.Eprintln("dl wsp inspect: missing checkpoint path")
		return 2, nil
	}
	weights, err := dlLoadWeights(h, target)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dl wsp inspect: " + failure.Message)
		return 1, nil
	}
	report := dlInspectReport(weights, !slices.Contains(args, "--no-ranks"), slices.Contains(args, "--json"))
	if err := h.Stdio.Write([]byte(report + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
