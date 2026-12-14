//go:build linux

package slot

import (
	"syscall"
	"unsafe"
)

// rebootArg restarts the device with a command string for the bootloader, for example "0 tryboot". The BusyBox
// "reboot" cannot pass an argument, so the reboot system call (LINUX_REBOOT_CMD_RESTART2) is used directly.
func rebootArg(arg string) error {
	p, err := syscall.BytePtrFromString(arg)
	if err != nil {
		return err
	}
	syscall.Sync()
	const (
		magic1   = 0xfee1dead
		magic2   = 672274793
		restart2 = 0xa1b2c3d4
	)
	if _, _, e := syscall.Syscall6(syscall.SYS_REBOOT, magic1, magic2, restart2, uintptr(unsafe.Pointer(p)), 0, 0); e != 0 {
		return e
	}
	return nil
}
