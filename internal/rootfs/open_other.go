// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package rootfs

// nonBlocking is nothing on a system where a directory holds no pipe that an open waits for.
const nonBlocking = 0
