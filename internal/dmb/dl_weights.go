package dmb

import (
	"encoding/binary"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type DlTensor struct {
	Shape []int
	Data  []float32
}

func dlShapeText(shape []int) string {
	var dims []string
	for _, dim := range shape {
		dims = append(dims, strconv.Itoa(dim))
	}
	return "[" + strings.Join(dims, ", ") + "]"
}

func dlElements(shape []int, problem string) (int, error) {
	total := 1
	for _, dim := range shape {
		if dim != 0 && total > math.MaxInt/dim {
			return 0, UsageError{Message: problem}
		}
		total *= dim
	}
	return total, nil
}

func dlSafeOffsets(name string, meta jsonx.Value, base, size int) (int, int, error) {
	v, _ := meta.Get("data_offsets")
	if !v.IsList() {
		return 0, 0, UsageError{Message: "missing data_offsets for " + name}
	}
	items := v.Items()
	if len(items) != 2 {
		return 0, 0, UsageError{Message: "invalid data_offsets for " + name}
	}
	found := items[0].AsInt()
	if found == nil {
		return 0, 0, UsageError{Message: "non-u64 start data_offset for " + name}
	}
	start := *found
	found2 := items[1].AsInt()
	if found2 == nil {
		return 0, 0, UsageError{Message: "non-u64 end data_offset for " + name}
	}
	end := *found2
	if start > math.MaxInt-base {
		return 0, 0, UsageError{Message: "data_offset start addition overflow for " + name}
	}
	if end > math.MaxInt-base {
		return 0, 0, UsageError{Message: "data_offset end addition overflow for " + name}
	}
	if base+end > size || start > end {
		return 0, 0, UsageError{Message: "data_offsets out of bounds for " + name}
	}
	return base + start, base + end, nil
}

// Preserve signed zeros and NaN payload bits when widening the half significand.
func dlHalf(bits uint16) float32 {
	value := uint32(bits)
	sign := value & 0x8000 << 16
	exp := value >> 10 & 31
	frac := value & 1023
	if exp == 31 {
		return math.Float32frombits(sign | 0x7f800000 | frac<<13)
	}
	if exp == 0 {
		if frac == 0 {
			return math.Float32frombits(sign)
		}
		exp = 1
		for frac&1024 == 0 {
			frac = frac << 1
			exp++
		}
		exp = 114 - exp
		frac = frac & 1023
	} else {
		exp += 112
	}
	return math.Float32frombits(sign | exp<<23 | frac<<13)
}

func dlDecodeValues(dtype string, bytesValue []byte, count int) []float32 {
	values := make([]float32, 0, count)
	switch dtype {
	case "F32":
		for i := range count {
			values = append(values, math.Float32frombits(binary.LittleEndian.Uint32(bytesValue[(i*4):])))
		}
	case "F64":
		for i := range count {
			values = append(values, float32(math.Float64frombits(uint64(int(binary.LittleEndian.Uint64(bytesValue[(i*8):]))))))
		}
	case "F16":
		for i := range count {
			values = append(values, dlHalf(binary.LittleEndian.Uint16(bytesValue[(i*2):])))
		}
	case "BF16":
		for i := range count {
			values = append(values, math.Float32frombits(uint32(binary.LittleEndian.Uint16(bytesValue[(i*2):]))<<16))
		}
	case "I32":
		for i := range count {
			values = append(values, float32(int32(binary.LittleEndian.Uint32(bytesValue[(i*4):]))))
		}
	case "I64":
		for i := range count {
			values = append(values, float32(int64(binary.LittleEndian.Uint64(bytesValue[(i*8):]))))
		}
	default:
	}
	return values
}

func dlSafeEntry(name string, meta jsonx.Value, base int, bytesValue []byte) (DlTensor, error) {
	dtype := boardDisplay(meta, "dtype", "")
	var width int
	switch dtype {
	case "F16", "BF16":
		width = 2
	case "F32", "I32":
		width = 4
	case "F64", "I64":
		width = 8
	default:
		return DlTensor{}, UsageError{Message: "unsupported safetensors dtype " + simDebug(dtype) + " for " + name}
	}
	v, _ := meta.Get("shape")
	if !v.IsList() {
		return DlTensor{}, UsageError{Message: "missing or invalid shape array for " + name}
	}
	items := v.Items()
	var shape []int
	for i := range len(items) {
		found := items[i].AsInt()
		if found == nil {
			return DlTensor{}, UsageError{Message: "non-u64 shape dimension " + items[i].Encode() + " for " + name}
		}
		shape = append(shape, *found)
	}
	count, err := dlElements(shape, "shape element count overflow for "+name)
	if err != nil {
		return DlTensor{}, err
	}
	if count > math.MaxInt/width {
		return DlTensor{}, UsageError{Message: "tensor byte length overflow for " + name}
	}
	expected := count * width
	start, end, err := dlSafeOffsets(name, meta, base, len(bytesValue))
	if err != nil {
		return DlTensor{}, err
	}
	if end-start != expected {
		return DlTensor{}, UsageError{Message: "tensor " + name + " byte length " + strconv.Itoa(end-start) + " does not match shape " + dlShapeText(shape) + " * " + strconv.Itoa(width) + " (" + strconv.Itoa(expected) + ")"}
	}
	return DlTensor{Shape: shape, Data: dlDecodeValues(dtype, bytesValue[start:end], count)}, nil
}

func dlSafetensors(bytesValue []byte) (rt.Map[string, DlTensor], error) {
	if len(bytesValue) < 8 {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "safetensors file too short"}
	}
	length := int(binary.LittleEndian.Uint64(bytesValue[0:]))
	if length > math.MaxInt-8 {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "safetensors header length overflow"}
	}
	base := length + 8
	if base > len(bytesValue) {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "safetensors header exceeds file length"}
	}
	text, err := rt.Text(bytesValue[8:base])
	if err != nil {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "invalid safetensors JSON header: invalid UTF-8"}
	}
	header, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return rt.Map[string, DlTensor]{}, UsageError{Message: "invalid safetensors JSON header: " + guardJSONError(text, bad)}
	}
	if !header.IsObject() {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "safetensors header is not a JSON object"}
	}
	var weights rt.Map[string, DlTensor]
	for _, name := range ompKeys(header) {
		if name == "__metadata__" {
			continue
		}
		v, _ := header.Get(name)
		tensor, err := dlSafeEntry(name, v, base, bytesValue)
		if err != nil {
			return rt.Map[string, DlTensor]{}, err
		}
		weights.Insert(name, tensor)
	}
	return weights, nil
}

