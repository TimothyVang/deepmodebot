package dmb

import (
	"testing"
)

func Test_ImpactUnicode_PrivateCorpusNormalizationComposesOrderedAccentsAndHangulBeforeFolding(t *testing.T) {
	index := LeaseUnicode{}
	index.Alnum = append(index.Alnum, []uint32{233, 233})
	index.Classes.Insert(0x301, 230)
	index.Pairs.Insert(101*0x110000+0x301, 233)
	index.Fold.Insert(223, []uint32{115, 115})
	if leaseNormalize("  Hé---ß! ", index, true) != "hé ss" {
		t.Fatal("assert failed: leaseNormalize(\"  Hé---ß! \", index, true) != \"hé ss\"")
	}
	if leaseNormalize("한글", index, false) != "한글" {
		t.Fatal("assert failed: leaseNormalize(\"한글\", index, false) != \"한글\"")
	}
}
