package conformance

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// A stream is one thing both runs produced, compared as bytes.
type stream struct {
	name      string
	ref, ours []byte
}

const noFile = "\x00(no such file)"

// streams lists what is compared, masked.
func streams(c *Case, ref, ours *result) []stream {
	s := []stream{
		{"exit status", []byte(ref.exit), []byte(ours.exit)},
		{"stdout", ref.stdout, ours.stdout},
		{"stderr", ref.stderr, ours.stderr},
	}
	if c.TTY.Any() {
		s = append(s, stream{"terminal", ttyNoise(ref.tty), ttyNoise(ours.tty)})
	}
	file := func(r *result, name string) []byte {
		if data, ok := r.files[name]; ok {
			return data
		}
		return []byte(noFile)
	}
	for _, f := range c.Files {
		s = append(s, stream{"file " + f, file(ref, f), file(ours, f)})
	}
	for i := range s {
		s[i].ref, s[i].ours = mask(c, s[i].ref), mask(c, s[i].ours)
		if c.SortStdout && s[i].name == "stdout" || c.SortTerminal && s[i].name == "terminal" {
			s[i].ref, s[i].ours = sortLines(s[i].ref), sortLines(s[i].ours)
		}
	}
	return s
}

// ttyNoise undoes what the system's terminal adds by itself. macOS's
// (xnu's tty.c) doubles the CR of a newline (ONLCR) that its output queue
// fills up at, whoever writes it; Linux's adds nothing.
func ttyNoise(b []byte) []byte {
	if runtime.GOOS != "darwin" {
		return b
	}
	return bytes.ReplaceAll(b, []byte("\r\r\n"), []byte("\r\n"))
}

// sortLines sorts b's lines, for output whose order the server decides.
func sortLines(b []byte) []byte {
	lines := bytes.SplitAfter(b, []byte("\n"))
	slices.SortFunc(lines, bytes.Compare)
	return bytes.Join(lines, nil)
}

func mask(c *Case, b []byte) []byte {
	for _, re := range c.Masks {
		b = re.ReplaceAll(b, []byte("<masked>"))
	}
	return b
}

// compare describes every difference, or returns "" when there is none.
func compare(c *Case, ref, ours *result) string {
	var out strings.Builder
	for _, s := range streams(c, ref, ours) {
		if bytes.Equal(s.ref, s.ours) {
			continue
		}
		fmt.Fprintf(&out, "%s differs (- reference, + redis-cli-go; $ ends a line):\n%s", s.name, diff(s.ref, s.ours))
	}
	return out.String()
}

// writeReport keeps both runs' outputs, raw, for a look at the bytes.
func writeReport(dir string, c *Case, ref, ours *result, differences string) error {
	if dir == "" {
		return nil
	}
	caseDir := filepath.Join(dir, c.File, fileName(c.Name))
	if err := os.MkdirAll(caseDir, 0o755); err != nil {
		return err
	}
	files := map[string][]byte{"differences.txt": []byte(c.Where() + "\n" + differences)}
	for side, r := range map[string]*result{"reference": ref, "redis-cli-go": ours} {
		if r == nil {
			continue
		}
		files[side+".exit"] = []byte(r.exit + "\n")
		files[side+".stdout"] = r.stdout
		files[side+".stderr"] = r.stderr
		if c.TTY.Any() {
			files[side+".terminal"] = r.tty
		}
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(caseDir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func fileName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			return r
		}
		return '_'
	}, s)
}

// diff is a line diff of a and b, each line made visible, with two lines of
// context around each change.
func diff(a, b []byte) string {
	la, lb := lines(a), lines(b)
	const maxCells = 4 << 20
	if (len(la)+1)*(len(lb)+1) > maxCells {
		return fmt.Sprintf("  (too long to diff: %d and %d lines)\n", len(la), len(lb))
	}
	// lcs[i][j]: the longest common subsequence of la[i:] and lb[j:].
	w := len(lb) + 1
	lcs := make([]int32, (len(la)+1)*w)
	for i := len(la) - 1; i >= 0; i-- {
		for j := len(lb) - 1; j >= 0; j-- {
			if la[i] == lb[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	type op struct {
		kind byte // ' ', '-', '+'
		line string
	}
	var ops []op
	i, j := 0, 0
	for i < len(la) || j < len(lb) {
		switch {
		case i < len(la) && j < len(lb) && la[i] == lb[j]:
			ops = append(ops, op{' ', la[i]})
			i, j = i+1, j+1
		case i < len(la) && (j == len(lb) || lcs[(i+1)*w+j] >= lcs[i*w+j+1]):
			ops = append(ops, op{'-', la[i]})
			i++
		default:
			ops = append(ops, op{'+', lb[j]})
			j++
		}
	}
	const context = 2
	var out strings.Builder
	skipped := false
	for k, o := range ops {
		near := false
		for d := max(0, k-context); d <= min(len(ops)-1, k+context); d++ {
			if ops[d].kind != ' ' {
				near = true
				break
			}
		}
		if !near {
			skipped = true
			continue
		}
		if skipped {
			out.WriteString("  ...\n")
			skipped = false
		}
		fmt.Fprintf(&out, "%c %s\n", o.kind, o.line)
	}
	if skipped {
		out.WriteString("  ...\n")
	}
	return out.String()
}

// lines splits b into visible lines: a line that ended in a newline ends in
// $, so a missing final newline and trailing spaces show.
func lines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	parts := strings.SplitAfter(string(b), "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	out := make([]string, len(parts))
	for i, p := range parts {
		line, nl := strings.CutSuffix(p, "\n")
		out[i] = visible(line)
		if nl {
			out[i] += "$"
		}
	}
	return out
}

// visible escapes what a log cannot show: \e is ESC, \xHH any other byte
// outside printable ASCII. A literal $ or \ is escaped too, so a line's
// ending $ is unambiguous.
func visible(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			b.WriteString(`\\`)
		case c == '$':
			b.WriteString(`\$`)
		case c == '\t':
			b.WriteString(`\t`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == 0x1b:
			b.WriteString(`\e`)
		case c >= 0x20 && c < 0x7f:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	return b.String()
}
