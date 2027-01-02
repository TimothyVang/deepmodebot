//go:build !windows

package sys

func childEnv(entries []string) []string { return entries }
