// SPDX-License-Identifier: Apache-2.0

// Package cli wires the commands of the binary: serve, check, healthcheck and
// version. Everything with logic lives in the packages it calls.
package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/activation"
	"github.com/ostendorf-cloud/static-server/internal/csp"
	"github.com/ostendorf-cloud/static-server/internal/flags"
	"github.com/ostendorf-cloud/static-server/internal/health"
	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/manual"
	"github.com/ostendorf-cloud/static-server/internal/memfs"
	"github.com/ostendorf-cloud/static-server/internal/metrics"
	"github.com/ostendorf-cloud/static-server/internal/rootfs"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/tlsreload"
)

const usage = "usage: static-server <serve [flags] [dir]|check [flags] [dir]|healthcheck|version|--version|help|--help|man|completion bash|zsh|fish|service install [flags] <dir>|service uninstall>"

// The commands that print the man page and a completion.
const (
	commandMan        = "man"
	commandCompletion = "completion"
)

// Process is everything a run takes from its surroundings.
type Process struct {
	// Environ is the environment in the form of os.Environ.
	Environ []string
	Stdout  io.Writer
	Stderr  io.Writer
	// Version and Revision are set by the linker.
	Version  string
	Revision string
	// Terminal says that a person reads the output on a terminal. The log is then text, unless
	// the operator chose a format.
	Terminal bool
}

// IsTerminal reports whether a file is a terminal.
func IsTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// logHandler returns the handler of the log: the format the operator chose, or text on a
// terminal and JSON anywhere else. The text form quotes every value that holds a space, a
// control character or a quote, so a request cannot draw on the terminal.
func logHandler(w io.Writer, format string, terminal bool, level slog.Leveler) slog.Handler {
	options := &slog.HandlerOptions{Level: level}
	if format == settings.LogFormatText || (format == "" && terminal) {
		return slog.NewTextHandler(w, options)
	}
	return slog.NewJSONHandler(w, options)
}

// Run executes the command in args and returns the exit code: 0 fine, 1 the
// command failed, 2 wrong usage.
func Run(ctx context.Context, args []string, p Process) int {
	// The flag --version is the command version, and --help, -h and help print the usage on
	// standard output. Each takes no further argument.
	if len(args) == 1 {
		switch args[0] {
		case "--version":
			args = []string{"version"}
		case "help", "--help", "-h":
			_, _ = fmt.Fprintln(p.Stdout, usage)
			return 0
		}
	}
	if len(args) > 0 && args[0] == commandService {
		return serviceCommand(ctx, args[1:], p)
	}
	if len(args) == 0 || !slices.Contains([]string{flags.Serve, flags.Check, "healthcheck", "version", commandMan, commandCompletion}, args[0]) {
		_, _ = fmt.Fprintln(p.Stderr, usage)
		return 2
	}
	if args[0] == commandCompletion {
		if len(args) != 2 {
			_, _ = fmt.Fprintln(p.Stderr, usage)
			return 2
		}
		script, err := manual.Completion(args[1])
		if err != nil {
			_, _ = fmt.Fprintf(p.Stderr, "static-server completion: %v\n%s\n", err, usage)
			return 2
		}
		_, _ = io.WriteString(p.Stdout, script)
		return 0
	}
	in := input{env: settings.Environment(p.Environ)}
	var parsed flags.Result
	switch args[0] {
	case flags.Serve, flags.Check:
		var err error
		if parsed, err = flags.Parse(args[0], args[1:]); err != nil {
			_, _ = fmt.Fprintf(p.Stderr, "static-server %s: %v\n%s\nflags of %s:\n%s", args[0], err, usage, args[0], flags.Help(args[0]))
			return 2
		}
		// A flag wins over the variable it mirrors.
		maps.Copy(in.env, parsed.Env)
		in.dir = parsed.Dir
	default:
		if len(args) != 1 {
			_, _ = fmt.Fprintln(p.Stderr, usage)
			return 2
		}
	}
	var err error
	switch args[0] {
	case "version":
		_, _ = fmt.Fprintf(p.Stdout, "static-server %s (%s)\n", p.Version, p.Revision)
	case commandMan:
		_, _ = io.WriteString(p.Stdout, manual.Man(p.Version))
	case "healthcheck":
		err = healthcheck(ctx, in.env)
	case flags.Check:
		logger := slog.New(logHandler(p.Stderr, settings.LogFormat(in.env), p.Terminal, slog.LevelInfo))
		err = check(ctx, in, p.Stdout, logger, parsed.DenySourceMaps)
	default:
		err = serveSite(ctx, in, p)
	}
	if err != nil {
		logger := slog.New(logHandler(p.Stderr, settings.LogFormat(in.env), p.Terminal, slog.LevelInfo))
		logger.ErrorContext(ctx, "command failed", "command", args[0], "error", err)
		return 1
	}
	return 0
}

