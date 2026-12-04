package hiredis

import (
	"math"
	"strconv"
	"strings"
)

// maxElements is REDIS_READER_MAX_ARRAY_ELEMENTS.
const maxElements = (1 << 32) - 1

type task struct {
	typ      ReplyType // -1 until the type byte is read
	elements int64
	idx      int
	obj      *Reply
	parent   *task
}

// Reader is hiredis's incremental reply parser: Feed it bytes, then take
// replies with GetReply as they are complete.
type Reader struct {
	Err    int
	Errstr string

	buf   []byte
	pos   int
	task  []*task
	ridx  int
	reply *Reply
}

// NewReader returns an empty reader.
func NewReader() *Reader {
	r := &Reader{ridx: -1}
	return r
}

func (r *Reader) setError(typ int, str string) {
	r.reply = nil
	r.buf = nil
	r.pos = 0
	r.ridx = -1
	r.Err = typ
	r.Errstr = str
}

func chrtos(b byte) string {
	switch b {
	case '\\', '"':
		return `"\` + string(b) + `"`
	case '\n':
		return `"\n"`
	case '\r':
		return `"\r"`
	case '\t':
		return `"\t"`
	case '\a':
		return `"\a"`
	case '\b':
		return `"\b"`
	}
	if b >= 0x20 && b < 0x7f {
		return `"` + string(b) + `"`
	}
	const hex = "0123456789abcdef"
	return `"\x` + string([]byte{hex[b>>4], hex[b&15]}) + `"`
}

// Feed appends data to the reader's buffer.
func (r *Reader) Feed(data []byte) bool {
	if r.Err != 0 {
		return false
	}
	if len(data) > 0 {
		r.buf = append(r.buf, data...)
	}
	return true
}

// Pending is the number of bytes fed but not parsed yet.
func (r *Reader) Pending() int { return len(r.buf) - r.pos }

// TakeBuffered removes and returns the bytes fed but not parsed yet.
func (r *Reader) TakeBuffered() []byte {
	b := append([]byte(nil), r.buf[r.pos:]...)
	r.buf = r.buf[:0]
	r.pos = 0
	return b
}

// GetReply returns the next complete reply, nil if there is none yet, and
// false on a protocol error (Err and Errstr say which).
func (r *Reader) GetReply() (*Reply, bool) {
	if r.Err != 0 {
		return nil, false
	}
	if len(r.buf) == 0 {
		return nil, true
	}
	if r.ridx == -1 {
		if len(r.task) == 0 {
			r.grow()
		}
		t := r.task[0]
		*t = task{typ: -1, elements: -1, idx: -1}
		r.ridx = 0
	}
	for r.ridx >= 0 {
		if !r.processItem() {
			break
		}
	}
	if r.Err != 0 {
		return nil, false
	}
	// Discard the part of the buffer that was read.
	if r.pos >= 1024 {
		r.buf = append(r.buf[:0], r.buf[r.pos:]...)
		r.pos = 0
	}
	if r.ridx == -1 {
		reply := r.reply
		r.reply = nil
		return reply, true
	}
	return nil, true
}

func (r *Reader) grow() {
	for i := 0; i < 9; i++ {
		r.task = append(r.task, &task{})
	}
}

func (r *Reader) readBytes(n int) []byte {
	if len(r.buf)-r.pos >= n {
		p := r.buf[r.pos : r.pos+n]
		r.pos += n
		return p
	}
	return nil
}

// seekNewline finds "\r\n" in s, returning its offset or -1.
func seekNewline(s []byte) int {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '\r' && s[i+1] == '\n' {
			return i
		}
	}
	return -1
}

func (r *Reader) readLine() ([]byte, bool) {
	p := r.buf[r.pos:]
	n := seekNewline(p)
	if n < 0 {
		return nil, false
	}
	r.pos += n + 2
	return p[:n], true
}

