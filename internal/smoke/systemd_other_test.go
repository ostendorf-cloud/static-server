// SPDX-License-Identifier: Apache-2.0

//go:build systemd && !linux

package smoke_test

import "testing"

// TestTheSampleUnitsServe needs systemd, which only Linux has.
func TestTheSampleUnitsServe(t *testing.T) {
	t.Skip("this system has no systemd: the job systemd runs the test on Linux in CI")
}