func healthcheck(ctx context.Context, env map[string]string) error {
	addr, useTLS, err := settings.ListenAddr(env)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	return health.Check(ctx, addr, useTLS)
}

// input is what a command reads its settings from.
type input struct {
	// env holds the variables of the server, with the flags written over them.
	env map[string]string
	// dir is the directory argument, or "" without one.
	dir string
}

// load reads the manifest and the settings. A manifest at the default path is
// optional. One the operator named must exist.
//
// A directory argument changes the defaults: the server listens on the loopback address, and the
// manifest is the file static-server.yaml inside the directory. That file is never served, and
// neither is a manifest inside the directory that the operator named.
func load(in input, opts settings.Options) (settings.Settings, error) {
	env := in.env
	path, explicit := settings.ManifestPath(env)
	if in.dir != "" {
		if info, err := os.Stat(in.dir); err != nil || !info.IsDir() {
			return settings.Settings{}, fmt.Errorf("the site directory %s is not a directory", in.dir)
		}
		env[settings.Prefix+"DIR"] = in.dir
		if strings.TrimSpace(env[settings.Prefix+"LISTEN_ADDR"]) == "" {
			env[settings.Prefix+"LISTEN_ADDR"] = settings.DirListenAddr
		}
		opts.Private = []string{settings.ManifestName}
		if !explicit {
			path = filepath.Join(in.dir, settings.ManifestName)
		} else if name, ok := inside(in.dir, path); ok {
			opts.Private = append(opts.Private, name)
		}
	}
	var m manifest.Manifest
	file, err := os.Open(path) //nolint:gosec // The operator names the manifest.
	switch {
	case err == nil:
		defer func() { _ = file.Close() }()
		if m, err = manifest.Parse(file); err != nil {
			return settings.Settings{}, fmt.Errorf("manifest %s: %w", path, err)
		}
	case errors.Is(err, fs.ErrNotExist) && !explicit:
		if m, err = manifest.Parse(strings.NewReader("")); err != nil {
			return settings.Settings{}, fmt.Errorf("manifest: %w", err)
		}
	default:
		return settings.Settings{}, fmt.Errorf("open the manifest: %w", err)
	}
	s, err := settings.Load(m, env, opts)
	if err != nil {
		return settings.Settings{}, fmt.Errorf("load settings: %w", err)
	}
	if err := withholdTLS(&s); err != nil {
		return settings.Settings{}, err
	}
	return s, nil
}

// inside returns the name of path below dir, with slashes, when the file lies in the directory.
// Both are resolved first, so a link to the directory or to the file does not hide where it is.
func inside(dir, path string) (string, bool) {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		// A file that is not there yet lies where its folder is.
		parent, parentErr := filepath.EvalSymlinks(filepath.Dir(path))
		if parentErr != nil {
			return "", false
		}
		realPath = filepath.Join(parent, filepath.Base(path))
	}
	if realDir, err = filepath.Abs(realDir); err != nil {
		return "", false
	}
	if realPath, err = filepath.Abs(realPath); err != nil {
		return "", false
	}
	rel, err := filepath.Rel(realDir, realPath)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// withholdTLS keeps the certificate and the key of TLS out of the served files. The server
