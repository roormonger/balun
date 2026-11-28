//go:build !linux

package pipeline

func lowPriority(name string, args []string) (string, []string) { return name, args }
