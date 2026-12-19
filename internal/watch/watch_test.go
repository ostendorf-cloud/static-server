// SPDX-License-Identifier: Apache-2.0

package watch_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/watch"
)

func TestSnapshotChangesWithTheFiles(t *testing.T) {
	t.Parallel()
	at := time.Unix(1_800_000_000, 0)
	base := func() fstest.MapFS {
		return fstest.MapFS{
			"index.html":     {Data: []byte("<p>home</p>"), ModTime: at},
			"docs/page.html": {Data: []byte("<p>page</p>"), ModTime: at},
		}
	}
	first, err := watch.Snapshot(base(), "manifest 1")
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := watch.Snapshot(base(), "manifest 1"); again != first {
		t.Error("the same files give another snapshot")
	}
	for name, change := range map[string]func(fstest.MapFS) []string{
		"a new file": func(f fstest.MapFS) []string {
			f["new.txt"] = &fstest.MapFile{ModTime: at}
			return nil
		},
		"a removed file": func(f fstest.MapFS) []string { delete(f, "docs/page.html"); return nil },
		"a renamed file": func(f fstest.MapFS) []string {
			f["docs/other.html"] = f["docs/page.html"]
			delete(f, "docs/page.html")
			return nil
		},
		"another size": func(f fstest.MapFS) []string {
			f["index.html"] = &fstest.MapFile{Data: []byte("<p>home!</p>"), ModTime: at}
			return nil
		},
		"another time": func(f fstest.MapFS) []string {
			f["index.html"] = &fstest.MapFile{Data: []byte("<p>home</p>"), ModTime: at.Add(time.Nanosecond)}
			return nil
		},
		"another mode": func(f fstest.MapFS) []string {
			f["index.html"] = &fstest.MapFile{Data: []byte("<p>home</p>"), ModTime: at, Mode: 0o600}
			return nil
		},
		"a file that became a directory": func(f fstest.MapFS) []string {
			delete(f, "index.html")
			f["index.html/x"] = &fstest.MapFile{ModTime: at}
			return nil
		},
		"a hidden file":    func(f fstest.MapFS) []string { f[".env"] = &fstest.MapFile{ModTime: at}; return nil },
		"another manifest": func(fstest.MapFS) []string { return []string{"manifest 2"} },
		"no manifest":      func(fstest.MapFS) []string { return []string{} },
	} {
		files := base()
		extra := change(files)
		if extra == nil {
			extra = []string{"manifest 1"}
		}
		got, err := watch.Snapshot(files, extra...)
		if err != nil || got == first {
			t.Errorf("%s: the snapshot did not change (%v)", name, err)
		}
	}
}