// refuses to start when one of them lies inside the site directory. As a second guard it notes
// what both files hold, so a file of the site with the same content is never served either.
func withholdTLS(s *settings.Settings) error {
	for _, file := range []struct{ variable, path string }{
		{"TLS_CERT_FILE", s.TLSCertFile}, {"TLS_KEY_FILE", s.TLSKeyFile},
	} {
		if file.path == "" {
			continue
		}
		if name, ok := inside(s.Dir, file.path); ok {
			return fmt.Errorf("%s%s: the file lies inside the site directory as %s: keep the certificate and the key outside of the directory that is served",
				settings.Prefix, file.variable, name)
		}
		// A file that cannot be read is reported where TLS is prepared.
		if data, err := os.ReadFile(file.path); err == nil {
			s.Withheld = append(s.Withheld, settings.Content{Size: int64(len(data)), Sum: sha256.Sum256(data)})
		}
	}
	return nil
}

func newApp(s settings.Settings) (*serve.App, *memfs.FS, error) {
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, nil, fmt.Errorf("open the site directory: %w", err)
	}
	// The server reads every file once and serves from that copy. A file that changes on disk
	// while the server runs does not reach a visitor: the content, the policy hashes and the
	// validators are those of the start. Watch mode reads again when the files change. The copy
	// has the bound of the settings, checked before a file is read.
	files, err := memfs.Copy(rootfs.Of(root), s.MaxSiteBytes, serve.Unserved)
	_ = root.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("prepare the site: %w", err)
	}
	app, err := serve.NewApp(files, s)
	if err != nil {
		return nil, nil, fmt.Errorf("prepare the site: %w", err)
	}
	return app, files, nil
}

// loadTLS loads the certificate and the key. It returns nil when TLS is off.
func loadTLS(s settings.Settings, logger *slog.Logger) (*tlsreload.Reloader, error) {
	if s.TLSCertFile == "" {
		return nil, nil
	}
	reloader, err := tlsreload.New(s.TLSCertFile, s.TLSKeyFile, time.Now, logger)
	if err != nil {
		return nil, fmt.Errorf("prepare TLS: %w", err)
	}
	return reloader, nil
}

// checkTLS loads the pair as serve does. A certificate is often mounted only after the image is
// built, so a file that does not exist is a warning and not a finding.
func checkTLS(ctx context.Context, s settings.Settings, logger *slog.Logger) error {
	if s.TLSCertFile == "" {
		return nil
	}
	missing := false
	for _, file := range []struct{ variable, path string }{
		{"TLS_CERT_FILE", s.TLSCertFile}, {"TLS_KEY_FILE", s.TLSKeyFile},
	} {
		if _, err := os.Stat(file.path); errors.Is(err, fs.ErrNotExist) {
			missing = true
			logger.WarnContext(ctx, "the TLS file does not exist: the server will not start without it",
				"variable", settings.Prefix+file.variable, "path", file.path)
		}
	}
	if missing {
		return nil
	}
	_, err := loadTLS(s, slog.New(slog.DiscardHandler))
	return err
}

// warnOwnStylesOnly logs a warning when the policy of a document cannot hold the inline styles of
// the whole site.
func warnOwnStylesOnly(ctx context.Context, app *serve.App, logger *slog.Logger) {
	if documents := app.Summary().OwnStylesOnly; documents > 0 {
		logger.WarnContext(ctx, "the inline styles of the whole site do not fit into the policy of some documents: "+
			"a browser may block styles after a navigation without a reload",
			"documents", documents, "limit_bytes", csp.MaxPolicy)
	}
}

