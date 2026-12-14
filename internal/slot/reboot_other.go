//go:build !linux

package slot

import "errors"

func rebootArg(arg string) error {
	return errors.New("restart with a bootloader argument is only available on Linux")
}
