//go:build !linux && !darwin

package rdp

// giveUp does nothing here: the system's own limit holds. On Windows that is some 20 seconds (five tries).
func giveUp(uintptr) error { return nil }