// check validates the manifest, the settings and every file without serving. A
// required variable that is not set gets a sample value, because the check runs
// while an image is built. A TLS file that does not exist is only logged.
func check(ctx context.Context, in input, out io.Writer, logger *slog.Logger, denyMaps bool) error {
	s, err := load(in, settings.Options{Sample: true})
	if err != nil {
		return err
	}
	app, _, err := newApp(s)
	if err != nil {
		return err
	}
	if denyMaps {
		root, err := os.OpenRoot(s.Dir)
		if err != nil {
			return fmt.Errorf("open the site directory: %w", err)
		}
		defer func() { _ = root.Close() }()
		found, err := serve.SourceMaps(root.FS())
		if err != nil {
			return fmt.Errorf("look for source maps: %w", err)
		}
		if len(found) > 0 {
			return fmt.Errorf("the site ships source maps: %s", strings.Join(found, ", "))
		}
	}
	if err := checkTLS(ctx, s, logger); err != nil {
		return err
	}
	warnOwnStylesOnly(ctx, app, logger)
	sum := app.Summary()
	_, _ = fmt.Fprintf(out, "ok: mode %s, %d HTML documents, %d files with placeholders\n", mode(s), sum.Documents, sum.Substituted)
	return nil
}

func mode(s settings.Settings) string {
	if s.SPA {
		return manifest.ModeSPA
	}
	return manifest.ModeSite
}

const (
	defaultGCPercent = 100
	// startGCPercent is how much garbage, in percent of the memory in use, the server collects at.
	startGCPercent = 25
	// largeSite is the size from which a site keeps startGCPercent while it is served. The files
	// then leave room for 4 MiB of garbage, the least the runtime waits for by default. A smaller
	// site would collect more often than that and answer slower.
	largeSite = 16 << 20
)

func serveSite(ctx context.Context, in input, p Process) error {
	s, err := load(in, settings.Options{})
	if err != nil {
		return err
	}
	logger := slog.New(logHandler(p.Stdout, s.LogFormat, p.Terminal, s.LogLevel))
	logger.InfoContext(ctx, "starting", "version", p.Version, "revision", p.Revision, "dir", s.Dir,
		"mode", mode(s), "public_url", s.PublicURL, "tls", s.TLSCertFile != "", "metrics", s.MetricsAddr != "")

	// The start leaves much garbage behind, so the collector runs more often while it lasts. GOGC
	// of the operator wins.
	tune := os.Getenv("GOGC") == ""
	if tune {
		debug.SetGCPercent(startGCPercent)
	}
	app, files, err := newApp(s)
	if err != nil {
		return err
	}
	count, size := files.Size()
	if tune && size < largeSite {
		debug.SetGCPercent(defaultGCPercent)
	}
	debug.FreeOSMemory()
	logger.InfoContext(ctx, "site loaded", "files", count, "bytes", size)
	warnOwnStylesOnly(ctx, app, logger)

	var m *metrics.Metrics
	if s.MetricsAddr != "" {
		m = metrics.New()
	}
	// The site port holds at most MaxConnections open connections, and so does the port that
	// redirects to it. The metrics port holds 16. A full port closes its longest idle connection
	// to make room for a new one.
	limits := serve.LimiterOptions{
		Max: s.MaxConnections, PerClient: s.MaxConnectionsPerClient, PerProxy: s.MaxRequestsPerProxy,
		Trusted: s.TrustedProxies, SlowRate: s.SlowRate, SlowShare: s.SlowShare,
	}
	limiter := serve.NewLimiter(limits)
	options := serve.OptionsOf(s)
	// The end of the context is the start of the shutdown.
	options.Stopping = ctx.Done()
	options.Limiter = limiter
	handler := serve.Handler(app, options, logger, m)
	if s.Watch {
		// Watch mode serves through a handler that a reload can replace.
		replaceable, first := &live{}, handler
		replaceable.current.Store(&first)
		handler = replaceable
		logger.WarnContext(ctx, "watch mode is on: the server reads the site again when its files change. It is for local development")
		// The watcher gets its own copy of the settings: load writes into them, and Run reads them
		// when the start fails.
		go watchSite(ctx, input{env: maps.Clone(in.env), dir: in.dir}, s.Dir, replaceable, limiter, logger, m)
	}
	site := serve.NewServer(s.ListenAddr, handler, logger)
	site.IdleTimeout = s.IdleTimeout
	services := []service{{name: activation.Site, server: site, limiter: limiter}}
	reloader, err := loadTLS(s, logger)
	if err != nil {
		return err
	}
	if reloader != nil {
		site.TLSConfig = serve.TLSConfig(reloader.GetCertificate)
		services[0].tls = true
	}
	if s.RedirectAddr != "" {
		redirect := serve.NewServer(s.RedirectAddr, serve.RedirectHandler(s.RedirectHosts, logger), logger)
		redirect.IdleTimeout = s.IdleTimeout
		redirect.WriteTimeout = 30 * time.Second
		services = append(services, service{name: activation.Redirect, server: redirect, limiter: serve.NewLimiter(limits)})
	}
	if m != nil {
		metricsServer := serve.NewServer(s.MetricsAddr, serve.MetricsHandler(m.Mux()), logger)
		metricsServer.WriteTimeout = 30 * time.Second
		services = append(services, service{
			name: activation.Metrics, server: metricsServer, limiter: serve.NewLimiter(serve.LimiterOptions{Max: 16}),
		})
	}

	listeners, err := open(ctx, services, s.SocketActivation, p.Environ)
	if err != nil {
		return err
	}
	running := make([]serve.Service, 0, len(services))
	for _, svc := range services {
		svc.server.ConnState = svc.limiter.ConnState
		running = append(running, serve.Service{Server: svc.server, Listener: svc.limiter.Listener(listeners[svc.name]), TLS: svc.tls})
	}
	return serve.Run(ctx, logger, running...)
}