// TestSnapshotOfARealDirectory covers what a map of files cannot hold: links, also links that
// lead out of the directory, to themselves and in a circle. A look follows none of them.
func TestSnapshotOfARealDirectory(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "site")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"out": "..", "self": "self", "a": "b", "b": "a", "sub/up": "..", "gone": "nothing"} {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Skipf("this system makes no links: %v", err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	first, err := watch.Snapshot(root.FS())
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	// A file outside the directory is not part of the state, also not through a link.
	if err := os.WriteFile(filepath.Join(parent, "outside.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, err := watch.Snapshot(root.FS()); err != nil || again != first {
		t.Errorf("a file outside the directory changed the snapshot (%v)", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "new.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, err := watch.Snapshot(root.FS()); err != nil || again == first {
		t.Errorf("a new file did not change the snapshot (%v)", err)
	}
}

func TestSnapshotRefusesAHugeTree(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{}
	for i := range watch.MaxEntries + 1 {
		files[fmt.Sprintf("f%d", i)] = &fstest.MapFile{}
	}
	if _, err := watch.Snapshot(files); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("Snapshot of a huge tree = %v", err)
	}
}

// loop drives Run by hand: each call of look sets what the next snapshot is and sends one tick.
type loop struct {
	t       *testing.T
	mu      sync.Mutex
	state   string
	stateOK error
	reloads []string
	fail    map[string]bool
	ticks   chan time.Time
	looked  chan struct{}
	// restless makes every look see another state, and looks counts them.
	restless bool
	looks    int
	log      logBuffer
}

// logBuffer is a log that a test reads while Run writes.
type logBuffer struct {
	mu   sync.Mutex
	text strings.Builder
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

func start(t *testing.T, initial string) *loop {
	t.Helper()
	l := &loop{t: t, state: initial, fail: map[string]bool{}, ticks: make(chan time.Time), looked: make(chan struct{}, 1)}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	snapshot := func() (watch.State, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		select {
		case l.looked <- struct{}{}:
		default:
		}
		if l.restless {
			// A file that changes on every look: no two looks agree.
			l.looks++
			return watch.State{
				Sum:     fmt.Sprintf("%s %d", l.state, l.looks),
				Entries: map[string]string{"index.html": l.state, "logs/access.log": fmt.Sprint(l.looks)},
			}, l.stateOK
		}
		return watch.State{Sum: l.state, Entries: map[string]string{"index.html": l.state}}, l.stateOK
	}
	reload := func() error {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.reloads = append(l.reloads, l.state)
		if l.fail[l.state] {
			return errors.New("the site fails its check")
		}
		return nil
	}
	go func() {
		defer close(done)
		watch.Run(ctx, l.ticks, snapshot, reload, slog.New(slog.NewTextHandler(&l.log, nil)))
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
	// The first look happens before any tick.
	<-l.looked
	return l
}

// look sets the state of the directory and lets Run look at it two times.
func (l *loop) look(state string, err error) {
	l.t.Helper()
	l.mu.Lock()
	l.state, l.stateOK = state, err
	l.mu.Unlock()
	for range 3 {
		// Run takes a tick only when it is back at its select. So when the third tick is taken, the
		// two looks before it are done, and with them a reload.
		select {
		case l.ticks <- time.Time{}:
		case <-time.After(5 * time.Second):
			l.t.Fatal("Run does not take a tick")
		}
	}
}

func (l *loop) want(reloads ...string) {
	l.t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if strings.Join(l.reloads, ",") != strings.Join(reloads, ",") {
		l.t.Fatalf("reloads = %v, want %v", l.reloads, reloads)
	}
}

func TestRunReloadsAStateThatStays(t *testing.T) {
	t.Parallel()
	l := start(t, "a")
	l.look("a", nil)
	l.want()
	// Every call of look is two looks at the same state, so a changed state is loaded.
	l.look("b", nil)
	l.want("b")
	l.look("b", nil)
	l.want("b")
	l.look("c", nil)
	l.want("b", "c")
	// Back to a state that was served before is a change like any other.
	l.look("a", nil)
	l.want("b", "c", "a")
}

func TestRunKeepsTheLastGoodStateAndDoesNotRetryABrokenOne(t *testing.T) {
	t.Parallel()
	l := start(t, "good")
	l.fail["broken"] = true
	l.look("broken", nil)
	l.want("broken")
	// The same broken state is not tried on every look.
	l.look("broken", nil)
	l.look("broken", nil)
	l.want("broken")
	l.look("fixed", nil)
	l.want("broken", "fixed")
}

// TestRunReloadsADirectoryThatNeverComesToRest has a file that changes on every look, as a log
// inside the site does. Two looks never agree. The other change is still picked up, after a
// bounded number of looks, and the log names the file once.
func TestRunReloadsADirectoryThatNeverComesToRest(t *testing.T) {
	t.Parallel()
	l := start(t, "old")
	l.mu.Lock()
	l.restless = true
	l.mu.Unlock()
	// Each call lets Run look three times. No reload before the bound, then one at each bound.
	for range 3 {
		l.look("new", nil)
	}
	l.want()
	for range 6 {
		l.look("new", nil)
	}
	l.mu.Lock()
	reloads := len(l.reloads)
	l.mu.Unlock()
	if want := 27 / watch.MaxUnsettled; reloads != want {
		t.Fatalf("%d reloads after 27 looks that never agree, want %d", reloads, want)
	}
	log := l.log.String()
	if strings.Count(log, "changes on every look") != 1 || !strings.Contains(log, "path=logs/access.log") {
		t.Errorf("the log does not name the file once:\n%s", log)
	}
	// Once the directory rests again, the next change waits for two looks that agree, as before.
	l.mu.Lock()
	l.restless = false
	l.reloads = nil
	l.mu.Unlock()
	l.look("calm", nil)
	l.want("calm")
	l.look("calm", nil)
	l.want("calm")
}

func TestStatesNameWhereTheyDiffer(t *testing.T) {
	t.Parallel()
	a := watch.State{Entries: map[string]string{"index.html": "1", "logs/access.log": "1", "z.txt": "1"}}
	for name, tt := range map[string]struct {
		other map[string]string
		want  string
	}{
		"the same":       {map[string]string{"index.html": "1", "logs/access.log": "1", "z.txt": "1"}, ""},
		"a changed file": {map[string]string{"index.html": "1", "logs/access.log": "2", "z.txt": "1"}, "logs/access.log"},
		"a new file":     {map[string]string{"index.html": "1", "logs/access.log": "1", "z.txt": "1", "a.txt": "1"}, "a.txt"},
		"a removed file": {map[string]string{"index.html": "1", "logs/access.log": "1"}, "z.txt"},
		"two of them":    {map[string]string{"index.html": "2", "logs/access.log": "2", "z.txt": "1"}, "index.html"},
	} {
		if got := a.Differs(watch.State{Entries: tt.other}); got != tt.want {
			t.Errorf("%s: Differs = %q, want %q", name, got, tt.want)
		}
	}
}

func TestRunSurvivesALookThatFails(t *testing.T) {
	t.Parallel()
	l := start(t, "a")
	l.look("", errors.New("the directory is gone"))
	l.look("", errors.New("the directory is gone"))
	l.want()
	l.look("b", nil)
	l.want("b")
}
