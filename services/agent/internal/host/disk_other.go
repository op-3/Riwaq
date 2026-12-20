//go:build !linux

package host

import "errors"

// The Agent runs on Linux. Elsewhere (a developer's machine running the unit tests) disk space is not measured.
func diskSpace(string) (total, available uint64, err error) {
	return 0, 0, errors.New("host: disk space is measured on Linux only")
}
