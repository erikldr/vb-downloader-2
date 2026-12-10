//go:build !windows

package app

import "golang.org/x/sys/unix"

func infoDisco(pasta string) (uint64, string, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(pasta, &st); err != nil {
		return 0, "", err
	}
	return st.Bavail * uint64(st.Bsize), "local", nil
}
