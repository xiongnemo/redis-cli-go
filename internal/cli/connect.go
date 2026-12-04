package cli

import (
	"strconv"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

// cliConnect flags.
const (
	ccForce = 1 << 0 // Re-connect if already connected.
	ccQuiet = 1 << 1 // Don't log connecting errors.
)

func (c *CLI) connOptions() hiredis.Options {
	return hiredis.Options{
		ConnectTimeout: c.cfg.connectTimeout,
		PreferIPv4:     c.cfg.preferIPv4,
		PreferIPv6:     c.cfg.preferIPv6,
	}
}

func (c *CLI) useTCP() bool {
	return c.cfg.hostsocket == nil || (c.cfg.clusterMode && c.cfg.clusterReissueCommand)
}

// connectContext is redisConnect / redisConnectUnix with the options.
func (c *CLI) connectContext() *hiredis.Context {
	if c.useTCP() {
		return hiredis.ConnectTCP(c.cfg.connInfo.hostip, c.cfg.connInfo.hostport, c.connOptions())
	}
	return hiredis.ConnectUnix(*c.cfg.hostsocket, c.connOptions())
}

// cliConnect connects to the server, if not connected (or flags has
// ccForce), then authenticates, selects the database and switches to
// RESP3 as configured. It is false when any of that fails; the connection
// is kept when only the steps after connecting do.
func (c *CLI) cliConnect(flags int) bool {
	if c.ctx == nil || flags&ccForce != 0 {
		if c.ctx != nil {
			c.ctx.Free()
			c.cfg.dbnum = 0
			c.cfg.inMulti = false
			c.cfg.pubsubMode = false
			c.cliRefreshPrompt()
		}

		c.ctx = c.connectContext()

		if c.ctx.Err == 0 && c.cfg.tls {
			if errText, ok := c.cliSecureConnection(c.ctx); !ok && errText != "" {
				// Quiet too in 8.12: a command given on the command line
				// says it once, connecting again to send it.
				if flags&ccQuiet == 0 {
					c.eprintf("Could not negotiate a TLS connection: %s\n", errText)
				}
				c.ctx.Free()
				c.ctx = nil
				return false
			}
		}

		if c.ctx.Err != 0 {
			if flags&ccQuiet == 0 {
				c.stderr.WriteString("Could not connect to Redis at ")
				if c.useTCP() {
					c.eprintf("%s:%d: %s\n", c.cfg.connInfo.hostip, c.cfg.connInfo.hostport, c.ctx.Errstr)
				} else {
					c.eprintf("%s: %s\n", *c.cfg.hostsocket, c.ctx.Errstr)
				}
			}
			c.ctx.Free()
			c.ctx = nil
			return false
		}

		setKeepAlive(c.ctx, keepaliveInterval)

		c.cfg.currentResp3 = false

		if !c.cliAuth(c.ctx, c.cfg.connInfo.user, c.cfg.connInfo.auth) {
			return false
		}
		if !c.cliSelect() {
			return false
		}
		if !c.cliSwitchProto() {
			return false
		}
		if !c.cliSetName() {
			return false
		}
	}

	if c.cfg.pushOutput {
		c.ctx.Push = c.cliPushHandler
	}
	return true
}

// cliAuth sends AUTH [user] password, if there is a password.
func (c *CLI) cliAuth(ctx *hiredis.Context, user, auth *string) bool {
	if auth == nil {
		return true
	}
	var r *hiredis.Reply
	if user == nil {
		r = ctx.Command("AUTH", cstr(*auth))
	} else {
		r = ctx.Command("AUTH", cstr(*user), cstr(*auth))
	}
	if r == nil {
		c.eprintf("\nI/O error\n")
		return false
	}
	if r.Type == hiredis.Error {
		c.eprintf("AUTH failed: %s\n", cstr(r.Str))
		return false
	}
	return true
}

// cliSelect sends SELECT when -n asks for another database than the one
// selected.
func (c *CLI) cliSelect() bool {
	if c.cfg.connInfo.inputDbnum == c.cfg.dbnum {
		return true
	}
	r := c.ctx.Command("SELECT", strconv.Itoa(c.cfg.connInfo.inputDbnum))
	if r == nil {
		c.eprintf("\nI/O error\n")
		return false
	}
	if r.Type == hiredis.Error {
		c.eprintf("SELECT %d failed: %s\n", c.cfg.connInfo.inputDbnum, cstr(r.Str))
		return false
	}
	c.cfg.dbnum = c.cfg.connInfo.inputDbnum
	c.cliRefreshPrompt()
	return true
}

// cliSwitchProto sends HELLO 3 for -3 (or --json).
func (c *CLI) cliSwitchProto() bool {
	if c.cfg.resp3 == 0 || c.cfg.resp2 {
		return true
	}
	r := c.ctx.Command("HELLO", "3")
	if r == nil {
		c.eprintf("\nI/O error\n")
		return false
	}
	result := true
	if r.Type == hiredis.Error {
		c.eprintf("HELLO 3 failed: %s\n", cstr(r.Str))
		if c.cfg.resp3 == 1 {
			result = false
		}
	}
	for i := 0; i+1 < len(r.Element); i += 2 {
		if cstr(r.Element[i].Str) == "version" {
			v := r.Element[i+1].Str
			c.cfg.serverVersion = &v
		}
	}
	c.cfg.currentResp3 = true
	return result
}

// cliSetName sends CLIENT SETNAME for --name.
func (c *CLI) cliSetName() bool {
	if c.cfg.clientName == nil {
		return true
	}
	r := c.ctx.Command("CLIENT", "SETNAME", cstr(*c.cfg.clientName))
	if r == nil {
		c.eprintf("\nI/O error\n")
		return false
	}
	if r.Type == hiredis.Error {
		c.eprintf("CLIENT SETNAME failed: %s\n", cstr(r.Str))
		return false
	}
	return true
}

// cliSendAsking sends ASKING before a command redirected by -ASK.
func (c *CLI) cliSendAsking() bool {
	c.cfg.clusterSendAsking = false
	if c.ctx == nil {
		return false
	}
	r := c.ctx.Command("ASKING")
	if r == nil {
		c.eprintf("\nI/O error\n")
		return false
	}
	if r.Type == hiredis.Error {
		c.eprintf("ASKING failed: %s\n", cstr(r.Str))
		return false
	}
	return true
}

func (c *CLI) cliPrintContextError() {
	if c.ctx == nil {
		return
	}
	c.eprintf("Error: %s\n", c.ctx.Errstr)
}

// cliPushHandler prints a push reply that arrives unasked.
func (c *CLI) cliPushHandler(r *hiredis.Reply) {
	var out []byte
	if c.cfg.output == outputStandard && isInvalidateReply(r) {
		out = []byte(cliFormatInvalidateTTY(r))
	} else {
		out = c.cliFormatReply(r, c.cfg.output, false)
	}
	c.stdout.Write(out)
}
