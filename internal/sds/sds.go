// Package sds holds the string helpers redis-cli takes from hiredis's sds.c:
// splitting a line into arguments the way the prompt does, and quoting a
// string the way replies are shown on a terminal.
//
// Ported from hiredis (BSD-3-Clause, see THIRD_PARTY_NOTICES.md).
package sds

// IsSpace is C's isspace() in the C locale.
func IsSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}

// IsPrint is C's isprint() in the C locale.
func IsPrint(c byte) bool { return c >= 0x20 && c < 0x7f }

// IsXDigit is C's isxdigit().
func IsXDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func hexDigit(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0
}

// SplitArgs is sdssplitargs: it splits line into arguments, understanding
// "double quotes" with \n \r \t \b \a \xHH and other escapes, and 'single
// quotes' with \'. It returns nil, false for unbalanced quotes or a closing
// quote followed by something other than a space. The line ends at a NUL
// byte, as the C string it is there.
func SplitArgs(line string) ([]string, bool) {
	at := func(i int) byte {
		if i < len(line) {
			return line[i]
		}
		return 0
	}
	args := []string{}
	p := 0
	for {
		for at(p) != 0 && IsSpace(at(p)) {
			p++
		}
		if at(p) == 0 {
			return args, true
		}
		inq, insq, done := false, false, false
		var cur []byte
		for !done {
			c := at(p)
			switch {
			case inq:
				switch {
				case c == '\\' && at(p+1) == 'x' && IsXDigit(at(p+2)) && IsXDigit(at(p+3)):
					cur = append(cur, hexDigit(at(p+2))*16+hexDigit(at(p+3)))
					p += 3
				case c == '\\' && at(p+1) != 0:
					p++
					e := at(p)
					switch e {
					case 'n':
						e = '\n'
					case 'r':
						e = '\r'
					case 't':
						e = '\t'
					case 'b':
						e = '\b'
					case 'a':
						e = '\a'
					}
					cur = append(cur, e)
				case c == '"':
					if at(p+1) != 0 && !IsSpace(at(p+1)) {
						return nil, false
					}
					done = true
				case c == 0:
					return nil, false
				default:
					cur = append(cur, c)
				}
			case insq:
				switch {
				case c == '\\' && at(p+1) == '\'':
					p++
					cur = append(cur, '\'')
				case c == '\'':
					if at(p+1) != 0 && !IsSpace(at(p+1)) {
						return nil, false
					}
					done = true
				case c == 0:
					return nil, false
				default:
					cur = append(cur, c)
				}
			default:
				switch c {
				case ' ', '\n', '\r', '\t', 0:
					done = true
				case '"':
					inq = true
				case '\'':
					insq = true
				default:
					cur = append(cur, c)
				}
			}
			if at(p) != 0 {
				p++
			}
		}
		args = append(args, string(cur))
	}
}

// CatRepr is sdscatrepr: s with "quotes", and every byte that is not
// printable escaped as \n \r \t \a \b or \xHH.
func CatRepr(dst []byte, s string) []byte {
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\', '"':
			dst = append(dst, '\\', c)
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		case '\a':
			dst = append(dst, '\\', 'a')
		case '\b':
			dst = append(dst, '\\', 'b')
		default:
			if IsPrint(c) {
				dst = append(dst, c)
			} else {
				const hex = "0123456789abcdef"
				dst = append(dst, '\\', 'x', hex[c>>4], hex[c&15])
			}
		}
	}
	return append(dst, '"')
}

// Repr is CatRepr into a new string.
func Repr(s string) string { return string(CatRepr(nil, s)) }

// Unquote is unquoteCString: s must split into exactly one argument.
func Unquote(s string) (string, bool) {
	args, ok := SplitArgs(s)
	if !ok || len(args) != 1 {
		return "", false
	}
	return args[0], true
}
