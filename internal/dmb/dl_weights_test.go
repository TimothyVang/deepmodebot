package dmb

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_DlWeights_CheckpointHalfConversionPreservesZeroSubnormalsInfinityAndNaNPayloads(t *testing.T) {
	if math.Float32bits(dlHalf(0x8000)) != 0x80000000 {
		t.Fatal("assert failed: math.Float32bits(dlHalf(0x8000)) != 0x80000000")
	}
	if math.Float32bits(dlHalf(1)) != 0x33800000 {
		t.Fatal("assert failed: math.Float32bits(dlHalf(1)) != 0x33800000")
	}
	if math.Float32bits(dlHalf(0x03ff)) != 0x387fc000 {
		t.Fatal("assert failed: math.Float32bits(dlHalf(0x03ff)) != 0x387fc000")
	}
	if math.Float32bits(dlHalf(0x0400)) != 0x38800000 {
		t.Fatal("assert failed: math.Float32bits(dlHalf(0x0400)) != 0x38800000")
	}
	if math.Float32bits(dlHalf(0xfc00)) != 0xff800000 {
		t.Fatal("assert failed: math.Float32bits(dlHalf(0xfc00)) != 0xff800000")
	}
	if math.Float32bits(dlHalf(0x7e01)) != 0x7fc02000 {
		t.Fatal("assert failed: math.Float32bits(dlHalf(0x7e01)) != 0x7fc02000")
	}
}

func Test_DlWeights_CheckpointDecodesAllSupportedLittleEndianDtypesAndIgnoresMetadata(t *testing.T) {
	header := `{"__metadata__":{"format":"pt"},"f":{"dtype":"F32","shape":[1,1],"data_offsets":[0,4]},"d":{"dtype":"F64","shape":[],"data_offsets":[4,12]},"h":{"dtype":"F16","shape":[1],"data_offsets":[12,14]},"b":{"dtype":"BF16","shape":[1],"data_offsets":[14,16]},"i":{"dtype":"I32","shape":[1],"data_offsets":[16,20]},"l":{"dtype":"I64","shape":[1],"data_offsets":[20,28]}}`
	bytesValue := []byte(nil)
	bytesValue = binary.LittleEndian.AppendUint64(bytesValue, uint64(len(header)))
	bytesValue = append(bytesValue, []byte(header)...)
	bytesValue = binary.LittleEndian.AppendUint32(bytesValue, 0x3f800000)
	bytesValue = binary.LittleEndian.AppendUint64(bytesValue, uint64(0x4000000000000000))
	bytesValue = binary.LittleEndian.AppendUint16(bytesValue, 0xc200)
	bytesValue = binary.LittleEndian.AppendUint16(bytesValue, 0x4080)
	bytesValue = binary.LittleEndian.AppendUint32(bytesValue, 0xfffffffb)
	bytesValue = binary.LittleEndian.AppendUint64(bytesValue, uint64(0xfffffffffffffffa))
	data, err := dlSafetensors(bytesValue)
	if err != nil {
		t.Fatal(err)
	}
	if data.Len() != 6 {
		t.Fatal("assert failed: data.Len() != 6")
	}
	v, ok := data.GetClone("f")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.Shape, []int{1, 1}) {
		t.Fatal("assert failed: !rt.Equal(v.Shape, []int{1, 1})")
	}
	v2, ok2 := data.GetClone("f")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Data[0] != 1.0 {
		t.Fatal("assert failed: v2.Data[0] != 1.0")
	}
	v3, ok3 := data.GetClone("d")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if len(v3.Shape) != 0 {
		t.Fatal("assert failed: len(v3.Shape) != 0")
	}
	v4, ok4 := data.GetClone("d")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v4.Data[0] != 2.0 {
		t.Fatal("assert failed: v4.Data[0] != 2.0")
	}
	v5, ok5 := data.GetClone("h")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v5.Data[0] != -3.0 {
		t.Fatal("assert failed: v5.Data[0] != -3.0")
	}
	v6, ok6 := data.GetClone("b")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if v6.Data[0] != 4.0 {
		t.Fatal("assert failed: v6.Data[0] != 4.0")
	}
	v7, ok7 := data.GetClone("i")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if v7.Data[0] != -5.0 {
		t.Fatal("assert failed: v7.Data[0] != -5.0")
	}
	v8, ok8 := data.GetClone("l")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	if v8.Data[0] != -6.0 {
		t.Fatal("assert failed: v8.Data[0] != -6.0")
	}
}

