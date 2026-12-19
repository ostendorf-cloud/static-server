// SPDX-License-Identifier: Apache-2.0

package watch

import "syscall"

func changeTime(stat *syscall.Stat_t) (seconds, nanoseconds int64) {
	return stat.Ctimespec.Sec, stat.Ctimespec.Nsec
}
