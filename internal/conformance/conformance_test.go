package conformance

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestConformance(t *testing.T) {
	refDir, ours := os.Getenv("REDIS_REF_DIR"), os.Getenv("REDIS_CLI_GO")
	if refDir == "" || ours == "" {
		t.Skip(`REDIS_REF_DIR and REDIS_CLI_GO are not set: the cases run in CI (AGENTS.md, "Testing")`)
	}
	cases, err := Load("testdata")
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHarness(refDir, ours)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(h.root) })
	self := ours == "self"
	reportDir := os.Getenv("CONFORMANCE_REPORT_DIR")

	var tally tally
	t.Run("case", func(t *testing.T) {
		for i, c := range cases {
			t.Run(c.File+"/"+c.Name, func(t *testing.T) {
				if !c.RunsOn(runtime.GOOS) {
					t.Skipf("%s: not a case for %s", c.Where(), runtime.GOOS)
				}
				t.Parallel()
				o, msg := h.check(i, c, self, reportDir)
				tally.add(c.File, o)
				switch o {
				case failed:
					t.Errorf("%s\n%s", c.Where(), msg)
				case pending:
					t.Skipf("%s: pending: %s", c.Where(), c.Pending)
				}
			})
		}
	})
	if summary := os.Getenv("GITHUB_STEP_SUMMARY"); summary != "" {
		version := "?"
		if out, err := exec.Command(h.ref, "-v").Output(); err == nil {
			if f := strings.Fields(string(out)); len(f) > 1 {
				version = f[1]
			}
		}
		if err := appendFile(summary, tally.markdown(version, self)); err != nil {
			t.Error(err)
		}
	}
}

type outcome int

const (
	matched outcome = iota
	pending
	failed
)

// check runs both sides of a case and judges it.
func (h *harness) check(index int, c *Case, self bool, reportDir string) (outcome, string) {
	p := h.place(index)
	if c.TLS {
		certs, err := h.certs()
		if err != nil {
			return failed, fmt.Sprintf("the certificates: %v", err)
		}
		p.certs = certs
	}
	if c.Shared {
		stop, err := h.startServers(c, p)
		if err != nil {
			return failed, fmt.Sprintf("the servers: %v", err)
		}
		defer stop()
		// The keyspace's order (SCAN's) changes while the server still
		// rehashes what setup added: wait for that to end.
		if !c.NoServer && c.Nodes == 0 {
			settleRehash(p.port)
		}
	}
	ref, err := h.run(c, h.ref, p, c.Shared)
	if err != nil {
		return failed, fmt.Sprintf("the reference: %v", err)
	}
	ours, err := h.run(c, h.ours, p, c.Shared)
	var differences string
	if err != nil {
		differences = fmt.Sprintf("redis-cli-go: %v\n", err)
		if ours == nil {
			ours = &result{}
		}
	}
	differences += compare(c, ref, ours)
	isPending := c.Pending != "" && !self
	switch {
	case differences == "" && isPending:
		return failed, "matches the reference now: remove its pending"
	case differences == "":
		return matched, ""
	}
	if err := writeReport(reportDir, c, ref, ours, differences); err != nil {
		differences += fmt.Sprintf("(writing the report: %v)\n", err)
	}
	if isPending {
		return pending, differences
	}
	return failed, differences
}

type tally struct {
	mu     sync.Mutex
	counts map[string]*[3]int // per file: matched, pending, failed
}

func (t *tally) add(file string, o outcome) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.counts == nil {
		t.counts = map[string]*[3]int{}
	}
	if t.counts[file] == nil {
		t.counts[file] = new([3]int)
	}
	t.counts[file][o]++
}

func (t *tally) markdown(version string, self bool) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var total [3]int
	for _, c := range t.counts {
		for i := range total {
			total[i] += c[i]
		}
	}
	var b strings.Builder
	if self {
		fmt.Fprintf(&b, "### The cases are deterministic\n\nredis-cli %s against itself: %d cases match, %d do not.\n\n", version, total[matched], total[failed])
		return b.String()
	}
	fmt.Fprintf(&b, "### Conformance with redis-cli %s\n\n", version)
	fmt.Fprintf(&b, "| file | match | pending | failed |\n|---|--:|--:|--:|\n")
	files := make([]string, 0, len(t.counts))
	for f := range t.counts {
		files = append(files, f)
	}
	slices.Sort(files)
	for _, f := range files {
		c := t.counts[f]
		fmt.Fprintf(&b, "| %s | %d | %d | %d |\n", f, c[matched], c[pending], c[failed])
	}
	fmt.Fprintf(&b, "| **all** | **%d** | **%d** | **%d** |\n\n", total[matched], total[pending], total[failed])
	return b.String()
}

func appendFile(path, s string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(s); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
