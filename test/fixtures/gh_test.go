package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Gh_WorkflowReplayMatchesExactEndpointsAndPreservesResponseBytes(t *testing.T) {
	data := "ab\tfirst\na\tleft\tright\nlast\tfinal"
	if rt.Or(workflowResponse(data, "a"), "") != "left\tright\n" {
		t.Fatal("assert failed: rt.Or(workflowResponse(data, \"a\"), \"\") != \"left\\tright\\n\"")
	}
	if rt.Or(workflowResponse(data, "last"), "") != "final" {
		t.Fatal("assert failed: rt.Or(workflowResponse(data, \"last\"), \"\") != \"final\"")
	}
	if workflowResponse(data, "abc") != nil {
		t.Fatal("assert failed: workflowResponse(data, \"abc\") != nil")
	}
}
