//go:build !linux

package probe

import (
	"errors"
	"syscall"
)

func markSocket(_, _ string, _ syscall.RawConn) error {
	return errors.New("marked upstream probes require Linux")
}
