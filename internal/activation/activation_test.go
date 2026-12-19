// SPDX-License-Identifier: Apache-2.0

package activation_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/static-server/internal/activation"
)

func lookup(env map[string]string) func(string) string {
	return func(name string) string { return env[name] }
}

func TestParse(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		env  map[string]string
		want []activation.Socket
	}{
		"one socket without a name": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1"},
			[]activation.Socket{{FD: 3, Name: "site"}},
		},
		"one socket with the name of its unit": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1", "LISTEN_FDNAMES": "static-server.socket"},
			[]activation.Socket{{FD: 3, Name: "site"}},
		},
		"one socket named site": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1", "LISTEN_FDNAMES": "site"},
			[]activation.Socket{{FD: 3, Name: "site"}},
		},
		"site and redirect": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2", "LISTEN_FDNAMES": "redirect:site"},
			[]activation.Socket{{FD: 3, Name: "redirect"}, {FD: 4, Name: "site"}},
		},
		"all three": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "3", "LISTEN_FDNAMES": "site:redirect:metrics"},
			[]activation.Socket{{FD: 3, Name: "site"}, {FD: 4, Name: "redirect"}, {FD: 5, Name: "metrics"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := activation.Parse(lookup(tt.env), 42)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("sockets (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		env  map[string]string
		want string
	}{
		"nothing":                     {nil, "not set"},
		"no number of sockets":        {map[string]string{"LISTEN_PID": "42"}, "not set"},
		"no process":                  {map[string]string{"LISTEN_FDS": "1"}, "not set"},
		"another process":             {map[string]string{"LISTEN_PID": "41", "LISTEN_FDS": "1"}, "another one"},
		"a process that is no number": {map[string]string{"LISTEN_PID": "42x", "LISTEN_FDS": "1"}, "another one"},
		"a process with a sign":       {map[string]string{"LISTEN_PID": "-42", "LISTEN_FDS": "1"}, "another one"},
		"no sockets":                  {map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "0"}, "from 1 to 3"},
		"a negative number":           {map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "-1"}, "from 1 to 3"},
		"too many sockets":            {map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "4"}, "from 1 to 3"},
		"a number that overflows":     {map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "99999999999999999999"}, "from 1 to 3"},
		"a number with a space":       {map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1 "}, "from 1 to 3"},
		"two sockets without names":   {map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2"}, "needs LISTEN_FDNAMES"},
		"fewer names than sockets": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2", "LISTEN_FDNAMES": "site"}, "does not name every socket",
		},
		"more names than sockets": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1", "LISTEN_FDNAMES": "site:redirect"}, "does not name every socket",
		},
		"a name the server does not know": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2", "LISTEN_FDNAMES": "site:admin"}, "is not site",
		},
		"a name twice": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2", "LISTEN_FDNAMES": "site:site"}, "two sockets",
		},
		"no site among two": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2", "LISTEN_FDNAMES": "redirect:metrics"}, "no socket has the name site",
		},
		"one socket that is not the site": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1", "LISTEN_FDNAMES": "metrics"}, "no socket has the name site",
		},
		"an empty name among two": {
			map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2", "LISTEN_FDNAMES": "site:"}, "is not site",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := activation.Parse(lookup(tt.env), 42)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Parse = %+v, %v, want an error with %q", got, err, tt.want)
			}
		})
	}
}

// FuzzParse gives any variables to the parser. What it accepts is at most three sockets with the
// numbers from 3 on, each with a known name that no other has, and one of them is the site.
func FuzzParse(f *testing.F) {
	f.Add("42", "1", "")
	f.Add("42", "2", "site:redirect")
	f.Add("42", "3", "metrics:site:redirect")
	f.Add("42", "2", "site:site")
	f.Add("042", "+1", ":")
	f.Add("42", "1", "a:b:c:d")
	f.Fuzz(func(t *testing.T, pid, count, names string) {
		sockets, err := activation.Parse(lookup(map[string]string{
			"LISTEN_PID": pid, "LISTEN_FDS": count, "LISTEN_FDNAMES": names,
		}), 42)
		if err != nil {
			return
		}
		if len(sockets) < 1 || len(sockets) > 3 {
			t.Fatalf("%d sockets", len(sockets))
		}
		seen := map[string]bool{}
		for i, socket := range sockets {
			if socket.FD != 3+i {
				t.Fatalf("socket %d has the number %d", i, socket.FD)
			}
			if socket.Name != activation.Site && socket.Name != activation.Redirect && socket.Name != activation.Metrics {
				t.Fatalf("a socket has the name %q", socket.Name)
			}
			if seen[socket.Name] {
				t.Fatalf("two sockets have the name %q", socket.Name)
			}
			seen[socket.Name] = true
		}
		if !seen[activation.Site] {
			t.Fatal("no socket is the site")
		}
	})
}
