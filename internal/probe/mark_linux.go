//go:build linux

package probe

import (
	"syscall"

	"github.com/wujun4code/cage-os-factory/internal/firewall"
)

// markSocket tags a probe socket so nftables lets it through to the upstream router.
func markSocket(_, _ string, c syscall.RawConn) error {
	var sockErr error
	if err := c.Control(func(fd uintptr) {
		sockErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, firewall.ProbeMark)
	}); err != nil {
		return err
	}
	return sockErr
}