// Infer dimensions from the first child only, then compare the flattened
// element count with the inferred shape, matching the original JSON reader.
func dlFlatten(item jsonx.Value, first bool, tensor *DlTensor) error {
	if item.IsList() {
		items := item.Items()

		if first {
			tensor.Shape = append(tensor.Shape, len(items))
		}
		for i := range len(items) {
			if err := dlFlatten(items[i], first && i == 0, tensor); err != nil {
				return err
			}
		}
	} else {
		found := item.AsFloat()
		if found == nil {
			return UsageError{Message: "non-numeric element in JSON tensor"}
		}
		number := *found
		tensor.Data = append(tensor.Data, float32(number))
	}
	return nil
}

func dlJSONWeights(text, path string) (rt.Map[string, DlTensor], error) {
	object, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return rt.Map[string, DlTensor]{}, UsageError{Message: "invalid JSON " + path + ": " + guardJSONError(text, bad)}
	}
	if !object.IsObject() {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "weight JSON must be an object mapping names to arrays"}
	}
	var weights rt.Map[string, DlTensor]
	for _, name := range ompKeys(object) {
		tensor := DlTensor{Shape: []int{}, Data: []float32{}}
		found := object.Lookup(name)
		if found == nil {
			continue
		}
		if err := dlFlatten(*found, true, &tensor); err != nil {
			return rt.Map[string, DlTensor]{}, err
		}
		label := dlShapeText(tensor.Shape)
		expected, err := dlElements(tensor.Shape, "JSON tensor shape overflow: "+label)
		if err != nil {
			return rt.Map[string, DlTensor]{}, err
		}
		if expected != len(tensor.Data) {
			return rt.Map[string, DlTensor]{}, UsageError{Message: "ragged JSON tensor: shape " + label + " expects " + strconv.Itoa(expected) + " values, got " + strconv.Itoa(len(tensor.Data))}
		}
		weights.Insert(name, tensor)
	}
	return weights, nil
}

