package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/xiongnemo/redis-cli-go/internal/version"
)

func TestVersion(t *testing.T) {
	for _, name := range []string{"redis-cli-go", "redis-cli"} {
		for _, flag := range []string{"-v", "--version"} {
			var stdout, stderr bytes.Buffer
			if code := run(name, []string{flag}, &stdout, &stderr); code != 0 {
				t.Fatalf("%s %s: exit %d, stderr %q", name, flag, code, stderr.String())
			}
			if got := strings.TrimSuffix(stdout.String(), "\n"); got != version.Describe(name) {
				t.Errorf("%s %s: %q, want %q", name, flag, got, version.Describe(name))
			}
		}
	}
}

func TestProgramName(t *testing.T) {
	cases := map[string]string{
		"redis-cli-go":                "redis-cli-go",
		"redis-cli":                   "redis-cli",
		"/usr/bin/redis-cli-go":       "redis-cli-go",
		"./redis-cli":                 "redis-cli",
		"":                            "redis-cli-go",
		"/":                           "redis-cli-go",
		"redis-cli-go.exe.old":        "redis-cli-go.exe.old",
		"/opt/redis-cli-go.v2/client": "client",
	}
	if runtime.GOOS == "windows" {
		for arg0, want := range map[string]string{
			`C:\Users\me\scoop\apps\redis-cli-go\current\redis-cli-go.exe`: "redis-cli-go",
			`redis-cli.exe`:  "redis-cli",
			`REDIS-CLI.EXE`:  "REDIS-CLI",
			`.\redis-cli-go`: "redis-cli-go",
			`C:\`:            "redis-cli-go",
			`.exe`:           ".exe",
		} {
			cases[arg0] = want
		}
	} else {
		// Only Windows drops the extension.
		cases["/usr/local/bin/redis-cli.exe"] = "redis-cli.exe"
	}
	for arg0, want := range cases {
		if got := programName(arg0); got != want {
			t.Errorf("programName(%q) = %q, want %q", arg0, got, want)
		}
	}
}
