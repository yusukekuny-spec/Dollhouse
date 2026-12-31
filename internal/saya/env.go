package saya

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Programs that Saya starts for the user (modules and other AI programs) get
// only these from Saya's own environment, so that tokens and keys in it, such
// as HF_TOKEN, GITHUB_TOKEN or SSH_AUTH_SOCK, do not reach them. The user can
// name more on the module's or program's tab.
var passedEnv = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "TZ", "TMPDIR",
	"DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS",
	// How to reach the internet and which certificates to trust, so that a
	// module behind a company proxy can still download what it needs.
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY",
	"http_proxy", "https_proxy", "no_proxy", "all_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR"}

// OPENAI_ is not passed: it would hand the user's own OpenAI keys to every
// program Saya starts. Modules get the two OpenAI names they need from bring.
// Nor is SAYA_: a worker's SAYA_KEY in the shell that started Saya would reach
// every program. Modules get SAYA_URL, SAYA_KEY and SAYA_MODULE from bring.
var passedPrefixes = []string{"LC_", "XDG_"}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// childEnv is the environment of a program Saya starts: what passes from
// Saya's own, the names the user added, then set.
func childEnv(more []string, set ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		ok := slices.Contains(passedEnv, name) || slices.Contains(more, name) ||
			slices.ContainsFunc(passedPrefixes, func(p string) bool { return strings.HasPrefix(name, p) })
		if ok && !slices.ContainsFunc(set, func(s string) bool { return strings.HasPrefix(s, name+"=") }) {
			out = append(out, kv)
		}
	}
	return append(out, set...)
}

// checkEnvNames cleans the names the user added.
func checkEnvNames(names []string) ([]string, error) {
	out := []string{}
	for _, n := range names {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		if !envName.MatchString(n) {
			return nil, fmt.Errorf("%q is not the name of a setting such as HF_TOKEN", n)
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}
