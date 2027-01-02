package dmb

import (
	"testing"
)

func Test_LedgerCrypto_RewardSignaturesMatchRFC8032EmptyMessageAndBindTheMessage(t *testing.T) {
	seed := ledgerUnhex("9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60")
	key := "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a"
	sig, err := ledgerSign(seed, "")
	if err != nil {
		t.Fatal(err)
	}
	if sig != "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b" {
		t.Fatal("assert failed: sig != \"e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b\"")
	}
	if !ledgerValidKey(key) {
		t.Fatal("assert failed: !ledgerValidKey(key)")
	}
	if !ledgerVerify(key, "", sig) {
		t.Fatal("assert failed: !ledgerVerify(key, \"\", sig)")
	}
	if ledgerVerify(key, "changed", sig) {
		t.Fatal("assert failed: ledgerVerify(key, \"changed\", sig)")
	}
	if ledgerValidKey("0100000000000000000000000000000000000000000000000000000000000000") {
		t.Fatal("assert failed: ledgerValidKey(\"0100000000000000000000000000000000000000000000000000000000000000\")")
	}
}