type service struct {
	// name is the name of the socket that systemd may hand over for the listener.
	name    string
	server  *http.Server
	limiter *serve.Limiter
	tls     bool
}

// open returns a listener for every service, by name. With socket activation a service takes the
// socket of its name from systemd. A service without a socket opens its address. A socket for a
// listener that is off is an error, so no port is open that the settings do not name.
func open(ctx context.Context, services []service, activate bool, environ []string) (map[string]net.Listener, error) {
	listeners := map[string]net.Listener{}
	closeAll := func() {
		for _, ln := range listeners {
			_ = ln.Close()
		}
	}
	if activate {
		sockets, err := activation.Parse(func(name string) string {
			for _, entry := range environ {
				if v, found := strings.CutPrefix(entry, name+"="); found {
					return v
				}
			}
			return ""
		}, os.Getpid())
		// The variables are read once. They leave the environment of the process, so nothing that
		// reads it later takes the sockets for its own.
		activation.Clear(os.Unsetenv)
		if err != nil {
			return nil, fmt.Errorf("socket activation: %w", err)
		}
		if listeners, err = activation.Listeners(sockets); err != nil {
			return nil, fmt.Errorf("socket activation: %w", err)
		}
		for name := range listeners {
			if !slices.ContainsFunc(services, func(svc service) bool { return svc.name == name }) {
				closeAll()
				return nil, fmt.Errorf("socket activation: systemd handed over the socket %s, but that listener is off", name)
			}
		}
	}
	var lc net.ListenConfig
	for _, svc := range services {
		if listeners[svc.name] != nil {
			continue
		}
		ln, err := lc.Listen(ctx, "tcp", svc.server.Addr)
		if err != nil {
			closeAll()
			return nil, fmt.Errorf("listen on %s: %w", svc.server.Addr, err)
		}
		listeners[svc.name] = ln
	}
	return listeners, nil
}