func Test_DlWeights_CheckpointValidatesSafetensorsBoundsAndRejectsOverflowingProductsBeforeAllocation(t *testing.T) {
	bytesValue := []byte(nil)
	bytesValue = binary.LittleEndian.AppendUint64(bytesValue, uint64(math.MaxInt))
	result := rt.Try(dlSafetensors(bytesValue))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "safetensors header length overflow") {
		t.Fatal("assert failed: !(ok && failure.Message == \"safetensors header length overflow\")")
	}
	meta, err := jsonx.Parse(`{"dtype":"F32","shape":[18446744073709551615,2],"data_offsets":[0,0]}`)
	if err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(dlSafeEntry("x", meta, 0, bytesValue))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "shape element count overflow for x") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"shape element count overflow for x\")")
	}
	reversed, err := jsonx.Parse(`{"dtype":"F32","shape":[1],"data_offsets":[4,1]}`)
	if err != nil {
		t.Fatal(err)
	}
	result3 := rt.Try(dlSafeEntry("x", reversed, 0, bytesValue))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "data_offsets out of bounds for x") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"data_offsets out of bounds for x\")")
	}
	invalid, err := jsonx.Parse(`{"dtype":"F32","shape":[1,2],"data_offsets":[0,4]}`)
	if err != nil {
		t.Fatal(err)
	}
	result4 := rt.Try(dlSafeEntry("x", invalid, 0, bytesValue))
	if result4.Err == nil {
		t.Fatal("assert failed: result4.Err == nil")
	}
	failure4, ok4 := result4.Err.(UsageError)
	if !(ok4 && failure4.Message == "tensor x byte length 4 does not match shape [1, 2] * 4 (8)") {
		t.Fatal("assert failed: !(ok4 && failure4.Message == \"tensor x byte length 4 does not match shape [1, 2] * 4 (8)\")")
	}
}

func Test_DlWeights_CheckpointJSONHandlesScalarMatrixAndEmptyShapesAndRejectsRaggedData(t *testing.T) {
	data, err := dlJSONWeights(`{"n":3.5,"x":[[1,2],[3,4]],"empty":[[],[]]}`, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	v, ok := data.GetClone("n")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if len(v.Shape) != 0 {
		t.Fatal("assert failed: len(v.Shape) != 0")
	}
	v2, ok2 := data.GetClone("n")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Data[0] != 3.5 {
		t.Fatal("assert failed: v2.Data[0] != 3.5")
	}
	v3, ok3 := data.GetClone("x")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.Shape, []int{2, 2}) {
		t.Fatal("assert failed: !rt.Equal(v3.Shape, []int{2, 2})")
	}
	v4, ok4 := data.GetClone("x")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.Data, []float32{1.0, 2.0, 3.0, 4.0}) {
		t.Fatal("assert failed: !rt.Equal(v4.Data, []float32{1.0, 2.0, 3.0, 4.0})")
	}
	v5, ok5 := data.GetClone("empty")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.Shape, []int{2, 0}) {
		t.Fatal("assert failed: !rt.Equal(v5.Shape, []int{2, 0})")
	}
	v6, ok6 := data.GetClone("empty")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if len(v6.Data) != 0 {
		t.Fatal("assert failed: len(v6.Data) != 0")
	}
	result := rt.Try(dlJSONWeights("{\"x\":[[1,2],[3]]}", "fixture"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok7 := result.Err.(UsageError)
	if !(ok7 && failure.Message == "ragged JSON tensor: shape [2, 2] expects 4 values, got 3") {
		t.Fatal("assert failed: !(ok7 && failure.Message == \"ragged JSON tensor: shape [2, 2] expects 4 values, got 3\")")
	}
	result2 := rt.Try(dlJSONWeights("{\"x\":[false]}", "fixture"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok8 := result2.Err.(UsageError)
	if !(ok8 && failure2.Message == "non-numeric element in JSON tensor") {
		t.Fatal("assert failed: !(ok8 && failure2.Message == \"non-numeric element in JSON tensor\")")
	}
}

func Test_DlWeights_CheckpointDirectoryMergesSortedShardsSkipsConfigAndInvalidJSONAndPropagatesSafetensorsFailures(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/weights"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/weights/config.json", "{\"hidden\":1}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/weights/b.json", "{\"x\":2}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/weights/a.json", `{"x":1,"y":3}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/weights/invalid.json", "["); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/weights/extra.JSON", "{\"x\":9}"); err != nil {
		t.Fatal(err)
	}
	data, err := dlLoadWeights(h, "/weights")
	if err != nil {
		t.Fatal(err)
	}
	if data.Len() != 2 {
		t.Fatal("assert failed: data.Len() != 2")
	}
	v, ok := data.GetClone("x")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Data[0] != 2.0 {
		t.Fatal("assert failed: v.Data[0] != 2.0")
	}
	v2, err := dlLoadWeights(h, "/weights/extra.JSON")
	if err != nil {
		t.Fatal(err)
	}
	v3, ok2 := v2.GetClone("x")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Data[0] != 9.0 {
		t.Fatal("assert failed: v3.Data[0] != 9.0")
	}
	if err := h.Fs.Write("/weights/bad.safetensors", []byte{0, 1, 2}); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(dlLoadWeights(h, "/weights"))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok3 := result.Err.(UsageError)
	if !(ok3 && failure.Message == "safetensors file too short") {
		t.Fatal("assert failed: !(ok3 && failure.Message == \"safetensors file too short\")")
	}
}
