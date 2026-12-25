// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/metrics"
	"github.com/ostendorf-cloud/static-server/internal/rootfs"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/watch"
)

// live is the handler of the site in watch mode. A reload replaces what it serves in one step,
// so a request sees the old site or the new one and never a mix.
type live struct {
	current atomic.Pointer[http.Handler]
}

func (l *live) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	(*l.current.Load()).ServeHTTP(w, r)
}

// siteHandler loads the settings and the files and returns the handler of the site.
func siteHandler(ctx context.Context, in input, limiter *serve.Limiter, logger *slog.Logger, m *metrics.Metrics) (http.Handler, error) {
	s, err := load(in, settings.Options{})
	if err != nil {
		return nil, err
	}
	// In watch mode the app holds its files in memory and keeps no directory open.
	app, _, err := newApp(s)
	if err != nil {
		return nil, err
	}
	options := serve.OptionsOf(s)
	options.Stopping = ctx.Done()
	options.Limiter = limiter
	return serve.Handler(app, options, logger, m), nil
}

// watchSite reads the site again when its files or its manifest change, until ctx ends. A site
// that fails its check is not served: the handler keeps the last good state. The addresses, TLS
// and the limits of the listeners are those of the start, and every reload uses the one limiter
// of the start, so it keeps the count of the running requests.
func watchSite(ctx context.Context, in input, dir string, l *live, limiter *serve.Limiter, logger *slog.Logger, m *metrics.Metrics) {
	snapshot := func() (watch.State, error) {
		// A manifest outside the directory is part of the state.
		manifestState := "none"
		if path, explicit := settings.ManifestPath(in.env); explicit {
			if info, err := os.Stat(path); err == nil {
				manifestState = fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())
			}
		}
		// Each look opens the directory by its path. A build tool may delete the folder and
		// create it again, and an open folder would stay the deleted one.
		root, err := os.OpenRoot(dir)
		if err != nil {
			return watch.State{}, fmt.Errorf("open the site directory: %w", err)
		}
		defer func() { _ = root.Close() }()
		// The look opens files without waiting, so a pipe that appears in the directory cannot hold it.
		return watch.Look(rootfs.Of(root), manifestState)
	}
	reload := func() error {
		handler, err := siteHandler(ctx, in, limiter, logger, m)
		if err != nil {
			return err
		}
		l.current.Store(&handler)
		return nil
	}
	// The server read the site before the watch looked at it. A file that changed in between
	// would be part of the first look and not of what the server serves, and no later look would
	// ever differ from it. So the watch looks first and then reads the site once more: a change
	// after this read differs from the look and is picked up on the next ticks.
	first, firstErr := snapshot()
	if err := reload(); err != nil {
		logger.ErrorContext(ctx, "the site is not read again at the start of the watch: the server keeps what it serves", "error", err)
	}
	started := false
	look := func() (watch.State, error) {
		if !started {
			started = true
			return first, firstErr
		}
		return snapshot()
	}
	ticker := time.NewTicker(watch.Interval)
	defer ticker.Stop()
	watch.Run(ctx, ticker.C, look, reload, logger)
}
