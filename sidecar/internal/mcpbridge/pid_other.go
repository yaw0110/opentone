//go:build !unix

package mcpbridge

func pidAlive(pid int) bool { return pid > 0 }
