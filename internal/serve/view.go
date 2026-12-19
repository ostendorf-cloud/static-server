// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/static-server/internal/settings"
)

// maxLinks is how many links one path may pass through, and how deep a walk may go through links.
const maxLinks = 40

// atomicWriter matches the folders that Kubernetes writes for a mounted ConfigMap or Secret: the
// link ..data and the folders named with a time stamp. They are the one kind of hidden name that
// the target of a link may have.
var atomicWriter = regexp.MustCompile(`^(\.\.data|\.\.[0-9_.]+)$`)

// view is the list of names the server may serve, built once at start. A name that passes through
// a link maps to the real file it leads to. Every rule has been applied to the name and to the
// target, so serving needs no look at the disk to decide.
type view struct {
	// files maps a served name to the name of the regular file that holds its content.
	files map[string]string
	// dirs holds the served names of directories.
	dirs map[string]bool
	// targets holds the real files that a served name leads to. A precompressed copy is served
	// only when it is one of them.
	targets map[string]bool
}

// Unserved reports whether a file or a directory can never be served under any name, so the
// server does not need to read it: its own name starts with a dot, and it is neither
// /.well-known nor a folder of a Kubernetes mount. It is the coarse form of hiddenOK, which
// decides for each served name.
func Unserved(name string) bool {
	base := path.Base(name)
	return strings.HasPrefix(base, ".") && base != wellKnownDir && !atomicWriter.MatchString(base)
}

// hiddenOK reports whether a path may be served: no segment starts with a dot, except a listed
// name below /.well-known/. A target may also pass through the folders of a Kubernetes mount.
func hiddenOK(name string, wellKnown map[string]bool, target bool) bool {
	segments := strings.Split(name, "/")
	for i, segment := range segments {
		if !strings.HasPrefix(segment, ".") {
			continue
		}
		if target && atomicWriter.MatchString(segment) && i < len(segments)-1 {
			continue
		}
		if i == 0 && segment == wellKnownDir && ((len(segments) == 1 && len(wellKnown) > 0) || (len(segments) > 1 && wellKnown[segments[1]])) {
			continue
		}
		return false
	}
	return true
}

// realPath resolves every link of a path inside the root and returns the real name. A link that
// points out of the root, a loop and a missing file are errors.
func realPath(fsys fs.FS, name string) (string, error) {
	pending := strings.Split(name, "/")
	var done []string
	links := 0
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]
		if part == "" || part == "." {
			continue
		}
		current := path.Join(append(append([]string{}, done...), part)...)
		info, err := fs.Lstat(fsys, current)
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			done = append(done, part)
			continue
		}
		links++
		if links > maxLinks {
			return "", errors.New("too many links")
		}
		target, err := fs.ReadLink(fsys, current)
		if err != nil {
			return "", err
		}
		// A system writes the target of a link in its own form: Windows with backslashes and
		// with drives. The names of the site use slashes, so the target is brought into that form
		// first, and a target with a drive counts as absolute like one that starts at the root.
		if filepath.IsAbs(target) || filepath.VolumeName(target) != "" {
			return "", errors.New("a link with an absolute target")
		}
		if target = filepath.ToSlash(target); path.IsAbs(target) {
			return "", errors.New("a link with an absolute target")
		}
		next := path.Join(path.Dir(current), target)
		if next == ".." || strings.HasPrefix(next, "../") {
			return "", errors.New("a link that leaves the site directory")
		}
		pending = append(strings.Split(next, "/"), pending...)
		done = nil
	}
	return path.Join(done...), nil
}

// buildView walks the tree and follows every link once. A name or a target that breaks a rule is
// left out, so it answers 404.
func buildView(fsys fs.FS, wellKnown map[string]bool, private []string, withheld []settings.Content) (*view, error) {
	v := &view{files: map[string]string{}, dirs: map[string]bool{".": true}, targets: map[string]bool{}}
	// A private file is left out under its own name and under the name of every link to it. The
	// comparison ignores case, because some file systems do.
	isPrivate := func(target string) bool {
		return slices.ContainsFunc(private, func(p string) bool { return strings.EqualFold(p, target) })
	}
	var walk func(alias, dir string, depth int, seen map[string]bool) error
	walk = func(alias, dir string, depth int, seen map[string]bool) error {
		if depth > maxLinks {
			return nil
		}
		entries, err := fs.ReadDir(fsys, dir)
		if err != nil {
			return fmt.Errorf("read the directory %s: %w", dir, err)
		}
		for _, entry := range entries {
			name := path.Join(alias, entry.Name())
			target := path.Join(dir, entry.Name())
			if alias == "." {
				name = entry.Name()
			}
			if dir == "." {
				target = entry.Name()
			}
			if !hiddenOK(name, wellKnown, false) {
				continue
			}
			switch {
			case entry.Type()&fs.ModeSymlink != 0:
				resolved, err := realPath(fsys, target)
				if err != nil {
					continue
				}
				info, err := fs.Lstat(fsys, resolved)
				if err != nil || !hiddenOK(resolved, wellKnown, true) || isPrivate(resolved) {
					continue
				}
				switch {
				case info.IsDir():
					if seen[resolved] {
						continue
					}
					v.dirs[name] = true
					next := map[string]bool{resolved: true}
					for k := range seen {
						next[k] = true
					}
					if err := walk(name, resolved, depth+1, next); err != nil {
						return err
					}
				case info.Mode().IsRegular():
					v.files[name] = resolved
				}
			case entry.IsDir():
				if seen[target] {
					continue
				}
				v.dirs[name] = true
				if err := walk(name, target, depth, seen); err != nil {
					return err
				}
			case entry.Type().IsRegular():
				if hiddenOK(target, wellKnown, true) && !isPrivate(target) {
					v.files[name] = target
				}
			}
		}
		return nil
	}
	if err := walk(".", ".", 0, map[string]bool{}); err != nil {
		return nil, err
	}
	// A file that holds what must stay private is left out under every name that leads to it.
	held := map[string]bool{}
	for name, target := range v.files {
		is, known := held[target]
		if !known {
			is = isWithheld(fsys, target, withheld)
			held[target] = is
		}
		if is {
			delete(v.files, name)
			continue
		}
		v.targets[target] = true
	}
	return v, nil
}

// isWithheld reports whether a file holds exactly the bytes of one of the withheld contents. It
// reads only a file of the same size. A file that cannot be read is withheld too.
func isWithheld(fsys fs.FS, name string, withheld []settings.Content) bool {
	if len(withheld) == 0 {
		return false
	}
	info, err := fs.Stat(fsys, name)
	if err != nil {
		return true
	}
	if !slices.ContainsFunc(withheld, func(c settings.Content) bool { return c.Size == info.Size() }) {
		return false
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return true
	}
	sum := sha256.Sum256(data)
	return slices.ContainsFunc(withheld, func(c settings.Content) bool {
		return c.Size == int64(len(data)) && c.Sum == sum
	})
}
