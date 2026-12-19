// SPDX-License-Identifier: Apache-2.0

// Package watch notices that the files of a site changed, for local
// development. It looks at the directory at an interval and compares what it
// sees: names, sizes and modification times. It asks the system for no events,
// so it needs no library and works the same on every system.
package watch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"slices"
	"testing/fstest"
	"time"
)

// Interval is how often the server looks at the directory.
const Interval = 500 * time.Millisecond

// MaxEntries bounds the files and directories of one look, so a huge or endless tree cannot keep
// the server busy.
const MaxEntries = 200_000

// errTooLarge stops a walk that passed MaxEntries.
var errTooLarge = fmt.Errorf("the directory has more than %d entries", MaxEntries)

// A look reads the content of files up to MaxHashedFile bytes, and at most MaxHashedLook bytes in
// all, so a look stays cheap on a large site.
const (
	MaxHashedFile = 256 << 10
	MaxHashedLook = 32 << 20
)

// Snapshot returns a short text that changes when a file below fsys is added, removed, renamed or
// written, or when its type changes. It follows no link: a link counts as itself, and its target
// counts where it lies. extra is added as it is, for files outside the directory.
//
// A change that keeps the size and the modification time of a file is seen in two ways. Where
// the system has them, the number of the file and the time of its last change of any kind are
// part of the state: a program cannot set that time. And the content of small files is part of
// the state on every system.
func Snapshot(fsys fs.FS, extra ...string) (string, error) {
	state, err := Look(fsys, extra...)
	return state.Sum, err
}

// State is what one look at the directory saw.
type State struct {
	// Sum is the short text of Snapshot.
	Sum string
	// Entries holds what the look saw of each name. Two looks differ at the names whose text
	// differs, which tells which file keeps changing.
	Entries map[string]string
}

// Differs returns one name that this state and another one do not agree on, the first in order,
// or "" when they agree.
func (s State) Differs(other State) string {
	var names []string
	for name, text := range s.Entries {
		if other.Entries[name] != text {
			names = append(names, name)
		}
	}
	for name := range other.Entries {
		if _, known := s.Entries[name]; !known {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return slices.Min(names)
}

// Look looks at the directory once. See Snapshot for what counts.
func Look(fsys fs.FS, extra ...string) (State, error) {
	state := State{Entries: map[string]string{}}
	var hashed int64
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			// A file that vanished during the look is a change, and the next look shows it.
			if errors.Is(err, fs.ErrNotExist) {
				state.Entries[name] = "gone"
				return nil
			}
			return err
		}
		if len(state.Entries) >= MaxEntries {
			return errTooLarge
		}
		// A link counts by where it points, not by the times of what it points to: some systems
		// report those for a link, and they change when a file outside the directory changes.
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := fs.ReadLink(fsys, name)
			if err != nil {
				target = "unreadable"
			}
			state.Entries[name] = fmt.Sprintf("link %q", target)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				state.Entries[name] = "gone"
				return nil
			}
			return err
		}
		// A directory counts by its name and its type alone. What it holds is walked, so a file
		// that comes or goes is seen there, and some systems write the times of a directory late.
		if d.IsDir() {
			state.Entries[name] = fmt.Sprintf("%o directory", info.Mode().Type())
			return nil
		}
		size := info.Size()
		text := fmt.Sprintf("%o %d %d %s", info.Mode(), size, info.ModTime().UnixNano(), identity(info))
		// A tool can write a file again with the same size and set its old time. The content of
		// a small file is part of the state, so such a change is seen on every system.
		if d.Type().IsRegular() && size <= MaxHashedFile && hashed+size <= MaxHashedLook {
			data, what := readSmall(fsys, name)
			hashed += int64(len(data))
			text += " " + what
		}
		state.Entries[name] = text
		return nil
	})
	if err != nil {
		return State{}, fmt.Errorf("look at the site directory: %w", err)
	}
	names := make([]string, 0, len(state.Entries))
	for name := range state.Entries {
		names = append(names, name)
	}
	slices.Sort(names)
	hash := sha256.New()
	for _, name := range names {
		_, _ = fmt.Fprintf(hash, "%q %s\n", name, state.Entries[name])
	}
	for _, text := range extra {
		_, _ = fmt.Fprintf(hash, "extra %q\n", text)
	}
	state.Sum = hex.EncodeToString(hash.Sum(nil))
	return state, nil
}

