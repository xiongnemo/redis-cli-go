package main

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/xiongnemo/redis-cli-go/internal/version"
)

// The test binary is the program when this is set, so a test can run it
// under any argv[0].
const asMain = "REDIS_CLI_GO_TEST_AS_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(asMain) == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

// run runs the program as name with args, and returns its stdout.
func run(t *testing.T, name string, args ...string) (string, string, int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Args[0] = name
	cmd.Env = append(os.Environ(), asMain+"=1")
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return stdout.String(), stderr.String(), code
}

func TestVersion(t *testing.T) {
	for _, name := range []string{"redis-cli-go", "redis-cli"} {
		for _, flag := range []string{"-v", "--version"} {
			stdout, stderr, code := run(t, name, flag)
			if code != 0 {
				t.Fatalf("%s %s: exit %d, stderr %q", name, flag, code, stderr)
			}
			if got := strings.TrimSuffix(stdout, "\n"); got != version.Describe(name) {
				t.Errorf("%s %s: %q, want %q", name, flag, got, version.Describe(name))
			}
		}
	}
}

func TestHelpNamesItself(t *testing.T) {
	stdout, _, code := run(t, "redis-cli-go", "--help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	first, rest, _ := strings.Cut(stdout, "\n")
	if want := "redis-cli-go " + version.Current().String(); first != want {
		t.Errorf("first line %q, want %q", first, want)
	}
	if !strings.Contains(rest, "Usage: redis-cli-go [OPTIONS]") || strings.Contains(rest, "redis-cli ") {
		t.Errorf("help does not use the program's name:\n%s", rest)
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