// string2ll is hiredis's strict conversion: no spaces, no leading zeros.
func string2ll(s []byte) (int64, bool) {
	if len(s) == 0 {
		return 0, false
	}
	if len(s) == 1 && s[0] == '0' {
		return 0, true
	}
	p := 0
	neg := false
	if s[0] == '-' {
		neg = true
		p++
		if p == len(s) {
			return 0, false
		}
	}
	var v uint64
	if s[p] >= '1' && s[p] <= '9' {
		v = uint64(s[p] - '0')
		p++
	} else if s[p] == '0' && len(s) == 1 {
		return 0, true
	} else {
		return 0, false
	}
	for p < len(s) && s[p] >= '0' && s[p] <= '9' {
		if v > math.MaxUint64/10 {
			return 0, false
		}
		v *= 10
		d := uint64(s[p] - '0')
		if v > math.MaxUint64-d {
			return 0, false
		}
		v += d
		p++
	}
	if p < len(s) {
		return 0, false
	}
	if neg {
		if v > uint64(math.MaxInt64)+1 {
			return 0, false
		}
		return -int64(v), true
	}
	if v > math.MaxInt64 {
		return 0, false
	}
	return int64(v), true
}

func (r *Reader) moveToNextTask() {
	for r.ridx >= 0 {
		if r.ridx == 0 {
			r.ridx--
			return
		}
		cur := r.task[r.ridx]
		prv := r.task[r.ridx-1]
		if int64(cur.idx) == prv.elements-1 {
			r.ridx--
		} else {
			cur.typ = -1
			cur.elements = -1
			cur.idx++
			return
		}
	}
}

// attach puts obj in its parent, or makes it the reply.
func (r *Reader) attach(cur *task, obj *Reply) {
	if cur.parent != nil {
		cur.parent.obj.Element[cur.idx] = obj
	}
	if r.ridx == 0 {
		r.reply = obj
	}
}

// strtod is a C strtod() that must use all of s.
func strtod(s string) (float64, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	if t == "" {
		return 0, false
	}
	low := strings.ToLower(t)
	switch strings.TrimLeft(low, "+-") {
	case "inf", "infinity", "nan":
		return math.Inf(1), true // not finite: refused by the caller
	}
	if strings.HasPrefix(strings.TrimLeft(low, "+-"), "nan(") {
		return math.NaN(), true
	}
	if strings.ContainsRune(t, '_') {
		return 0, false
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f, true
		}
		return 0, false
	}
	return f, true
}

func (r *Reader) processLineItem() bool {
	cur := r.task[r.ridx]
	p, ok := r.readLine()
	if !ok {
		return false
	}
	var obj *Reply
	switch cur.typ {
	case Integer:
		v, ok := string2ll(p)
		if !ok {
			r.setError(ErrProtocol, "Bad integer value")
			return false
		}
		obj = &Reply{Type: Integer, Integer: v}
	case Double:
		if len(p) >= 326 {
			r.setError(ErrProtocol, "Double value is too large")
			return false
		}
		s := string(p)
		var d float64
		switch {
		case len(s) == 3 && strings.EqualFold(s, "inf"):
			d = math.Inf(1)
		case len(s) == 4 && strings.EqualFold(s, "-inf"):
			d = math.Inf(-1)
		case len(s) == 3 && strings.EqualFold(s, "nan"), len(s) == 4 && strings.EqualFold(s, "-nan"):
			d = math.NaN()
		default:
			// A NUL ends the C string strtod sees.
			cs := s
			if i := strings.IndexByte(cs, 0); i >= 0 {
				cs = ""
			}
			f, ok := strtod(cs)
			if !ok || math.IsInf(f, 0) || math.IsNaN(f) {
				r.setError(ErrProtocol, "Bad double value")
				return false
			}
			d = f
		}
		obj = &Reply{Type: Double, Dval: d, Str: s}
	case Nil:
		if len(p) != 0 {
			r.setError(ErrProtocol, "Bad nil value")
			return false
		}
		obj = &Reply{Type: Nil}
	case Bool:
		if len(p) != 1 || !strings.ContainsRune("tTfF", rune(p[0])) {
			r.setError(ErrProtocol, "Bad bool value")
			return false
		}
		var v int64
		if p[0] == 't' || p[0] == 'T' {
			v = 1
		}
		obj = &Reply{Type: Bool, Integer: v}
	case Bignum:
		for i, c := range p {
			if i == 0 && p[0] == '-' {
				continue
			}
			if c < '0' || c > '9' {
				r.setError(ErrProtocol, "Bad bignum value")
				return false
			}
		}
		obj = &Reply{Type: Bignum, Str: string(p)}
	default: // Error, Status
		for _, c := range p {
			if c == '\r' || c == '\n' {
				r.setError(ErrProtocol, "Bad simple string value")
				return false
			}
		}
		obj = &Reply{Type: cur.typ, Str: string(p)}
	}
	r.attach(cur, obj)
	r.moveToNextTask()
	return true
}

