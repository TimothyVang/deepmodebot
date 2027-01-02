package dmb

import (
	"math"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type ImpactSum struct {
	Total      float64
	Correction float64
}

type ImpactBucket struct {
	Count     int
	Predicted ImpactSum
	Passed    int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ImpactBucket) SetDefaults() {
	v.Predicted = ImpactSum{}
}

func impactAdd(sum *ImpactSum, value float64) {
	next := sum.Total + value
	var v float64
	if math.Abs(sum.Total) >= math.Abs(value) {
		v = sum.Total - next + value
	} else {
		v = value - next + sum.Total
	}
	sum.Correction += v
	sum.Total = next
}

func impactProbability(row jsonx.Value) (float64, error) {
	v, _ := row.Get("confidence")
	value := rt.Or(v.AsFloat(), -1.0)
	if !rt.IsFinite(value) || value < 0.0 || value > 1.0 {
		return 0, UsageError{Message: "confidence must be a probability"}
	}
	return value, nil
}

func impactCalibration(rows []jsonx.Value) (jsonx.Value, error) {
	buckets := rt.Filled[ImpactBucket](10, ImpactBucket{Predicted: ImpactSum{}})
	covered := 0
	squared := ImpactSum{}
	for _, row := range rows {
		if !row.IsObject() {
			return jsonx.Value{}, UsageError{Message: "expected a calibration row object"}
		}
		v, _ := row.Get("confidence")
		if v.IsNull() {
			continue
		}
		status, ok2 := row.Get("status")
		if !ok2 {
			return jsonx.Value{}, UsageError{Message: "missing calibration status"}
		}
		var passed int
		subject := rt.Or(status.AsString(), "")
		switch subject {
		case "passed":
			passed = 1
		case "failed":
			passed = 0
		default:
			continue
		}
		predicted, err := impactProbability(row)
		if err != nil {
			return jsonx.Value{}, err
		}
		index := min(int(predicted*10.0), 9)
		buckets[index].Count++
		impactAdd(&buckets[index].Predicted, predicted)
		buckets[index].Passed += passed
		covered++
		errorValue := predicted - float64(passed)
		impactAdd(&squared, errorValue*errorValue)
	}
	var weighted float64
	var bins []jsonx.Value
	for i := range len(buckets) {
		bin := buckets[i]
		if bin.Count == 0 {
			continue
		}
		predicted := (bin.Predicted.Total + bin.Predicted.Correction) / float64(bin.Count)
		observed := float64(bin.Passed) / float64(bin.Count)
		weighted += float64(bin.Count) * math.Abs(predicted-observed)
		bins = append(bins, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "count", B: cockpitNum(bin.Count)}, rt.Tuple2[string, jsonx.Value]{A: "lower", B: dlReal(float64(i) / 10.0)}, rt.Tuple2[string, jsonx.Value]{A: "observed", B: dlReal(observed)}, rt.Tuple2[string, jsonx.Value]{A: "predicted", B: dlReal(predicted)}}))
	}
	var brier jsonx.Value
	if covered == 0 {
		brier = jsonx.Value{}
	} else {
		brier = dlReal((squared.Total + squared.Correction) / float64(covered))
	}
	var errorValue jsonx.Value
	if covered == 0 {
		errorValue = jsonx.Value{}
	} else {
		errorValue = dlReal(weighted / float64(covered))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "assigned", B: cockpitNum(len(rows))}, rt.Tuple2[string, jsonx.Value]{A: "bins", B: tourRows(bins)}, rt.Tuple2[string, jsonx.Value]{A: "brier", B: brier}, rt.Tuple2[string, jsonx.Value]{A: "covered", B: cockpitNum(covered)}, rt.Tuple2[string, jsonx.Value]{A: "expected_calibration_error", B: errorValue}}), nil
}

func impactCalibrationRows(value jsonx.Value) (jsonx.Value, error) {
	v, err := impactSummaryArray(value, "expected calibration rows")
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := impactCalibration(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func impactCalibrationPacket(packet jsonx.Value) (jsonx.Value, error) {
	if packet.IsList() {
		v, err := impactCalibrationRows(packet)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	v, _ := packet.Get("cohorts")
	if !v.IsList() {
		return jsonx.Value{}, UsageError{Message: "expected calibration rows or cohorts"}
	}
	items := v.Items()
	var out []jsonx.Value
	for i := range len(items) {
		cohort, err := impactCalibrationRows(items[i])
		if err != nil {
			failure := err.(UsageError)
			return jsonx.Value{}, UsageError{Message: "cohort " + strconv.Itoa(i+1) + ": " + failure.Message}
		}
		out = append(out, cohort)
	}
	return tourRows(out), nil
}
