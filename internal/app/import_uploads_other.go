//go:build !unix

package app

import "os"

const uploadOpenFlags = os.O_RDONLY
