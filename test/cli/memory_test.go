package main

import (
	"testing"
)

func Test_Memory_MemoryComparisonsIgnoreFieldOrderAndRetainArrayOrderAndValues(t *testing.T) {
	original, err := parse(`{"a":[1,2],"b":false}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := parse(`{"b":false,"a":[1,2]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !equivalent(original, v) {
		t.Fatal("assert failed: !equivalent(original, v)")
	}
	v2, err := parse(`{"a":[2,1],"b":false}`)
	if err != nil {
		t.Fatal(err)
	}
	if equivalent(original, v2) {
		t.Fatal("assert failed: equivalent(original, v2)")
	}
	v3, err := parse(`{"a":[1,2],"b":true}`)
	if err != nil {
		t.Fatal(err)
	}
	if equivalent(original, v3) {
		t.Fatal("assert failed: equivalent(original, v3)")
	}
	v4, err := parse("{\"a\":[1,2]}")
	if err != nil {
		t.Fatal(err)
	}
	if equivalent(original, v4) {
		t.Fatal("assert failed: equivalent(original, v4)")
	}
}
