package main

import (
	"testing"
)

func Test_Instructions_AgentBackupsAreTimestampedDirectoriesUnderScratch(t *testing.T) {
	if !backupName(".scratch/agents-md-backup/20261228T153200") {
		t.Fatal("assert failed: !backupName(\".scratch/agents-md-backup/20261228T153200\")")
	}
	if backupName(".scratch/agents-md-backup/20261228T15320x") {
		t.Fatal("assert failed: backupName(\".scratch/agents-md-backup/20261228T15320x\")")
	}
	if backupName(".scratch/agents-md-backup/20261228T153200/..") {
		t.Fatal("assert failed: backupName(\".scratch/agents-md-backup/20261228T153200/..\")")
	}
	if backupName("20261228T153200") {
		t.Fatal("assert failed: backupName(\"20261228T153200\")")
	}
}
