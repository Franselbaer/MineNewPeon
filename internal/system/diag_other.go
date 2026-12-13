//go:build !linux

package system

import "errors"

// statFS is only implemented on Linux, the platform of the image.
func statFS(string) (fsStat, error) { return fsStat{}, errors.New("not supported on this system") }
