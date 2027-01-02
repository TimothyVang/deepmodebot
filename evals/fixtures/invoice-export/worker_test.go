package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Worker_DeduplicateExactlyWhilePreservingFirstAppearance(t *testing.T) {
	if !rt.Equal(exportInvoiceIds([]string{"inv-2", "inv-1", "inv-2", "inv-3"}), []string{"inv-2", "inv-1", "inv-3"}) {
		t.Fatal("assert failed: !rt.Equal(exportInvoiceIds([]string{\"inv-2\", \"inv-1\", \"inv-2\", \"inv-3\"}), []string{\"inv-2\", \"inv-1\", \"inv-3\"})")
	}
	if !rt.Equal(exportInvoiceIds([]string{"a", "A", " a", "a"}), []string{"a", "A", " a"}) {
		t.Fatal("assert failed: !rt.Equal(exportInvoiceIds([]string{\"a\", \"A\", \" a\", \"a\"}), []string{\"a\", \"A\", \" a\"})")
	}
	if len(exportInvoiceIds([]string{})) != 0 {
		t.Fatal("assert failed: len(exportInvoiceIds([]string{})) != 0")
	}
}
