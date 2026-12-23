//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || windows)

package config

import "os"

// Non-release targets without flock or LockFileEx retain atomic replacement only.
func lockStateFile(*os.File) error { return nil }
