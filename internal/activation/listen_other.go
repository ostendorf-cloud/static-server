// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !darwin

package activation

import (
	"errors"
	"net"
)

// Listeners reports that this system has no socket activation.
func Listeners([]Socket) (map[string]net.Listener, error) {
	return nil, errors.New("socket activation needs systemd, which this system does not have")
}
