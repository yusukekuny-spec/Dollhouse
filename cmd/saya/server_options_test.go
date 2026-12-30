package main

import "testing"

func TestRejectMisplacedServerFlags(t *testing.T) {
	for _, args := range [][]string{
		{"version", "--network"}, {"check", "--from", "/tmp"},
		{"install", "--port", "8455"}, {"serve", "--listen", "127.0.0.1"},
		{"serve", "--network", "--port", "65535"},
		{"serve", "--network", "--listen="},
	} {
		if run(args) == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
