package conformance

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// Every case file parses, on every OS: a broken one fails here, before CI.
func TestTestdataParses(t *testing.T) {
	cases, err := Load("testdata")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases in testdata")
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string][]string{
		``:                    nil,
		`GET k`:               {"GET", "k"},
		`  SET  k   v `:       {"SET", "k", "v"},
		`SET k "a b"`:         {"SET", "k", "a b"},
		`SET k ""`:            {"SET", "k", ""},
		`SET k "a\x00b\n"`:    {"SET", "k", "a\x00b\n"},
		`EVAL 'return "x"' 0`: {"EVAL", `return "x"`, "0"},
		`a"b c`:               {`a"b`, "c"},
	} {
		got, err := words(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("words(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{`"open`, `'open`, `"a"b`, `"\q"`} {
		if _, err := words(bad); err == nil {
			t.Errorf("words(%q): no error", bad)
		}
	}
}

func TestParse(t *testing.T) {
	cases, err := Parse("x", `
# a comment
-- one --
args: -p ${port}
args: GET "a b"
stdin: SET k v
stdin: "exact"
env: REDISCLI_AUTH=secret
put: .redisclirc :set nohints
setup: SET k "v w"
server: --maxmemory 1mb
mask: \d+ms
timeout: 2s
file: .rediscli_history
pending: not yet

-- two --
tty: all
keys: "PING\r"
keys: quit
server: none
`)
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 2 {
		t.Fatalf("%d cases, want 2", len(cases))
	}
	one, two := cases[0], cases[1]
	for _, check := range []struct {
		name      string
		got, want any
	}{
		{"name", one.Name, "one"},
		{"line", one.Line, 3},
		{"args", one.Args, []string{"-p", "${port}", "GET", "a b"}},
		{"stdin", string(one.Stdin), "SET k v\nexact"},
		{"env", one.Env, []string{"REDISCLI_AUTH=secret"}},
		{"put", one.Puts, []Put{{".redisclirc", []byte(":set nohints\n")}}},
		{"setup", one.Setup, [][]string{{"SET", "k", "v w"}}},
		{"server", one.Server, []string{"--maxmemory", "1mb"}},
		{"mask", one.Masks[0].String(), `\d+ms`},
		{"timeout", one.Timeout, 2 * time.Second},
		{"file", one.Files, []string{".rediscli_history"}},
		{"pending", one.Pending, "not yet"},
		{"tty", two.TTY, TTY{true, true, true}},
		{"keys", two.Keys, [][]byte{[]byte("PING\r"), []byte("quit")}},
		{"no server", two.NoServer, true},
	} {
		if !reflect.DeepEqual(check.got, check.want) {
			t.Errorf("%s: %#v, want %#v", check.name, check.got, check.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"args: x", "before the first case"},
		{"-- a --\nnonsense", `want "key: value"`},
		{"-- a --\nfrob: x", "not a directive"},
		{"-- a --\n-- a --", "a second case"},
		{"-- a --\nkeys: x", "keys need tty: stdin"},
		{"-- a --\ntty: stdin\nstdin: x", "takes keys"},
		{"-- a --\nserver: none\nsetup: PING", "server: none"},
		{"-- a --\ntty: sideways", "not stdin"},
		{"-- a --\nmask: (", "mask"},
		{"-- a --\ntimeout: soon", "timeout"},
		{"-- a --\npending:", "say what"},
	} {
		_, err := Parse("x", tt.in)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("Parse(%q): %v, want an error with %q", tt.in, err, tt.want)
		}
	}
}
