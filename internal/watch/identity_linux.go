// SPDX-License-Identifier: Apache-2.0

package watch

import "syscall"

func changeTime(stat *syscall.Stat_t) (seconds, nanoseconds int64) {
	return int64(stat.Ctim.Sec), int64(stat.Ctim.Nsec) //nolint:unconvert // The types differ by architecture.
}
