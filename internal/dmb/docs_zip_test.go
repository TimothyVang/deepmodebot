package dmb

import (
	"encoding/binary"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_DocsZip_DocumentZipReadsStoredAndRawDeflateEntriesCheckingCRCAndRepeatedReads(t *testing.T) {
	// Two <ok/> entries. Keep the fixed bytes independent of Blood's compressor.
	bytesValue := []byte(nil)
	if _, err := rt.AppendHex(&bytesValue, "504B030414000000000015129B5DC8444956050000000500000001000000613C6F6B2F3E"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.AppendHex(&bytesValue, "504B030414000000080015129B5DC844495607000000050000000100000062B3C9CFD6B70300"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.AppendHex(&bytesValue, "504B0102140014000000000015129B5DC8444956050000000500000001000000000000000000000000000000000061"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.AppendHex(&bytesValue, "504B0102140014000000080015129B5DC8444956070000000500000001000000000000000000000000002400000062"); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.AppendHex(&bytesValue, "504B050600000000020002005E0000004A0000000000"); err != nil {
		t.Fatal(err)
	}
	for end := range len(bytesValue) {
		_, _, count, err := zipDirectory(bytesValue[:end], 2000)
		if err != nil {
			_, _, count = 0, 0, 0
		}
		if count != 0 {
			t.Fatal("assert failed: count != 0")
		}
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.WriteAtomic("/doc.zip", bytesValue); err != nil {
		t.Fatal(err)
	}
	zip, err := docZip(h, "/doc.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(zip.Names) != 2 {
		t.Fatal("assert failed: len(zip.Names) != 2")
	}
	v, err := docZipText(&zip, "a")
	if err != nil {
		t.Fatal(err)
	}
	if v != "<ok/>" {
		t.Fatal("assert failed: v != \"<ok/>\"")
	}
	v2, err := docZipText(&zip, "b")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "<ok/>" {
		t.Fatal("assert failed: v2 != \"<ok/>\"")
	}
	if zip.TotalRead != 10 {
		t.Fatal("assert failed: zip.TotalRead != 10")
	}
	v3, err := docZipText(&zip, "c")
	if err != nil {
		v3 = "missing"
	}
	if v3 != "missing" {
		t.Fatal("assert failed: v3 != \"missing\"")
	}
	zip.TotalRead = 67108860
	v4, err := docZipText(&zip, "a")
	if err != nil {
		v4 = "limit"
	}
	if v4 != "limit" {
		t.Fatal("assert failed: v4 != \"limit\"")
	}
	rt.PutUint32At(bytesValue, 31, 0)
	if err := h.Fs.WriteAtomic("/bad.zip", bytesValue); err != nil {
		t.Fatal(err)
	}
	bad, err := docZip(h, "/bad.zip")
	if err != nil {
		t.Fatal(err)
	}
	v5, err := docZipText(&bad, "a")
	if err != nil {
		v5 = "crc"
	}
	if v5 != "crc" {
		t.Fatal("assert failed: v5 != \"crc\"")
	}
	rt.PutUint32At(bytesValue, 145, 1)
	if err := h.Fs.WriteAtomic("/size.zip", bytesValue); err != nil {
		t.Fatal(err)
	}
	small, err := docZip(h, "/size.zip")
	if err != nil {
		t.Fatal(err)
	}
	v6, err := docZipText(&small, "b")
	if err != nil {
		v6 = "size"
	}
	if v6 != "size" {
		t.Fatal("assert failed: v6 != \"size\"")
	}
}

func Test_DocsZip_DocumentZipBoundsApplyBeforeOpeningAnEntry(t *testing.T) {
	v, err := docZipTotal("x", 1048576, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if v != 1048576 {
		t.Fatal("assert failed: v != 1048576")
	}
	v2, _ := docZipTotal("x", 1048577, 1, 0)
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
	v3, _ := docZipTotal("x", 16777217, 16777217, 0)
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
	v4, err := docZipTotal("x", 16777216, 16777216, 50331648)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 67108864 {
		t.Fatal("assert failed: v4 != 67108864")
	}
	bytesValue := []byte(nil)
	if _, err := rt.AppendHex(&bytesValue, "504B050600000000D107D10700000000000000000000"); err != nil {
		t.Fatal(err)
	}
	_, _, count, err := zipDirectory(bytesValue, 2000)
	if err != nil {
		_, _, count = 0, 0, 0
	}
	if count != 0 {
		t.Fatal("assert failed: count != 0")
	}
}

func Test_DocsZip_DocumentZip64FieldsFollowOverflowMarkersAndRespectExtraFieldBounds(t *testing.T) {
	bytesValue := []byte(nil)
	if _, err := rt.AppendHex(&bytesValue, "504B0102140014000000080015129B5DC844495607000000FFFFFFFF0100140000000000000000000000FFFFFFFF62"); err != nil {
		t.Fatal(err)
	}
	bytesValue = binary.LittleEndian.AppendUint16(bytesValue, 1)
	bytesValue = binary.LittleEndian.AppendUint16(bytesValue, 16)
	bytesValue = binary.LittleEndian.AppendUint64(bytesValue, uint64(5))
	bytesValue = binary.LittleEndian.AppendUint64(bytesValue, uint64(36))
	size, compressed, offset, err := zipSizes(bytesValue, 0, 47, 67)
	if err != nil {
		t.Fatal(err)
	}
	if !(size == 5 && compressed == 7 && offset == 36) {
		t.Fatal("assert failed: !(size == 5 && compressed == 7 && offset == 36)")
	}
	_, _, bad, err := zipSizes(bytesValue, 0, 47, 66)
	if err != nil {
		_, _, bad = 0, 0, 0
	}
	if bad != 0 {
		t.Fatal("assert failed: bad != 0")
	}
}
