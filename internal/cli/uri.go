package cli

import (
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/version"
)

func (c *CLI) versionLine() string { return version.Describe(c.name) }

func isHexLower(b byte) bool { return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' }

func hexLower(b byte) byte {
	if b >= '0' && b <= '9' {
		return b - '0'
	}
	return b - 'a' + 10
}

func toLower(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + 'a' - 'A'
	}
	return b
}

// percentDecode is percentDecode: uri[start:end] with %XX decoded. Like
// the C, a % two bytes from the end reads one byte past the segment (and
// the C string's NUL at the very end of the URI).
func (c *CLI) percentDecode(uri string, start, end int) string {
	at := func(i int) byte {
		if i < len(uri) {
			return uri[i]
		}
		return 0
	}
	var ret []byte
	curr := start
	for curr < end {
		if uri[curr] == '%' {
			if end-curr < 2 {
				c.eprintf("Incomplete URI encoding\n")
				c.exit(1)
			}
			curr++
			h := toLower(at(curr))
			curr++
			l := toLower(at(curr))
			if !isHexLower(h) || !isHexLower(l) {
				c.eprintf("Illegal character in URI encoding\n")
				c.exit(1)
			}
			ret = append(ret, hexLower(h)<<4+hexLower(l))
			curr++
		} else {
			ret = append(ret, uri[curr])
			curr++
		}
	}
	return string(ret)
}

// parseRedisURI is parseRedisUri:
//
//	scheme:    "redis://" or "rediss://"
//	authority: [[<username> ":"] <password> "@"] [<hostname> [":" <port>]]
//	path:      ["/" [<db>]]
func (c *CLI) parseRedisURI(uri string) {
	// A NUL ends the C string.
	if i := strings.IndexByte(uri, 0); i >= 0 {
		uri = uri[:i]
	}
	const scheme, tlsscheme = "redis://", "rediss://"
	ci := &c.cfg.connInfo
	curr := 0
	end := len(uri)
	switch {
	case len(uri) >= len(tlsscheme) && strings.EqualFold(uri[:len(tlsscheme)], tlsscheme):
		c.cfg.tls = true
		curr += len(tlsscheme)
	case len(uri) >= len(scheme) && strings.EqualFold(uri[:len(scheme)], scheme):
		curr += len(scheme)
	default:
		c.eprintf("Invalid URI scheme\n")
		c.exit(1)
	}
	if curr == end {
		return
	}

	// User info.
	if at := strings.IndexByte(uri[curr:], '@'); at >= 0 {
		userinfo := curr + at
		if colon := strings.IndexByte(uri[curr:], ':'); colon >= 0 && curr+colon < userinfo {
			// An empty user is no user: "redis://:pass@" authenticates
			// with the password alone.
			if u := c.percentDecode(uri, curr, curr+colon); u != "" {
				ci.user = &u
			}
			curr = curr + colon + 1
		}
		p := c.percentDecode(uri, curr, userinfo)
		ci.auth = &p
		curr = userinfo + 1
	}
	if curr == end {
		return
	}

	// Host and port.
	path := -1
	if s := strings.IndexByte(uri[curr:], '/'); s >= 0 {
		path = curr + s
	}
	if uri[curr] != '/' {
		host := end - 1
		if path >= 0 {
			host = path - 1
		}
		if uri[curr] == '[' {
			curr++
			if b := strings.IndexByte(uri[curr:], ']'); b >= 0 {
				port := curr + b
				if port+1 < len(uri) && uri[port+1] == ':' {
					ci.hostport = atoi(uri[port+2:])
				}
				host = port - 1
			}
		} else if colon := strings.IndexByte(uri[curr:], ':'); colon >= 0 {
			port := curr + colon
			ci.hostport = atoi(uri[port+1:])
			host = port - 1
		}
		if host+1 >= curr {
			ci.hostip = uri[curr : host+1]
		} else {
			ci.hostip = ""
		}
	}
	if path >= 0 {
		curr = path + 1
	} else {
		curr = end
	}
	if curr == end {
		return
	}
	ci.inputDbnum = atoi(uri[curr:])
}
