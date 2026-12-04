package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
	"github.com/xiongnemo/redis-cli-go/internal/sds"
)

func isInvalidateReply(r *hiredis.Reply) bool {
	return r.Type == hiredis.Push && len(r.Element) == 2 &&
		r.Element[0].Type == hiredis.String &&
		strings.HasPrefix(r.Element[0].Str, "invalidate") &&
		r.Element[1].Type == hiredis.Array
}

// cliFormatInvalidateTTY shows a RESP3 'invalidate' message.
func cliFormatInvalidateTTY(r *hiredis.Reply) string {
	var b strings.Builder
	b.WriteString("-> invalidate: ")
	keys := r.Element[1].Element
	for i, k := range keys {
		b.WriteString("'" + cstr(k.Str) + "'")
		if i < len(keys)-1 {
			b.WriteString(", ")
		}
	}
	b.WriteString("\n")
	return b.String()
}

// cstr is what %s prints of a C string: up to its first NUL.
func cstr(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}

func cliIsMultilineValueTTY(r *hiredis.Reply) bool {
	switch r.Type {
	case hiredis.Array, hiredis.Set, hiredis.Push:
		if len(r.Element) == 0 {
			return false
		}
		if len(r.Element) > 1 {
			return true
		}
		return cliIsMultilineValueTTY(r.Element[0])
	case hiredis.Map:
		if len(r.Element) == 0 {
			return false
		}
		if len(r.Element) > 2 {
			return true
		}
		return cliIsMultilineValueTTY(r.Element[1])
	}
	return false
}

func (c *CLI) unknownReplyType(r *hiredis.Reply) {
	c.eprintf("Unknown reply type: %d\n", int(r.Type))
	c.exit(1)
}

func (c *CLI) cliFormatReplyTTY(r *hiredis.Reply, prefix string) string {
	var out []byte
	switch r.Type {
	case hiredis.Error:
		out = append(out, "(error) "+cstr(r.Str)+"\n"...)
	case hiredis.Status:
		out = append(out, cstr(r.Str)+"\n"...)
	case hiredis.Integer:
		out = append(out, "(integer) "+strconv.FormatInt(r.Integer, 10)+"\n"...)
	case hiredis.Double:
		out = append(out, "(double) "+cstr(r.Str)+"\n"...)
	case hiredis.String:
		out = sds.CatRepr(out, r.Str)
		out = append(out, '\n')
	case hiredis.Verb:
		out = append(out, r.Str...)
		out = append(out, '\n')
	case hiredis.Nil:
		out = append(out, "(nil)\n"...)
	case hiredis.Bool:
		if r.Integer != 0 {
			out = append(out, "(true)\n"...)
		} else {
			out = append(out, "(false)\n"...)
		}
	case hiredis.Array, hiredis.Map, hiredis.Set, hiredis.Push:
		if len(r.Element) == 0 {
			switch r.Type {
			case hiredis.Array:
				out = append(out, "(empty array)\n"...)
			case hiredis.Map:
				out = append(out, "(empty hash)\n"...)
			case hiredis.Set:
				out = append(out, "(empty set)\n"...)
			case hiredis.Push:
				out = append(out, "(empty push)\n"...)
			}
			break
		}
		n := len(r.Element)
		if r.Type == hiredis.Map {
			n /= 2
		}
		idxlen := 0
		for {
			idxlen++
			n /= 10
			if n == 0 {
				break
			}
		}
		subprefix := prefix + strings.Repeat(" ", idxlen+2)
		numsep := ")"
		switch r.Type {
		case hiredis.Set:
			numsep = "~"
		case hiredis.Map:
			numsep = "#"
		}
		for i := 0; i < len(r.Element); i++ {
			human := i
			if r.Type == hiredis.Map {
				human = i / 2
			}
			human++
			p := prefix
			if i == 0 {
				p = ""
			}
			out = append(out, fmt.Sprintf("%s%*d%s ", p, idxlen, human, numsep)...)
			out = append(out, c.cliFormatReplyTTY(r.Element[i], subprefix)...)
			if r.Type == hiredis.Map {
				i++
				out = out[:len(out)-1]
				out = append(out, " => "...)
				if cliIsMultilineValueTTY(r.Element[i]) {
					out = append(out, '\n')
					out = append(out, subprefix...)
				}
				out = append(out, c.cliFormatReplyTTY(r.Element[i], subprefix)...)
			}
		}
	default:
		c.unknownReplyType(r)
	}
	return string(out)
}

