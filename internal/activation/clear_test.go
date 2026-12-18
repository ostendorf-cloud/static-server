// SPDX-License-Identifier: Apache-2.0

package activation_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/activation"
)

func TestClearRemovesEveryVariableOfSystemd(t *testing.T) {
	t.Parallel()
	env := map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1", "LISTEN_FDNAMES": "site", "PATH": "/bin"}
	activation.Clear(func(name string) error {
		delete(env, name)
		return nil
	})
	if len(env) != 1 || env["PATH"] != "/bin" {
		t.Errorf("after Clear the environment is %v", env)
	}
	// What Parse reads is what Clear removes, and a removal that fails does not stop the others.
	var asked []string
	activation.Clear(func(name string) error {
		asked = append(asked, name)
		return errors.New("not set")
	})
	if !slices.Equal(asked, activation.Variables()) {
		t.Errorf("Clear asked for %v, want %v", asked, activation.Variables())
	}
	if _, err := activation.Parse(func(name string) string { return env[name] }, 42); err == nil {
		t.Error("Parse finds sockets after Clear")
	}
}
