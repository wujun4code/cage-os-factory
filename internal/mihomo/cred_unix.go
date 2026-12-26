//go:build !windows

package mihomo

import (
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
)

func configureCredential(cmd *exec.Cmd, username string) {
	if username == "" {
		return
	}
	u, err := user.Lookup(username)
	if err != nil {
		return
	}
	uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
	if err1 != nil || err2 != nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{
			Uid: uint32(uid),
			Gid: uint32(gid),
		},
	}
}
