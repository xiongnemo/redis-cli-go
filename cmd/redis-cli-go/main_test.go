package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/xiongnemo/redis-cli-go/internal/version"
)

func TestVersion(t *testing.T) {
	for _, flag := range []string{"-v", "--version"} {
		var stdout, stderr bytes.Buffer
		if code := run([]string{flag}, &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit %d, stderr %q", flag, code, stderr.String())
		}
		if got := strings.TrimSuffix(stdout.String(), "\n"); got != version.Describe() {
			t.Errorf("%s: %q, want %q", flag, got, version.Describe())
		}
	}
}
