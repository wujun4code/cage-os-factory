//go:build !windows

package mihomo

import (
	"os/exec"
	"syscall"
)

func configureCredential(cmd *exec.Cmd, own ownership) {
	if !own.apply {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{
			Uid: uint32(own.uid),
			Gid: uint32(own.gid),
		},
	}
}
