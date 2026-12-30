package saya

import (
	"slices"
	"testing"
)

// Proxy and certificate settings reach the programs Saya starts; keys do not.
func TestChildEnvKeepsProxies(t *testing.T) {
	pass := map[string]string{
		"HTTP_PROXY": "http://proxy:3128", "HTTPS_PROXY": "http://proxy:3128", "NO_PROXY": "localhost",
		"ALL_PROXY": "socks5://proxy:1080", "http_proxy": "http://proxy:3128", "https_proxy": "http://proxy:3128",
		"no_proxy": "localhost", "all_proxy": "socks5://proxy:1080",
		"SSL_CERT_FILE": "/etc/ca.pem", "SSL_CERT_DIR": "/etc/certs",
	}
	for k, v := range pass {
		t.Setenv(k, v)
	}
	t.Setenv("OPENAI_API_KEY", "sk-secret")
	t.Setenv("OPENAI_BASE_URL", "https://api.openai.com")
	t.Setenv("HF_TOKEN", "hf-secret")
	env := childEnv(nil, "SAYA_KEY=saya-x")
	for k, v := range pass {
		if !slices.Contains(env, k+"="+v) {
			t.Errorf("%s did not reach the program", k)
		}
	}
	for _, kv := range env {
		for _, bad := range []string{"OPENAI_API_KEY=", "OPENAI_BASE_URL=", "HF_TOKEN="} {
			if len(kv) >= len(bad) && kv[:len(bad)] == bad {
				t.Errorf("%s reached the program", bad)
			}
		}
	}
	if !slices.Contains(env, "SAYA_KEY=saya-x") {
		t.Error("the set value is missing")
	}
}
