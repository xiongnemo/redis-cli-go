package conformance

import (
	"regexp"
	"strings"
	"testing"
)

func TestVisible(t *testing.T) {
	for in, want := range map[string]string{
		"plain":            "plain",
		"\x1b[0K\r":        `\e[0K\r`,
		"a\tb\x00\xff":     `a\tb\x00\xff`,
		`back\slash $5`:    `back\\slash \$5`,
		"127.0.0.1:6379> ": "127.0.0.1:6379> ",
	} {
		if got := visible(in); got != want {
			t.Errorf("visible(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLines(t *testing.T) {
	got := strings.Join(lines([]byte("a\nb \nc")), "|")
	if want := "a$|b $|c"; got != want {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestDiff(t *testing.T) {
	ref := "1\n2\n3\n4\n5\n6\n7\n8\n"
	ours := "1\n2\n3\n4\nfive\n6\n7\n8\n"
	want := "  ...\n  3$\n  4$\n- 5$\n+ five$\n  6$\n  7$\n  ...\n"
	if got := diff([]byte(ref), []byte(ours)); got != want {
		t.Errorf("diff:\n%s\nwant:\n%s", got, want)
	}
	if got, want := diff([]byte("x"), []byte("x\n")), "- x\n+ x$\n"; got != want {
		t.Errorf("a missing newline: %q, want %q", got, want)
	}
}

func TestCompare(t *testing.T) {
	c := &Case{Masks: []*regexp.Regexp{regexp.MustCompile(`\d+ms`)}, Files: []string{"h"}}
	ref := &result{exit: "exit 0", stdout: []byte("took 3ms\n"), files: map[string][]byte{"h": []byte("x")}}
	ours := &result{exit: "exit 0", stdout: []byte("took 12ms\n"), files: map[string][]byte{"h": []byte("x")}}
	if d := compare(c, ref, ours); d != "" {
		t.Errorf("masked outputs differ:\n%s", d)
	}
	ours.exit, ours.files = "exit 1", map[string][]byte{}
	d := compare(c, ref, ours)
	for _, want := range []string{"exit status differs", "- exit 0", "+ exit 1", "file h differs", `+ \x00(no such file)`} {
		if !strings.Contains(d, want) {
			t.Errorf("compare: no %q in\n%s", want, d)
		}
	}
}
