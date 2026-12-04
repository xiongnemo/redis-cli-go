package cli

import (
	"bufio"
	"os"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/libc"
	"github.com/xiongnemo/redis-cli-go/internal/sds"
)

// testHintSuite is --test_hint_file: each line not starting with # is an
// input and the hint expected for it, as sdssplitargs reads them.
func (c *CLI) testHintSuite(filename string) {
	f, err := os.Open(filename)
	if err != nil {
		c.eprintf("Can't open file '%s': %s\n", filename, libc.Strerror(err))
		c.exit(255)
	}
	defer f.Close()
	c.cliInitHelp()
	r := bufio.NewReader(f)
	pass, fail := 0, 0
	for {
		line, ok := fgets(r, 256)
		if !ok {
			break
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.Trim(line, "\n")
		argv, ok := sds.SplitArgs(line)
		if !ok || len(argv) == 0 {
			continue
		}
		if len(argv) == 1 {
			c.eprintf("Missing expected hint for input '%s'\n", argv[0])
			c.exit(255)
		}
		input, expected := argv[0], argv[1]
		hint, found := c.getHintForInput(input)
		if c.cfg.verbose {
			h := hint
			if !found {
				h = "(null)"
			}
			c.printf("Input: '%s', Expected: '%s', Hint: '%s'\n", cstr(input), cstr(expected), h)
		}
		hint = strings.TrimRight(hint, " ")
		if !found || hint != cstr(expected) {
			h := hint
			if !found {
				h = "(null)"
			}
			c.eprintf("Test case '%s' FAILED: expected '%s', got '%s'\n", cstr(input), cstr(expected), h)
			fail++
		} else {
			pass++
		}
	}
	result := "SUCCESS"
	if fail != 0 {
		result = "FAILURE"
	}
	c.printf("%s: %d/%d passed\n", result, pass, pass+fail)
	c.exit(fail)
}
