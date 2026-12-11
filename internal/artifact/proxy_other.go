//go:build !windows

package artifact

func userProxy() (string, string) { return "", "" }
