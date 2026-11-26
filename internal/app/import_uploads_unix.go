//go:build unix

package app

import (
	"os"
	"syscall"
)

// A file can be replaced by a FIFO between Stat and Open. Nonblocking mode
// lets the importer check the handle's type without waiting for a writer.
const uploadOpenFlags = os.O_RDONLY | syscall.O_NONBLOCK