func dlWeightFile(h *Host, path, ext string) (rt.Map[string, DlTensor], error) {
	if ext != "safetensors" && ext != "json" {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "unsupported checkpoint format: " + path}
	}
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return rt.Map[string, DlTensor]{}, UsageError{Message: "failed reading " + path + ": " + gateMapError(failure.Kind)}
	}
	if ext == "safetensors" {
		v, err := dlSafetensors(bytesValue)
		if err != nil {
			return rt.Map[string, DlTensor]{}, err
		}
		return v, nil
	}
	text, err := rt.Text(bytesValue)
	if err != nil {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "failed reading " + path + ": stream did not contain valid UTF-8"}
	}
	v2, err := dlJSONWeights(text, path)
	if err != nil {
		return rt.Map[string, DlTensor]{}, err
	}
	return v2, nil
}

func dlWeightPath(h *Host, path string, parents []string) (rt.Map[string, DlTensor], error) {
	if !wsIsDir(h, path) {
		v, _ := rt.Extension(path)
		v2, err := dlWeightFile(h, path, rt.AsciiLower(v))
		if err != nil {
			return rt.Map[string, DlTensor]{}, err
		}
		return v2, nil
	}
	parent := wsKey(wsReal(h, path))
	if slices.Contains(parents, parent) {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "recursive checkpoint directory: " + path}
	}
	chain := slices.Clone(parents)
	chain = append(chain, parent)
	entries, err := h.Fs.List(path)
	if err != nil {
		failure := err.(sys.IoError)
		return rt.Map[string, DlTensor]{}, UsageError{Message: "cannot read dir " + path + ": " + gateMapError(failure.Kind)}
	}
	var names []string
	for _, entry := range entries {
		if entry.Name == "config.json" {
			continue
		}
		ext, _ := rt.Extension(entry.Name)
		if ext == "safetensors" || ext == "json" {
			names = append(names, entry.Name)
		}
	}
	rt.Sort(names)
	var weights rt.Map[string, DlTensor]
	for _, name := range names {
		file := nativeJoin(path, name)
		var shard rt.Map[string, DlTensor]
		if strings.HasSuffix(name, ".json") {
			v, err := dlWeightPath(h, file, chain)
			if err != nil {
				continue
			}
			shard = v
		} else {
			v, err := dlWeightFile(h, file, "safetensors")
			if err != nil {
				return rt.Map[string, DlTensor]{}, err
			}
			shard = v
		}
		for _, key := range slices.Clone(shard.Keys()) {
			found := shard.Remove(key)
			if found == nil {
				continue
			}
			weights.Insert(key, *found)
		}
	}
	if weights.Len() == 0 {
		return rt.Map[string, DlTensor]{}, UsageError{Message: "no .safetensors or weight .json files in " + path}
	}
	return weights, nil
}

func dlLoadWeights(h *Host, path string) (rt.Map[string, DlTensor], error) {
	v, err := dlWeightPath(h, path, []string{})
	if err != nil {
		return rt.Map[string, DlTensor]{}, err
	}
	return v, nil
}
