package main

import (
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func peerUID(fd int) (int, error) {
	c, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return -1, err
	}
	return int(c.Uid), nil
}
func rootOwned(i os.FileInfo) bool { st, ok := i.Sys().(*syscall.Stat_t); return ok && st.Uid == 0 }
