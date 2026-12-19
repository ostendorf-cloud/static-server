// SPDX-License-Identifier: Apache-2.0

// Package activation takes listeners from systemd. With socket activation
// systemd opens the ports and hands them to the service as open files, so the
// service needs no right to bind a port and can run without any network of
// its own.
//
// systemd tells a service about the files in three variables: LISTEN_PID is
// the process they are meant for, LISTEN_FDS is their number, and
// LISTEN_FDNAMES holds their names, separated by colons. The files start at
// number 3.
package activation

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// The names of the sockets the server knows. A socket unit sets the name with FileDescriptorName.
const (
	// Site is the listener of the site.
	Site = "site"
	// Redirect is the plain HTTP listener that redirects to HTTPS.
	Redirect = "redirect"
	// Metrics is the listener of the metrics.
	Metrics = "metrics"
)

const (
	// firstFD is the number of the first file that systemd hands over.
	firstFD = 3
	// maxSockets is how many sockets the server can use.
	maxSockets = 3
)

// Socket is one file that systemd handed over.
type Socket struct {
	// FD is the number of the file.
	FD int
	// Name says which listener the socket is for.
	Name string
}

// Parse reads the variables of systemd for the process pid. It reports an error when they are
// missing, are meant for another process or name a socket that the server does not know. One
// socket without a known name is the site, so the smallest socket unit needs no name.
func Parse(lookup func(string) string, pid int) ([]Socket, error) {
	rawPID, rawCount := lookup("LISTEN_PID"), lookup("LISTEN_FDS")
	if rawPID == "" || rawCount == "" {
		return nil, errors.New("LISTEN_PID and LISTEN_FDS are not set: start the server from a socket unit of systemd")
	}
	if listenPID, err := strconv.Atoi(rawPID); err != nil || listenPID != pid {
		return nil, errors.New("LISTEN_PID does not name this process: the sockets are meant for another one")
	}
	count, err := strconv.Atoi(rawCount)
	if err != nil || count < 1 || count > maxSockets {
		return nil, fmt.Errorf("LISTEN_FDS must be a number from 1 to %d", maxSockets)
	}
	var names []string
	if raw := lookup("LISTEN_FDNAMES"); raw != "" {
		names = strings.Split(raw, ":")
	}
	if len(names) != 0 && len(names) != count {
		return nil, errors.New("LISTEN_FDNAMES does not name every socket of LISTEN_FDS")
	}
	if count == 1 && (len(names) == 0 || !known(names[0])) {
		return []Socket{{FD: firstFD, Name: Site}}, nil
	}
	if len(names) == 0 {
		return nil, errors.New("more than one socket needs LISTEN_FDNAMES: set FileDescriptorName in each socket unit")
	}
	sockets := make([]Socket, 0, count)
	seen := map[string]bool{}
	for i, name := range names {
		if !known(name) {
			return nil, fmt.Errorf("a socket has a name that is not %s, %s or %s", Site, Redirect, Metrics)
		}
		if seen[name] {
			return nil, fmt.Errorf("two sockets have the name %s", name)
		}
		seen[name] = true
		sockets = append(sockets, Socket{FD: firstFD + i, Name: name})
	}
	if !seen[Site] {
		return nil, fmt.Errorf("no socket has the name %s", Site)
	}
	return sockets, nil
}

func known(name string) bool { return name == Site || name == Redirect || name == Metrics }

// Variables are the variables that systemd sets for a service with sockets.
func Variables() []string { return []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} }

// Clear removes the variables of systemd with unset, which is os.Unsetenv in the server. The
// server calls it once it has read them.
//
// It closes no file. Parse accepts only as many files as the server uses, and Listeners takes
// each of them over or fails the start. A file number outside of that range may belong to the
// runtime of the program, so the server does not touch it.
func Clear(unset func(string) error) {
	for _, name := range Variables() {
		_ = unset(name) // A variable that is not set needs no removal.
	}
}
