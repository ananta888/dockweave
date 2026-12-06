package api

import "testing"

func TestValidLocalBaseURL(t *testing.T) {
	ok := []string{"http://172.17.0.1:8085/v1", "https://models.example.com/v1", "http://host.docker.internal:11434/v1"}
	bad := []string{"", "ftp://x/v1", "http://127.0.0.1:8085/v1", "http://localhost:8085/v1", "http://[::1]:1/v1",
		"http://user:pw@172.17.0.1/v1", "http://172.17.0.1/v1?key=x", "172.17.0.1:8085"}
	for _, u := range ok {
		if err := validLocalBaseURL(u); err != nil {
			t.Errorf("%s: unexpected error %v", u, err)
		}
	}
	for _, u := range bad {
		if validLocalBaseURL(u) == nil {
			t.Errorf("%s: accepted", u)
		}
	}
	for _, m := range []string{"inkling-2-mini-agent", "qwen3:8b", "org/model-1.5"} {
		if !localModelRe.MatchString(m) {
			t.Errorf("model %q rejected", m)
		}
	}
	for _, m := range []string{"", "-x", "a b", "x\"y"} {
		if localModelRe.MatchString(m) {
			t.Errorf("model %q accepted", m)
		}
	}
}
