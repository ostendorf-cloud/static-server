// SPDX-License-Identifier: Apache-2.0

package settings_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/static-server/internal/settings"
)

// withTLS is the environment of a server that speaks TLS, plus the given variables.
func withTLS(extra map[string]string) map[string]string {
	env := map[string]string{"TLS_CERT_FILE": "tls.crt", "TLS_KEY_FILE": "tls.key", "LISTEN_ADDR": ":8443"}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func TestTheRedirectListenerIsOffByDefault(t *testing.T) {
	t.Parallel()
	s, err := load(t, "", withTLS(map[string]string{"PUBLIC_URL": "https://example.com"}), settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s.RedirectAddr != "" || s.RedirectHosts != nil || s.SocketActivation {
		t.Errorf("the redirect listener or socket activation is on without a setting: %+v", s)
	}
}

func TestTheRedirectHostsAreFixed(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		env  map[string]string
		want []string
	}{
		"the host of an https public address": {
			map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "PUBLIC_URL": "https://example.com/app"},
			[]string{"example.com"},
		},
		"the host and port of an https public address": {
			map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "PUBLIC_URL": "https://example.com:8443"},
			[]string{"example.com:8443"},
		},
		"a list": {
			map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "example.com, www.example.com:8443 ,192.0.2.1"},
			[]string{"example.com", "www.example.com:8443", "192.0.2.1"},
		},
		"a list wins over the public address": {
			map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "www.example.com", "PUBLIC_URL": "https://example.com"},
			[]string{"www.example.com"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, err := load(t, "", withTLS(tt.env), settings.Options{})
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if diff := cmp.Diff(tt.want, s.RedirectHosts); diff != "" || s.RedirectAddr != ":8080" {
				t.Errorf("address %q, hosts (-want +got):\n%s", s.RedirectAddr, diff)
			}
		})
	}
}

func TestTheRedirectListenerRefusals(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		env  map[string]string
		want string
	}{
		"without TLS": {
			map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "example.com", "TLS_CERT_FILE": "", "TLS_KEY_FILE": ""},
			"needs TLS_CERT_FILE",
		},
		"hosts without the listener":      {map[string]string{"REDIRECT_HOSTS": "example.com"}, "needs REDIRECT_LISTEN_ADDR"},
		"no host and no public address":   {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080"}, "is required unless"},
		"no host and a plain http public": {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "PUBLIC_URL": "http://example.com"}, "is required unless"},
		"an address that is none":         {map[string]string{"REDIRECT_LISTEN_ADDR": "nope", "REDIRECT_HOSTS": "example.com"}, "REDIRECT_LISTEN_ADDR"},
		"the port of the site":            {map[string]string{"REDIRECT_LISTEN_ADDR": ":8443", "REDIRECT_HOSTS": "example.com"}, "must differ"},
		"the port of the metrics": {
			map[string]string{"REDIRECT_LISTEN_ADDR": "127.0.0.1:9091", "METRICS_LISTEN_ADDR": ":9091", "REDIRECT_HOSTS": "example.com"},
			"must differ",
		},
		"a host in upper case":        {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "Example.com"}, "is not a host"},
		"a host with a scheme":        {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "https://example.com"}, "is not a host"},
		"a host with a path":          {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "example.com/x"}, "is not a host"},
		"a host with a user":          {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "example.com@other.example"}, "is not a host"},
		"a wildcard":                  {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "*.example.com"}, "is not a host"},
		"every host":                  {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "*"}, "is not a host"},
		"an empty entry":              {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "example.com,,www.example.com"}, "is not a host"},
		"a port that is none":         {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "example.com:https"}, "is not a host"},
		"a space inside":              {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "example.com other.example"}, "is not a host"},
		"a placeholder":               {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "__ss_origin__.invalid"}, "is not a host"},
		"a host twice":                {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": "example.com,example.com:8443"}, "twice"},
		"too many hosts":              {map[string]string{"REDIRECT_LISTEN_ADDR": ":8080", "REDIRECT_HOSTS": strings.Repeat("example.com,", 40)}, "more than 32"},
		"socket activation by a word": {map[string]string{"SOCKET_ACTIVATION": "systemd"}, "SOCKET_ACTIVATION"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, err := load(t, "", withTLS(tt.env), settings.Options{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Load = %+v, %v, want an error with %q", s.RedirectHosts, err, tt.want)
			}
		})
	}
}
