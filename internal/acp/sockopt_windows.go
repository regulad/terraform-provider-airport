// SPDX-License-Identifier: MPL-2.0

//go:build windows

package acp

import "syscall"

// setsockoptInt sets an integer socket option on a socket handle.
func setsockoptInt(fd uintptr, level, opt, value int) error {
	return syscall.SetsockoptInt(syscall.Handle(fd), level, opt, value)
}
