package cli

import (
	"os"
	"strconv"

	"github.com/xiongnemo/redis-cli-go/internal/libc"
)

// evalMode is --eval: EVAL the script in the file, with the arguments
// before a lone "," as keys and the rest as arguments; with --ldb, in the
// Lua debugger.
func (c *CLI) evalMode(argv []string) int {
	cfg := &c.cfg
	ok := true
	for {
		if cfg.evalLdb {
			c.printf("Lua debugging session started, please use:\n" +
				"quit    -- End the session.\n" +
				"restart -- Restart the script in debug mode again.\n" +
				"help    -- Show Lua script debugging commands.\n\n")
		}
		script, err := os.ReadFile(*cfg.eval)
		if err != nil {
			c.eprintf("Can't open file '%s': %s\n", *cfg.eval, libc.Strerror(err))
			c.exit(1)
		}
		if cfg.evalLdb {
			mode := "yes"
			if cfg.evalLdbSync {
				mode = "sync"
			}
			c.ctx.Command("SCRIPT", "DEBUG", mode)
		}
		gotComma := false
		keys := 0
		argv2 := []string{"EVAL", string(script), ""}
		for _, a := range argv {
			if !gotComma && a == "," {
				gotComma = true
				continue
			}
			argv2 = append(argv2, a)
			if !gotComma {
				keys++
			}
		}
		argv2[2] = strconv.Itoa(keys)

		evalLdb := cfg.evalLdb
		ok = c.issueCommand(argv2)
		if evalLdb {
			if !cfg.evalLdb {
				c.printf("Eval debugging session can't start:\n")
				c.cliReadReply(false)
				break
			}
			cfg.prompt = "lua debugger> "
			c.repl()
			c.cliConnect(ccForce)
			c.printf("\n")
		} else {
			break
		}
	}
	if ok {
		return 0
	}
	return 1
}
