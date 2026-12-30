//go:build windows

package swarm

import "os"

// On Windows, in-process mutex provides thread safety; advisory flock is a no-op
// to keep CGO_ENABLED=0 cross-compilation clean without win32 syscalls.
func lockFile(_ *os.File) error   { return nil }
func unlockFile(_ *os.File) error { return nil }
