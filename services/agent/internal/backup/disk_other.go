//go:build !linux

package backup

import "errors"

// The Agent runs on Linux only; elsewhere (development machines) nothing is measured.
func otherDevice(a, b string) (bool, error) {
	return false, errors.New("backup: not measured on this system")
}

func SpaceOf(dir string) (Space, error) {
	return Space{}, errors.New("backup: not measured on this system")
}
