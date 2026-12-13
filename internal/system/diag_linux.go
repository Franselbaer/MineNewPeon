//go:build linux

package system

import "syscall"

// statFS reads the usage of the file system at path.
func statFS(path string) (fsStat, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return fsStat{}, err
	}
	bs := uint64(s.Bsize)
	return fsStat{
		Size:       uint64(s.Blocks) * bs,
		Used:       (uint64(s.Blocks) - uint64(s.Bfree)) * bs,
		Free:       uint64(s.Bavail) * bs,
		Inodes:     uint64(s.Files),
		InodesUsed: uint64(s.Files) - uint64(s.Ffree),
	}, nil
}
