package cli

import (
	"time"
)

// cliWaitForMessagesOrStdin waits for pub/sub messages, and returns to the
// prompt when a key is pressed.
func (c *CLI) cliWaitForMessagesOrStdin() {
	cfg := &c.cfg
	_, faketty := c.env("FAKETTY")
	showInfo := cfg.output != outputRaw && (c.stdoutTTY || faketty)
	useColor := showInfo && c.isColorTerm()
	c.cliPressAnyKeyTTY()
	for cfg.pubsubMode {
		for {
			reply, ok := c.ctx.GetReplyFromReader()
			if !ok {
				c.cliPrintContextError()
				c.exit(1)
			}
			if reply == nil {
				break
			}
			out := c.cliFormatReply(reply, cfg.output, false)
			c.stdout.Write(out)
			c.fflush()
		}

		if showInfo {
			if useColor {
				c.printf("\033[1;90m")
			}
			c.printf("Reading messages... (press Ctrl-C to quit or any key to type command)\r")
			if useColor {
				c.printf("\033[0m")
			}
			c.fflush()
		}
		c.syncSignal()
		sock, in := waitReadable(c.ctx, c.stdin, 5*time.Second, c.peekAborted)
		if showInfo {
			c.printf("\033[K")
			c.fflush()
		}
		if c.takeAborted() {
			cfg.pubsubMode = false
			if !c.cliConnect(ccForce) {
				c.cliPrintContextError()
				c.exit(1)
			}
			break
		} else if sock {
			if !c.cliReadReply(false) {
				c.cliPrintContextError()
				c.exit(1)
			}
			c.fflush()
		} else if in {
			break
		}
	}
	c.cliRestoreTTY()
}