// readSmall reads a small file for a look and returns its bytes and what the look notes of them.
// The file can be replaced between the listing and the read. So the type is that of the opened
// file, and the read stops after MaxHashedFile bytes: a pipe or a device is noted as such and not
// read, and a file that grows is not read to its end. Nothing here fails the look: what could not
// be read is noted, and the next look shows whether it stays that way.
func readSmall(fsys fs.FS, name string) (data []byte, what string) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, "unreadable"
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, "no regular file"
	}
	data, err = io.ReadAll(io.LimitReader(f, MaxHashedFile+1))
	if err != nil {
		return nil, "unreadable"
	}
	return data, fmt.Sprintf("content %x", sha256.Sum256(data))
}

// MaxBytes bounds the files that Copy holds in memory.
const MaxBytes = 1 << 30

// Copy reads the files, directories and links below fsys into memory and returns them as a file
// system. Watch mode serves from such a copy: a file that changes on disk does not reach a
// visitor before the changed site passed its check, and a site that fails keeps being served
// from the last good copy.
func Copy(fsys fs.FS) (fs.FS, error) {
	files := fstest.MapFS{}
	var entries int
	var total int64
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if entries++; entries > MaxEntries {
			return errTooLarge
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		file := &fstest.MapFile{Mode: info.Mode(), ModTime: info.ModTime()}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(fsys, name)
			if err != nil {
				return err
			}
			file.Data = []byte(target)
		case d.Type().IsRegular():
			if total += info.Size(); total > MaxBytes {
				return fmt.Errorf("the site has more than %d bytes: watch mode holds it in memory", MaxBytes)
			}
			if file.Data, err = fs.ReadFile(fsys, name); err != nil {
				return err
			}
		case !d.IsDir():
			// A device, a pipe or a socket is no part of a site.
			return nil
		}
		files[name] = file
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the site directory into memory: %w", err)
	}
	return files, nil
}

// Run looks at the site on every tick until ctx ends. When the snapshot differs from the one of
// the last reload and is the same on two looks in a row, it calls reload. The two looks keep a
// build that is still writing its files from being loaded half done.
//
// A reload that fails is logged, and the server keeps what it serves. The failed state is not
// tried again until the files change once more. A look that fails is logged once per failure
// in a row.
//
// A file that changes on every look, such as a log inside the site, would keep two looks from
// ever agreeing. After MaxUnsettled looks in a row that disagree, Run reloads anyway and logs
// once which name keeps changing, so the other changes are still picked up.
func Run(ctx context.Context, ticks <-chan time.Time, look func() (State, error), reload func() error, logger *slog.Logger) {
	loaded, err := look()
	if err != nil {
		logger.WarnContext(ctx, "watch", "error", err)
	}
	var pending State
	failing, unsettled, warned := err != nil, 0, false
	load := func() {
		if err := reload(); err != nil {
			logger.ErrorContext(ctx, "the changed site is not served: the server keeps the last good state", "error", err)
			return
		}
		logger.InfoContext(ctx, "the site changed and was read again")
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
		current, err := look()
		if err != nil {
			if !failing {
				logger.WarnContext(ctx, "watch", "error", err)
			}
			failing, pending, unsettled = true, State{}, 0
			continue
		}
		failing = false
		switch {
		case current.Sum == loaded.Sum:
			pending, unsettled, warned = State{}, 0, false
		case current.Sum == pending.Sum:
			loaded, pending, unsettled = current, State{}, 0
			load()
		case unsettled+1 >= MaxUnsettled:
			// The directory does not come to rest. The state of this look is loaded as it is.
			if !warned {
				warned = true
				logger.WarnContext(ctx, "a file of the site changes on every look, so the server reads the site again without waiting for it: keep files that change all the time out of the site directory",
					"path", current.Differs(pending))
			}
			loaded, pending, unsettled = current, State{}, 0
			load()
		default:
			// A new state. The next look must agree with it.
			pending = current
			unsettled++
		}
	}
}

// MaxUnsettled is how many looks in a row may each see another state before the server reads
// the site again without waiting for two looks that agree.
const MaxUnsettled = 10
