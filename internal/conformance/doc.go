// Package conformance proves redis-cli-go behaves like the real redis-cli
// (AGENTS.md, "Testing"). Each case's invocation runs twice, through the
// reference redis-cli and through redis-cli-go, each against a fresh
// redis-server of its own on the same port, in a fresh $HOME at the same
// path. What they print to stdout, stderr and the terminal, their exit
// status and the files they leave must be byte for byte the same.
//
// TestConformance runs the cases when these are set, and skips otherwise:
//
//	REDIS_REF_DIR           the reference redis-cli and redis-server
//	                        (scripts/redis-ref.sh builds them)
//	REDIS_CLI_GO            the redis-cli-go binary; "self" runs the
//	                        reference on both sides, which proves every case
//	                        deterministic (pending is ignored then)
//	CONFORMANCE_REPORT_DIR  optional: each differing case's outputs go here
//
// redis-cli-go runs through a link named redis-cli, so the name it prints is
// the real one's (AGENTS.md, "Name").
//
// # Cases
//
// The cases are in testdata/*.txt. A line "-- name --" starts one; the lines
// up to the next are its directives, "key: value". Blank lines and lines
// starting with # are comments.
//
//	args: -p ${port} GET k     the arguments; repeatable, appending
//	stdin: SET k v             a line of standard input; repeatable
//	tty: stdin stdout stderr   which of them are a terminal (80x24); "all"
//	                           for the three. The others are pipes
//	keys: "PING\r"             typed at the terminal once it has settled
//	                           (printed nothing for a while); repeatable, a
//	                           step each
//	env: NAME=value            an environment variable; repeatable
//	put: .redisclirc :set nohints
//	                           a file written in $HOME before the run
//	setup: SET k v             a command sent to the server first (to the
//	                           first node, or "@3 SET k v" to the third);
//	                           repeatable
//	server: --maxmemory 1mb    more redis-server arguments; "none" for no
//	                           server at all
//	nodes: 3                   that many cluster-enabled servers instead of
//	                           the one, on ${port1}, ${port2}, ... (${port}
//	                           is the first), each with a fixed node ID
//	                           (NodeID: the SHA-1 of "node1", ...)
//	cluster: 3 1               join the first nodes into a cluster first:
//	                           3 masters, the slots in even ranges, and 1
//	                           replica each (nodes 4 to 6 here)
//	standalone: yes            with nodes, a server not in cluster mode as
//	                           well, on ${sport} ("@s SET k v" sets it up)
//	redis: 7.2                 an older redis-server instead of the
//	                           reference's: 7.2 or 6.2 (scripts/redis-ref.sh)
//	interrupt:                 SIGINT, as a step among the keys, once the
//	                           terminal is quiet
//	shared: yes                both runs against the same servers, started
//	                           once (for cases that leave them alone: a
//	                           server orders some replies by its random
//	                           hash seed, so fresh ones would differ)
//	sort: stdout               compare the lines of stdout (or terminal)
//	                           whatever their order
//	mask: \d+ms                a regexp, replaced by <masked> everywhere
//	                           before comparing; repeatable
//	timeout: 2s                send SIGINT after this long. A case still
//	                           running after 30s (or timeout + 10s) fails
//	file: .rediscli_history    a file in $HOME compared too; repeatable
//	pending: reason            not written yet: a difference is reported, not
//	                           failed, and a match fails, so the marker goes
//	tls: yes                   the server speaks TLS only, with certificates
//	                           the harness made: ${cacert}, and ${cert} and
//	                           ${key} for the client ("auth" has the server
//	                           ask for them); ${tlsdir} is their directory
//	linux: reason              run on Linux only. macOS runs the cases with
//	                           a terminal, and not of clusters (Case.RunsOn),
//	                           but for these
//
// args, setup and server are words split at spaces. A word in double quotes
// is a Go string literal ("" is an empty word, escapes like \n and \x00
// work); one in single quotes is literal. stdin, keys, env and put's content
// are text: a Go string literal in double quotes is exactly those bytes,
// anything else is taken as written, and stdin and put add a newline to it.
//
// ${port}, ${sock} and ${home} expand, in every directive but mask, to the
// case's server port, its Unix socket path and its $HOME (and ${port1} to
// ${port8} to the nodes' ports). Both runs get the same argv[0],
// "redis-cli", and HOME, TERM=xterm, LANG=C, TZ=UTC and a plain PATH, and
// nothing else from the environment.
package conformance
