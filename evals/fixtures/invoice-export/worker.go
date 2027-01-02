package main

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func exportInvoiceIds(ids []string) []string {
	var seen rt.Set[string]
	var unique []string
	for _, id := range ids {
		if seen.Has(id) {
			continue
		}
		seen.Insert(id)
		unique = append(unique, id)
	}
	return unique
}

func identifiers(value jsonx.Value) *[]string {
	if !value.IsList() {
		return nil
	}
	items := value.Items()
	if len(items) > 100 {
		return nil
	}
	var ids []string
	for i := range len(items) {
		found := items[i].AsString()
		if found == nil {
			return nil
		}
		id := *found
		if id == "" {
			return nil
		}
		length := 0
		for range rt.Chars(id) {
			length++
			if length > 256 {
				return nil
			}
		}
		ids = append(ids, id)
	}
	return new(ids)
}
