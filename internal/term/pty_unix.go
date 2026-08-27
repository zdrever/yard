//go:build unix

package term

import (
	"errors"
	"syscall"
)

// isPtyClosed reports whether err is the read error a pty produces once its
// child has gone. Linux surfaces EIO here; macOS generally gives EOF, which
// the caller checks separately.
func isPtyClosed(err error) bool {
	return errors.Is(err, syscall.EIO) || errors.Is(err, syscall.EBADF)
}
