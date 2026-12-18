// SPDX-License-Identifier: Apache-2.0

package activation_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestTheGuideShowsTheUnitsOfTheRepository compares the units in the guide, in both languages,
// with the files in build/systemd. A check installs those files on a real systemd, so the guide
// shows units that were run.
func TestTheGuideShowsTheUnitsOfTheRepository(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path) //nolint:gosec // A path of the repository.
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	var units []string
	for _, name := range []string{"static-server.socket", "static-server.service"} {
		unit := read(filepath.Join(root, "build", "systemd", name))
		// The guide shows a unit without the license line.
		units = append(units, strings.TrimPrefix(unit, "# SPDX-License-Identifier: Apache-2.0\n"))
	}
	block := regexp.MustCompile("(?s)```ini\n(.*?)```")
	for _, page := range []string{
		filepath.Join(root, "docs", "02.guides", "8.run-as-a-systemd-service.md"),
		filepath.Join(root, "docs", "de", "02.guides", "8.run-as-a-systemd-service.md"),
	} {
		var shown []string
		for _, match := range block.FindAllStringSubmatch(read(page), -1) {
			var lines []string
			for line := range strings.SplitSeq(match[1], "\n") {
				lines = append(lines, strings.TrimPrefix(line, "   "))
			}
			shown = append(shown, strings.TrimRight(strings.Join(lines, "\n"), "\n")+"\n")
		}
		if diff := cmp.Diff(units, shown); diff != "" {
			t.Errorf("%s shows other units than build/systemd (-files +guide):\n%s", page, diff)
		}
	}
}
