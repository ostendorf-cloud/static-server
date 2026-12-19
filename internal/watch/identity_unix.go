// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

package watch

import (
	"fmt"
	"io/fs"
	"syscall"
)

// identity returns the number of a file and the time of its last change of any kind. The system
// sets that time whenever the content or the attributes change, and a program cannot set it.
func identity(info fs.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	seconds, nanoseconds := changeTime(stat)
	return fmt.Sprintf("%d %d.%d", stat.Ino, seconds, nanoseconds)
}
