// SPDX-License-Identifier: Apache-2.0

//go:build !windows

// Package winsvc runs the server as a Windows service. On any other system it
// only says so.
package winsvc

import (
	"context"
	"errors"
)

// Name is the name of the service.
const Name = "static-server"

// Supported says that this system has no Windows services.
const Supported = false

// CheckLocation has nothing to check on a system without Windows services.
func CheckLocation(string, string) error { return nil }

var errUnsupported = errors.New("the service commands work on Windows only: on Linux use a systemd unit")

// Install reports that this system has no Windows services.
func Install(string, []string) error { return errUnsupported }

// Uninstall reports that this system has no Windows services.
func Uninstall(context.Context) error { return errUnsupported }

// Run reports that this system has no Windows services.
func Run(func(ctx context.Context) (code int, message string)) error { return errUnsupported }