// isPubsubPush is true for [p|s][un]subscribe confirmations and messages.
func (c *CLI) isPubsubPush(r *hiredis.Reply) bool {
	want := hiredis.Array
	if c.cfg.currentResp3 {
		want = hiredis.Push
	}
	if r == nil || r.Type != want || len(r.Element) < 3 || r.Element[0].Type != hiredis.String {
		return false
	}
	s := cstr(r.Element[0].Str)
	return strings.HasSuffix(s, "message") || strings.HasSuffix(s, "subscribe")
}

// sdscatcolor colors s for the Lua debugger, on an xterm.
func (c *CLI) sdscatcolor(o []byte, s string, color string) []byte {
	if !c.isColorTerm() {
		return append(o, s...)
	}
	bold := 0
	if strings.Contains(color, "bold") {
		bold = 1
	}
	ccode := 37
	switch {
	case strings.Contains(color, "red"):
		ccode = 31
	case strings.Contains(color, "green"):
		ccode = 32
	case strings.Contains(color, "yellow"):
		ccode = 33
	case strings.Contains(color, "blue"):
		ccode = 34
	case strings.Contains(color, "magenta"):
		ccode = 35
	case strings.Contains(color, "cyan"):
		ccode = 36
	case strings.Contains(color, "white"):
		ccode = 37
	}
	o = append(o, fmt.Sprintf("\033[%d;%d;49m", bold, ccode)...)
	o = append(o, s...)
	return append(o, "\033[0m"...)
}

// sdsCatColorizedLdbReply colors a Lua debugger line by its prefix.
func (c *CLI) sdsCatColorizedLdbReply(o []byte, s string) []byte {
	color := "white"
	cs := cstr(s)
	if strings.Contains(cs, "<debug>") {
		color = "bold"
	}
	if strings.Contains(cs, "<redis>") {
		color = "green"
	}
	if strings.Contains(cs, "<reply>") {
		color = "cyan"
	}
	if strings.Contains(cs, "<error>") {
		color = "red"
	}
	if strings.Contains(cs, "<hint>") {
		color = "bold"
	}
	if strings.Contains(cs, "<value>") || strings.Contains(cs, "<retval>") {
		color = "magenta"
	}
	if len(s) > 4 && s[3] >= '0' && s[3] <= '9' {
		if s[1] == '>' {
			color = "yellow"
		} else if s[2] == '#' {
			color = "bold"
		}
	}
	return c.sdscatcolor(o, s, color)
}

func (c *CLI) cliFormatReplyRaw(r *hiredis.Reply) []byte {
	var out []byte
	switch r.Type {
	case hiredis.Nil:
	case hiredis.Error:
		out = append(out, r.Str...)
		out = append(out, '\n')
	case hiredis.Status, hiredis.String, hiredis.Verb:
		if r.Type == hiredis.Status && c.cfg.evalLdb {
			if strings.HasPrefix(cstr(r.Str), "<endsession>") {
				c.cfg.enableLdbOnEval = false
				c.cfg.evalLdb = false
				c.cfg.evalLdbEnd = true
				c.cfg.output = outputStandard
				c.cliRefreshPrompt()
			} else {
				out = c.sdsCatColorizedLdbReply(out, r.Str)
			}
		} else {
			out = append(out, r.Str...)
		}
	case hiredis.Bool:
		if r.Integer != 0 {
			out = append(out, "(true)"...)
		} else {
			out = append(out, "(false)"...)
		}
	case hiredis.Integer:
		out = strconv.AppendInt(out, r.Integer, 10)
	case hiredis.Double:
		out = append(out, cstr(r.Str)...)
	case hiredis.Set, hiredis.Array, hiredis.Push:
		for i, e := range r.Element {
			if i > 0 {
				out = append(out, cstr(c.cfg.mbDelim)...)
			}
			out = append(out, c.cliFormatReplyRaw(e)...)
		}
	case hiredis.Map:
		for i := 0; i < len(r.Element); i += 2 {
			if i > 0 {
				out = append(out, cstr(c.cfg.mbDelim)...)
			}
			out = append(out, c.cliFormatReplyRaw(r.Element[i])...)
			out = append(out, ' ')
			out = append(out, c.cliFormatReplyRaw(r.Element[i+1])...)
		}
	default:
		c.unknownReplyType(r)
	}
	return out
}

