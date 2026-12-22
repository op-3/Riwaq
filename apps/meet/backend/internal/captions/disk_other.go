//go:build !linux

package captions

// diskFreeMB: the service runs on Linux; elsewhere (tests on a developer's machine) it is not measured.
func diskFreeMB(string) int64 { return 0 }
