// SPDX-License-Identifier: Apache-2.0

// Package winsvc runs the server as a Windows service: it installs and
// removes the service and speaks to the service control manager while the
// server runs.
package winsvc

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

// Name is the name of the service and of its source in the event log.
const Name = "static-server"

// account is the user of the service: a built-in account with the rights of a normal user and
// no password. The server needs to read its site and nothing else.
const account = `NT AUTHORITY\LocalService`

// stopTimeout is how long the removal waits for a running service to stop.
const stopTimeout = 30 * time.Second

// Supported says that this system has services.
const Supported = true

// CheckLocation reports an error unless a path lies below a folder that Windows keeps for
// installed programs. Only administrators can write there, so no other user can replace what
// the service starts or reads its settings from. what names the path in the error: the program,
// the site directory or the manifest.
func CheckLocation(what, path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("resolve the path of the %s: %w", what, err)
	}
	var folders []string
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX64, windows.FOLDERID_ProgramFilesX86} {
		// A system without one of the folders has the others.
		if folder, err := windows.KnownFolderPath(id, 0); err == nil && folder != "" {
			folders = append(folders, folder)
		}
	}
	for _, folder := range folders {
		if rel, err := filepath.Rel(folder, resolved); err == nil && filepath.IsLocal(rel) && rel != "." {
			return nil
		}
	}
	return fmt.Errorf("the %s %s does not lie below %s", what, resolved, strings.Join(folders, " or "))
}

// Install registers the service. It starts the program exe with args at every boot, as the
// account LocalService. It does not start the service.
func Install(exe string, args []string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service control manager (run as an administrator): %w", err)
	}
	defer func() { _ = m.Disconnect() }()
	if existing, err := m.OpenService(Name); err == nil {
		_ = existing.Close()
		return fmt.Errorf("the service %s exists already: remove it first", Name)
	}
	s, err := m.CreateService(Name, exe, mgr.Config{
		DisplayName:      Name,
		Description:      "A small, hardened server for static sites and single page apps",
		StartType:        mgr.StartAutomatic,
		ServiceStartName: account,
		ServiceType:      windows.SERVICE_WIN32_OWN_PROCESS,
	}, args...)
	if err != nil {
		return fmt.Errorf("create the service: %w", err)
	}
	defer func() { _ = s.Close() }()
	// The source lets the event viewer show the messages of the service.
	if err := eventlog.InstallAsEventCreate(Name, eventlog.Error|eventlog.Warning|eventlog.Info); err != nil {
		_ = s.Delete()
		return fmt.Errorf("register the source of the event log: %w", err)
	}
	return nil
}

// Uninstall stops the service when it runs and removes it.
func Uninstall(ctx context.Context) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the service control manager (run as an administrator): %w", err)
	}
	defer func() { _ = m.Disconnect() }()
	s, err := m.OpenService(Name)
	if err != nil {
		return fmt.Errorf("the service %s is not installed: %w", Name, err)
	}
	defer func() { _ = s.Close() }()
	if status, err := s.Control(svc.Stop); err == nil {
		deadline := time.Now().Add(stopTimeout)
		for status.State != svc.Stopped && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return fmt.Errorf("wait for the service to stop: %w", ctx.Err())
			case <-time.After(200 * time.Millisecond):
			}
			if status, err = s.Query(); err != nil {
				break
			}
		}
	}
	if err := s.Delete(); err != nil {
		return fmt.Errorf("remove the service: %w", err)
	}
	if err := eventlog.Remove(Name); err != nil {
		return fmt.Errorf("remove the source of the event log: %w", err)
	}
	return nil
}

// handler connects one run of the server with the service control manager.
type handler struct {
	serve func(ctx context.Context) (code int, message string)
	log   *eventlog.Log
}

// Execute starts the server, reports it as running and stops it when the manager says so.
func (h *handler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	type result struct {
		code    int
		message string
	}
	done := make(chan result, 1)
	go func() {
		code, message := h.serve(ctx)
		done <- result{code, message}
	}()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	_ = h.log.Info(1, "static-server started")
	for {
		select {
		case r := <-done:
			if r.code != 0 {
				_ = h.log.Error(3, fmt.Sprintf("static-server stopped with exit code %d: %s", r.code, r.message))
				return true, uint32(r.code) //nolint:gosec // An exit code of the server: 1 or 2.
			}
			_ = h.log.Info(2, "static-server stopped")
			return false, 0
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				status <- request.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				stop()
			case svc.Pause, svc.Continue, svc.ParamChange, svc.NetBindAdd, svc.NetBindRemove, svc.NetBindEnable,
				svc.NetBindDisable, svc.DeviceEvent, svc.HardwareProfileChange, svc.PowerEvent, svc.SessionChange,
				svc.PreShutdown:
				// The service accepts only stop and shutdown, so the manager sends none of these.
			}
		}
	}
}

// Run hands the process to the service control manager and runs serve until the manager stops
// the service. serve returns the exit code and, for a failure, what went wrong. Run fails when
// the process was not started by the manager.
func Run(serve func(ctx context.Context) (code int, message string)) error {
	isService, err := svc.IsWindowsService()
	if err != nil {
		return fmt.Errorf("ask whether the process is a service: %w", err)
	}
	if !isService {
		return errors.New("this command is started by the service control manager: use `service install`, then start the service")
	}
	log, err := eventlog.Open(Name)
	if err != nil {
		return fmt.Errorf("open the event log: %w", err)
	}
	defer func() { _ = log.Close() }()
	if err := svc.Run(Name, &handler{serve: serve, log: log}); err != nil {
		return fmt.Errorf("run the service: %w", err)
	}
	return nil
}
