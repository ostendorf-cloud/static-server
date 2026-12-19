// SPDX-License-Identifier: Apache-2.0

//go:build unix

package rootfs

import "syscall"

// nonBlocking makes the open of a pipe return at once. It changes nothing for a regular file.
const nonBlocking = syscall.O_NONBLOCK