func (c *CLI) cliFormatReplyCSV(r *hiredis.Reply) []byte {
	var out []byte
	switch r.Type {
	case hiredis.Error:
		out = append(out, "ERROR,"...)
		out = sds.CatRepr(out, cstr(r.Str))
	case hiredis.Status:
		out = sds.CatRepr(out, r.Str)
	case hiredis.Integer:
		out = strconv.AppendInt(out, r.Integer, 10)
	case hiredis.Double:
		out = append(out, cstr(r.Str)...)
	case hiredis.String, hiredis.Verb:
		out = sds.CatRepr(out, r.Str)
	case hiredis.Nil:
		out = append(out, "NULL"...)
	case hiredis.Bool:
		if r.Integer != 0 {
			out = append(out, "true"...)
		} else {
			out = append(out, "false"...)
		}
	case hiredis.Array, hiredis.Set, hiredis.Push, hiredis.Map:
		for i, e := range r.Element {
			out = append(out, c.cliFormatReplyCSV(e)...)
			if i != len(r.Element)-1 {
				out = append(out, ',')
			}
		}
	default:
		c.unknownReplyType(r)
	}
	return out
}

// escapeJSONString is escapeJsonString (RFC 7159).
func escapeJSONString(out []byte, p string) []byte {
	out = append(out, '"')
	for i := 0; i < len(p); i++ {
		ch := p[i]
		switch ch {
		case '\\', '"':
			out = append(out, '\\', ch)
		case '\n':
			out = append(out, '\\', 'n')
		case '\f':
			out = append(out, '\\', 'f')
		case '\r':
			out = append(out, '\\', 'r')
		case '\t':
			out = append(out, '\\', 't')
		case '\b':
			out = append(out, '\\', 'b')
		default:
			if ch <= 0x1f {
				out = append(out, fmt.Sprintf("\\u%04x", ch)...)
			} else {
				out = append(out, ch)
			}
		}
	}
	return append(out, '"')
}

func jsonStringOutput(out []byte, p string, mode int) []byte {
	if mode == outputJSON {
		return escapeJSONString(out, p)
	}
	tmp := sds.CatRepr(nil, p)
	for _, b := range tmp {
		if b == '\\' {
			out = append(out, '\\', '\\')
		} else {
			out = append(out, b)
		}
	}
	return out
}

func (c *CLI) cliFormatReplyJSON(out []byte, r *hiredis.Reply, mode int) []byte {
	switch r.Type {
	case hiredis.Error:
		out = append(out, "error:"...)
		out = jsonStringOutput(out, cstr(r.Str), mode)
	case hiredis.Status:
		out = jsonStringOutput(out, r.Str, mode)
	case hiredis.Integer:
		out = strconv.AppendInt(out, r.Integer, 10)
	case hiredis.Double:
		out = append(out, cstr(r.Str)...)
	case hiredis.String, hiredis.Verb:
		out = jsonStringOutput(out, r.Str, mode)
	case hiredis.Nil:
		out = append(out, "null"...)
	case hiredis.Bool:
		if r.Integer != 0 {
			out = append(out, "true"...)
		} else {
			out = append(out, "false"...)
		}
	case hiredis.Array, hiredis.Set, hiredis.Push:
		out = append(out, '[')
		for i, e := range r.Element {
			out = c.cliFormatReplyJSON(out, e, mode)
			if i != len(r.Element)-1 {
				out = append(out, ',')
			}
		}
		out = append(out, ']')
	case hiredis.Map:
		out = append(out, '{')
		for i := 0; i < len(r.Element); i += 2 {
			key := r.Element[i]
			switch key.Type {
			case hiredis.Error, hiredis.Status, hiredis.String, hiredis.Verb:
				out = c.cliFormatReplyJSON(out, key, mode)
			default:
				keystr := c.cliFormatReplyJSON(nil, key, mode)
				if len(keystr) > 0 && keystr[0] == '"' {
					out = append(out, keystr...)
				} else {
					out = append(out, '"')
					out = append(out, keystr...)
					out = append(out, '"')
				}
			}
			out = append(out, ':')
			out = c.cliFormatReplyJSON(out, r.Element[i+1], mode)
			if i != len(r.Element)-2 {
				out = append(out, ',')
			}
		}
		out = append(out, '}')
	default:
		c.unknownReplyType(r)
	}
	return out
}

// cliFormatReply formats a reply in the output mode.
func (c *CLI) cliFormatReply(r *hiredis.Reply, mode int, verbatim bool) []byte {
	switch {
	case verbatim:
		return c.cliFormatReplyRaw(r)
	case mode == outputStandard:
		return []byte(c.cliFormatReplyTTY(r, ""))
	case mode == outputRaw:
		out := c.cliFormatReplyRaw(r)
		return append(out, cstr(c.cfg.cmdDelim)...)
	case mode == outputCSV:
		return append(c.cliFormatReplyCSV(r), '\n')
	case mode == outputJSON || mode == outputQuotedJSON:
		return append(c.cliFormatReplyJSON(nil, r, mode), '\n')
	}
	c.eprintf("Error:  Unknown output encoding %d\n", mode)
	c.exit(1)
	return nil
}
