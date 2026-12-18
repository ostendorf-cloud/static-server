// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

package activation

import (
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
)

// Listeners turns the sockets into listeners, by name, and takes the files over: it closes each
// number, because the listener holds a copy. Every socket must be a TCP socket that listens. On
// an error it closes the listeners it made.
//
// A number that is no socket is left alone. When the variables are set and no file was handed
// over, the number belongs to the runtime of the program, and closing it would stop the process.
func Listeners(sockets []Socket) (map[string]net.Listener, error) {
	listeners := map[string]net.Listener{}
	fail := func(err error) (map[string]net.Listener, error) {
		for _, ln := range listeners {
			_ = ln.Close()
		}
		return nil, err
	}
	for _, socket := range sockets {
		if err := listening(socket.FD); err != nil {
			return fail(fmt.Errorf("the socket %s %w", socket.Name, err))
		}
		// No program that the process starts inherits the file.
		syscall.CloseOnExec(socket.FD)
		file := os.NewFile(uintptr(socket.FD), socket.Name) //nolint:gosec // A small number that Parse bounds.
		ln, err := net.FileListener(file)
		_ = file.Close()
		if err != nil {
			return fail(fmt.Errorf("the socket %s is no listening socket: %w", socket.Name, err))
		}
		if _, isTCP := ln.(*net.TCPListener); !isTCP {
			_ = ln.Close()
			return fail(fmt.Errorf("the socket %s is no TCP socket", socket.Name))
		}
		listeners[socket.Name] = ln
	}
	return listeners, nil
}

// listening reports an error unless the file is a stream socket that listens. It only looks.
func listening(fd int) error {
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFSOCK {
		return errors.New("is no socket: systemd handed no file over under this number")
	}
	if kind, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE); err != nil || kind != syscall.SOCK_STREAM {
		return errors.New("is no stream socket")
	}
	// Linux, the system of systemd, says whether a socket listens. macOS does not know the
	// question, and a socket that does not listen fails there at the first connection.
	accepts, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_ACCEPTCONN)
	if errors.Is(err, syscall.ENOPROTOOPT) {
		return nil
	}
	if err != nil || accepts == 0 {
		return errors.New("is no listening socket: set ListenStream in the socket unit")
	}
	return nil
}
