// Package hiredis is the part of hiredis redis-cli is built on: a blocking
// connection (TCP, Unix socket, TLS) that writes commands and reads RESP2
// and RESP3 replies, with hiredis's errors, word for word.
//
// Ported from hiredis (BSD-3-Clause, see THIRD_PARTY_NOTICES.md).
package hiredis

// ReplyType is a reply's type, numbered as hiredis numbers them (redis-cli
// prints the number for a type it does not know).
type ReplyType int

// Reply types.
const (
	String  ReplyType = 1
	Array   ReplyType = 2
	Integer ReplyType = 3
	Nil     ReplyType = 4
	Status  ReplyType = 5
	Error   ReplyType = 6
	Double  ReplyType = 7
	Bool    ReplyType = 8
	Map     ReplyType = 9
	Set     ReplyType = 10
	Attr    ReplyType = 11
	Push    ReplyType = 12
	Bignum  ReplyType = 13
	Verb    ReplyType = 14
)

// Reply is a redisReply.
type Reply struct {
	Type ReplyType
	// Integer is the value of an Integer, and 1 or 0 for a Bool.
	Integer int64
	// Dval is a Double's value; Str has it as the server wrote it.
	Dval float64
	// Str is the text of a String, Status, Error, Double, Bignum or Verb.
	Str string
	// Vtype is a Verb's three-letter format ("txt").
	Vtype string
	// Element holds an aggregate's elements; a Map's are key, value, ...
	Element []*Reply
}

// Error kinds, as in a context's Err.
const (
	ErrIO       = 1
	ErrOther    = 2
	ErrEOF      = 3
	ErrProtocol = 4
	ErrOOM      = 5
	ErrTimeout  = 6
)