func (r *Reader) processBulkItem() bool {
	cur := r.task[r.ridx]
	p := r.buf[r.pos:]
	n := seekNewline(p)
	if n < 0 {
		return false
	}
	bytelen := n + 2
	length, ok := string2ll(p[:n])
	if !ok {
		r.setError(ErrProtocol, "Bad bulk string length")
		return false
	}
	if length < -1 {
		r.setError(ErrProtocol, "Bulk string length out of range")
		return false
	}
	var obj *Reply
	if length == -1 {
		obj = &Reply{Type: Nil}
	} else {
		if int64(len(p)) < int64(bytelen)+length+2 {
			return false
		}
		bytelen += int(length) + 2
		body := p[n+2 : n+2+int(length)]
		if cur.typ == Verb && (length < 4 || body[3] != ':') {
			r.setError(ErrProtocol, "Verbatim string 4 bytes of content type are missing or incorrectly encoded.")
			return false
		}
		if cur.typ == Verb {
			obj = &Reply{Type: Verb, Vtype: string(body[:3]), Str: string(body[4:])}
		} else {
			obj = &Reply{Type: cur.typ, Str: string(body)}
		}
	}
	r.pos += bytelen
	r.attach(cur, obj)
	r.moveToNextTask()
	return true
}

func (r *Reader) processAggregateItem() bool {
	cur := r.task[r.ridx]
	if r.ridx == len(r.task)-1 {
		r.grow()
	}
	p, ok := r.readLine()
	if !ok {
		return false
	}
	elements, ok := string2ll(p)
	if !ok {
		r.setError(ErrProtocol, "Bad multi-bulk length")
		return false
	}
	root := r.ridx == 0
	if elements < -1 || elements > maxElements {
		r.setError(ErrProtocol, "Multi-bulk length out of range")
		return false
	}
	if elements == -1 {
		obj := &Reply{Type: Nil}
		if cur.parent != nil {
			cur.parent.obj.Element[cur.idx] = obj
		}
		if root {
			r.reply = obj
		}
		r.moveToNextTask()
		return true
	}
	if cur.typ == Map {
		elements *= 2
	}
	obj := &Reply{Type: cur.typ, Element: make([]*Reply, elements)}
	if cur.parent != nil {
		cur.parent.obj.Element[cur.idx] = obj
	}
	if elements > 0 {
		cur.elements = elements
		cur.obj = obj
		r.ridx++
		next := r.task[r.ridx]
		*next = task{typ: -1, elements: -1, idx: 0, parent: cur}
	} else {
		r.moveToNextTask()
	}
	if root {
		r.reply = obj
	}
	return true
}

func (r *Reader) processItem() bool {
	cur := r.task[r.ridx]
	if cur.typ < 0 {
		p := r.readBytes(1)
		if p == nil {
			return false
		}
		switch p[0] {
		case '-':
			cur.typ = Error
		case '+':
			cur.typ = Status
		case ':':
			cur.typ = Integer
		case ',':
			cur.typ = Double
		case '_':
			cur.typ = Nil
		case '$':
			cur.typ = String
		case '*':
			cur.typ = Array
		case '%':
			cur.typ = Map
		case '~':
			cur.typ = Set
		case '#':
			cur.typ = Bool
		case '=':
			cur.typ = Verb
		case '>':
			cur.typ = Push
		case '(':
			cur.typ = Bignum
		default:
			r.setError(ErrProtocol, "Protocol error, got "+chrtos(p[0])+" as reply type byte")
			return false
		}
	}
	switch cur.typ {
	case Error, Status, Integer, Double, Nil, Bool, Bignum:
		return r.processLineItem()
	case String, Verb:
		return r.processBulkItem()
	default:
		return r.processAggregateItem()
	}
}
