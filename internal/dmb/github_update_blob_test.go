package dmb

import (
	"testing"
)

func Test_GithubUpdateBlob_LocalUpdateComputesGitBlobObjectNames(t *testing.T) {
	if ghuBlob([]byte("")) != "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391" {
		t.Fatal("assert failed: ghuBlob([]byte(\"\")) != \"e69de29bb2d1d6434b8b29ae775ad8c2e48c5391\"")
	}
	if ghuBlob([]byte("what is up, doc?")) != "bd9dbf5aae1a3862dd1526723246b20206e5fc37" {
		t.Fatal("assert failed: ghuBlob([]byte(\"what is up, doc?\")) != \"bd9dbf5aae1a3862dd1526723246b20206e5fc37\"")
	}
}
