package cli

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

// The cluster manager (--cluster), ported from Redis 7.2's redis-cli.c.

const (
	clusterSlots    = 16384
	clusterPortIncr = 10000

	nodeFlagMyself     = 1 << 0
	nodeFlagSlave      = 1 << 1
	nodeFlagFriend     = 1 << 2
	nodeFlagNoaddr     = 1 << 3
	nodeFlagDisconnect = 1 << 4
	nodeFlagFail       = 1 << 5

	optGetfriends = 1 << 0
	optCold       = 1 << 1
	optUpdate     = 1 << 2
	optQuiet      = 1 << 6
	optVerbose    = 1 << 7

	logInfo    = 1
	logWarn    = 2
	logErr     = 3
	logSuccess = 4

	clusterJoinCheckAfter = 20
)

const invalidHostArg = "[ERR] Invalid arguments: you need to pass either a valid " +
	"address (ie. 120.0.0.1:7000 or [::1]:7000) or space separated IP " +
	"and port (ie. 120.0.0.1 7000)\n"

type clusterNode struct {
	ctx           *hiredis.Context
	name          *string
	ip            string
	port          int
	busPort       int
	currentEpoch  uint64
	pingSent      int64
	pingRecv      int64
	flags         int
	flagsStr      []string
	replicate     *string
	dirty         bool
	slots         [clusterSlots]bool
	slotsCount    int
	replicasCount int
	friends       []*clusterNode
	migrating     []string // slot, destination, slot, destination, ...
	importing     []string // slot, source, ...
	weight        float32
	balance       int
	atomic        *bool // has atomic slot migration; nil until asked
}

func (n *clusterNode) nameStr() string {
	if n.name == nil {
		return "(null)"
	}
	return *n.name
}

type clusterManagerState struct {
	nodes              []*clusterNode
	nodesSet           bool
	errors             []string
	unreachableMasters int
}

func (c *CLI) cm() *clusterManagerState {
	if c.clusterState == nil {
		c.clusterState = &clusterManagerState{}
	}
	return c.clusterState
}

// clusterManagerLog prints, in color when TERM is an xterm.
func (c *CLI) clusterManagerLog(level int, format string, a ...any) {
	useColors := c.cfg.cmc.flags&cmdFlagColor != 0
	if useColors {
		c.printf("\033[")
		switch level {
		case logInfo:
			c.printf("29;1m")
		case logWarn:
			c.printf("33;1m")
		case logErr:
			c.printf("31;1m")
		case logSuccess:
			c.printf("32;1m")
		default:
			c.printf("0m")
		}
	}
	c.printf(format, a...)
	if useColors {
		c.printf("\033[0m")
	}
}

func (c *CLI) logInfo(format string, a ...any) { c.clusterManagerLog(logInfo, format, a...) }
func (c *CLI) logWarn(format string, a ...any) { c.clusterManagerLog(logWarn, format, a...) }
func (c *CLI) logErr(format string, a ...any)  { c.clusterManagerLog(logErr, format, a...) }
func (c *CLI) logOk(format string, a ...any)   { c.clusterManagerLog(logSuccess, format, a...) }

func (c *CLI) printReplyError(n *clusterNode, err string) {
	c.logErr("Node %s:%d replied with error:\n%s\n", n.ip, n.port, cstr(err))
}

func newClusterNode(ip string, port, busPort int) *clusterNode {
	n := &clusterNode{ip: ip, port: port, weight: 1.0}
	if busPort != 0 {
		n.busPort = busPort
	} else {
		n.busPort = port + clusterPortIncr
	}
	return n
}

func (n *clusterNode) resetSlots() {
	n.slots = [clusterSlots]bool{}
	n.slotsCount = 0
}

// command is CLUSTER_MANAGER_COMMAND: nil when the node's connection fails.
func (n *clusterNode) command(argv ...string) *hiredis.Reply {
	if n.ctx == nil {
		return nil
	}
	return n.ctx.Command(argv...)
}

// checkReply is clusterManagerCheckRedisReply: false for no reply or an
// error, which goes to err when given, and is printed otherwise.
func (c *CLI) checkReply(n *clusterNode, r *hiredis.Reply, err *string) bool {
	if r == nil || r.Type == hiredis.Error {
		if r != nil {
			if err != nil {
				*err = cstr(r.Str)
			} else {
				c.printReplyError(n, r.Str)
			}
		}
		return false
	}
	return true
}

func (c *CLI) startTransaction(n *clusterNode) bool {
	return c.checkReply(n, n.command("MULTI"), nil)
}

func (c *CLI) execTransaction(n *clusterNode, onerror func(r *hiredis.Reply, n *clusterNode, idx int) bool) bool {
	reply := n.command("EXEC")
	success := c.checkReply(n, reply, nil)
	if success {
		if reply.Type != hiredis.Array {
			return false
		}
		for i, r := range reply.Element {
			var e string
			hasErr := r.Type == hiredis.Error
			success = c.checkReply(n, r, &e)
			if !success && onerror != nil {
				success = onerror(r, n, i)
			}
			if hasErr && !success {
				c.printReplyError(n, e)
			}
			if !success {
				break
			}
		}
	}
	return success
}

// nodeConnect connects to a node and authenticates.
func (c *CLI) nodeConnect(n *clusterNode) bool {
	if n.ctx != nil {
		n.ctx.Free()
	}
	n.ctx = hiredis.ConnectTCP(n.ip, n.port, c.connOptions())
	if n.ctx.Err == 0 && c.cfg.tls {
		if errText, ok := c.cliSecureConnectionTo(n.ctx, n.ip); !ok && errText != "" {
			c.eprintf("TLS Error: %s\n", errText)
			n.ctx.Free()
			n.ctx = nil
			return false
		}
	}
	if n.ctx.Err != 0 {
		c.stderr.WriteString("Could not connect to Redis at ")
		c.eprintf("%s:%d: %s\n", n.ip, n.port, n.ctx.Errstr)
		n.ctx.Free()
		n.ctx = nil
		return false
	}
	setKeepAlive(n.ctx, keepaliveInterval)
	if auth := c.cfg.connInfo.auth; auth != nil {
		var reply *hiredis.Reply
		if c.cfg.connInfo.user == nil {
			reply = n.command("AUTH", cstr(*auth))
		} else {
			reply = n.command("AUTH", cstr(*c.cfg.connInfo.user), cstr(*auth))
		}
		if !c.checkReply(n, reply, nil) {
			return false
		}
	}
	return true
}

func removeNode(list []*clusterNode, n *clusterNode) []*clusterNode {
	for i, x := range list {
		if x == n {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}

// nodeByName finds a node by its ID, in any case.
func (c *CLI) nodeByName(name string) *clusterNode {
	if !c.cm().nodesSet {
		return nil
	}
	lc := strings.ToLower(cstr(name))
	for _, n := range c.cm().nodes {
		if n.name != nil && *n.name == lc {
			return n
		}
	}
	return nil
}

// nodeByAbbreviatedName finds a node by a prefix of its ID.
func (c *CLI) nodeByAbbreviatedName(name string) *clusterNode {
	if !c.cm().nodesSet {
		return nil
	}
	lc := strings.ToLower(cstr(name))
	for _, n := range c.cm().nodes {
		if n.name != nil && strings.HasPrefix(*n.name, lc) {
			return n
		}
	}
	return nil
}

func (c *CLI) getNodeRedisInfo(n *clusterNode, err *string) *hiredis.Reply {
	info := n.command("INFO")
	if err != nil {
		*err = ""
	}
	if info == nil {
		return nil
	}
	if info.Type == hiredis.Error {
		if err != nil {
			*err = cstr(info.Str)
		}
		return nil
	}
	return info
}

func (c *CLI) nodeIsCluster(n *clusterNode, err *string) bool {
	info := c.getNodeRedisInfo(n, err)
	if info == nil {
		return false
	}
	return int32(getLongInfoField(cstr(info.Str), "cluster_enabled")) != 0
}

func (c *CLI) nodeIsEmpty(n *clusterNode, err *string) bool {
	info := c.getNodeRedisInfo(n, err)
	if info == nil {
		return false
	}
	if strings.Contains(cstr(info.Str), "db0:") {
		return false
	}
	info = n.command("CLUSTER", "INFO")
	if err != nil {
		*err = ""
	}
	if !c.checkReply(n, info, err) {
		return false
	}
	return getLongInfoField(cstr(info.Str), "cluster_known_nodes") == 1
}

// nodeFlagString is the flags without "myself", comma separated.
func (n *clusterNode) flagString() string {
	var out []string
	for _, f := range n.flagsStr {
		if f == "myself" {
			continue
		}
		out = append(out, f)
	}
	return strings.Join(out, ",")
}

// slotsString is "[0-5460],[5462]".
func (n *clusterNode) slotsString() string {
	var b strings.Builder
	first, last := -1, -1
	for i := 0; i < clusterSlots; i++ {
		if n.slots[i] {
			if first == -1 {
				if b.Len() > 0 {
					b.WriteString(",")
				}
				first = i
				fmt.Fprintf(&b, "[%d", i)
			}
			last = i
		} else {
			if last >= 0 {
				if first == last {
					b.WriteString("]")
				} else {
					fmt.Fprintf(&b, "-%d]", last)
				}
			}
			last, first = -1, -1
		}
	}
	if last >= 0 {
		if first == last {
			b.WriteString("]")
		} else {
			fmt.Fprintf(&b, "-%d]", last)
		}
	}
	return b.String()
}

func (n *clusterNode) getJSON(errorCount int) string {
	replicate := "null"
	if n.replicate != nil {
		replicate = "\"" + *n.replicate + "\""
	}
	slots := strings.ReplaceAll(n.slotsString(), "-", ",")
	json := fmt.Sprintf("  {\n"+
		"    \"name\": \"%s\",\n"+
		"    \"host\": \"%s\",\n"+
		"    \"port\": %d,\n"+
		"    \"replicate\": %s,\n"+
		"    \"slots\": [%s],\n"+
		"    \"slots_count\": %d,\n"+
		"    \"flags\": \"%s\",\n"+
		"    \"current_epoch\": %d",
		n.nameStr(), n.ip, n.port, replicate, slots, n.slotsCount, n.flagString(), n.currentEpoch)
	if errorCount > 0 {
		json += fmt.Sprintf(",\n    \"cluster_errors\": %d", errorCount)
	}
	if len(n.migrating) > 0 {
		var parts []string
		for i := 0; i+1 < len(n.migrating); i += 2 {
			parts = append(parts, "\""+n.migrating[i]+"\": \""+n.migrating[i+1]+"\"")
		}
		if len(parts) > 0 {
			json += ",\n    \"migrating\": {" + strings.Join(parts, ",") + "}"
		}
	}
	if len(n.importing) > 0 {
		var parts []string
		for i := 0; i+1 < len(n.importing); i += 2 {
			parts = append(parts, "\""+n.importing[i]+"\": \""+n.importing[i+1]+"\"")
		}
		if len(parts) > 0 {
			json += ",\n    \"importing\": {" + strings.Join(parts, ",") + "}"
		}
	}
	return json + "\n  }"
}

// crc16 is the XMODEM CRC cluster slots are computed with.
func crc16(buf []byte) uint16 {
	var crc uint16
	for _, b := range buf {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// keyHashSlot is a key's slot, hashing only {tag} when there is one.
func keyHashSlot(key string) int {
	s := strings.IndexByte(key, '{')
	if s < 0 {
		return int(crc16([]byte(key)) & 0x3FFF)
	}
	e := strings.IndexByte(key[s+1:], '}')
	if e <= 0 {
		return int(crc16([]byte(key)) & 0x3FFF)
	}
	return int(crc16([]byte(key[s+1:s+1+e])) & 0x3FFF)
}

// nodeInfo is a node as the cluster manager lists it.
func (n *clusterNode) info(indent int) string {
	spaces := strings.Repeat(" ", indent)
	out := spaces
	role := "M"
	if n.flags&nodeFlagSlave != 0 {
		role = "S"
	}
	if n.dirty && n.replicate != nil {
		out += fmt.Sprintf("S: %s %s:%d", n.nameStr(), n.ip, n.port)
	} else {
		out += fmt.Sprintf("%s: %s %s:%d\n%s   slots:%s (%d slots) %s",
			role, n.nameStr(), n.ip, n.port, spaces, n.slotsString(), n.slotsCount, n.flagString())
	}
	if n.replicate != nil {
		out += fmt.Sprintf("\n%s   replicates %s", spaces, *n.replicate)
	} else if n.replicasCount != 0 {
		out += fmt.Sprintf("\n%s   %d additional replica(s)", spaces, n.replicasCount)
	}
	return out
}

func (c *CLI) showNodes() {
	for _, n := range c.cm().nodes {
		c.printf("%s\n", n.info(0))
	}
}

func (c *CLI) showClusterInfo() {
	masters, keys := 0, 0
	for _, n := range c.cm().nodes {
		if n.flags&nodeFlagSlave != 0 {
			continue
		}
		if n.name == nil {
			continue
		}
		replicas := 0
		dbsize := -1
		name := *n.name
		if len(name) > 8 {
			name = name[:8]
		}
		for _, r := range c.cm().nodes {
			if r == n || r.flags&nodeFlagSlave == 0 {
				continue
			}
			if r.replicate != nil && *r.replicate == *n.name {
				replicas++
			}
		}
		reply := n.command("DBSIZE")
		if reply != nil && reply.Type == hiredis.Integer {
			dbsize = int(int32(reply.Integer))
		}
		if dbsize < 0 {
			e := ""
			if reply != nil && reply.Type == hiredis.Error {
				e = reply.Str
			}
			c.printReplyError(n, e)
			return
		}
		c.printf("%s:%d (%s...) -> %d keys | %d slots | %d slaves.\n", n.ip, n.port, name, dbsize, n.slotsCount, replicas)
		masters++
		keys += dbsize
	}
	c.logOk("[OK] %d keys in %d masters.\n", keys, masters)
	keysPerSlot := float32(keys) / float32(clusterSlots)
	c.printf("%.2f keys per slot on average.\n", keysPerSlot)
}

func (c *CLI) addSlots(n *clusterNode, err *string) bool {
	*err = ""
	argv := []string{"CLUSTER", "ADDSLOTS"}
	for i := 0; i < clusterSlots && len(argv) < n.slotsCount+2; i++ {
		if n.slots[i] {
			argv = append(argv, strconv.Itoa(i))
		}
	}
	if len(argv) == 2 {
		return false
	}
	reply := n.command(argv...)
	if reply == nil {
		return false
	}
	return c.checkReply(n, reply, err)
}

// getSlotOwner is the node that serves slot, as n sees it.
func (c *CLI) getSlotOwner(n *clusterNode, slot int, err *string) *clusterNode {
	var owner *clusterNode
	reply := n.command("CLUSTER", "SLOTS")
	if c.checkReply(n, reply, err) {
		for _, r := range reply.Element {
			if len(r.Element) < 3 {
				continue
			}
			from := int(r.Element[0].Integer)
			to := int(r.Element[1].Integer)
			if slot < from || slot > to {
				continue
			}
			nr := r.Element[2]
			if len(nr.Element) >= 3 && nr.Element[2].Type != hiredis.Nil {
				owner = c.nodeByName(nr.Element[2].Str)
			} else if len(nr.Element) >= 2 {
				ip := cstr(nr.Element[0].Str)
				port := int(nr.Element[1].Integer)
				for _, nd := range c.cm().nodes {
					if nd.ip == ip && nd.port == port {
						owner = nd
						break
					}
				}
			}
			if owner != nil {
				break
			}
		}
	}
	return owner
}

func (c *CLI) setSlot(n1, n2 *clusterNode, slot int, status string, err *string) bool {
	reply := n1.command("CLUSTER", "SETSLOT", strconv.Itoa(slot), status, n2.nameStr())
	if err != nil {
		*err = ""
	}
	if reply == nil {
		if err != nil {
			*err = "CLUSTER SETSLOT failed to run"
		}
		return false
	}
	if reply.Type == hiredis.Error {
		if err != nil {
			*err = cstr(reply.Str)
		} else {
			c.printReplyError(n1, reply.Str)
		}
		return false
	}
	return true
}

func (c *CLI) clearSlotStatus(n *clusterNode, slot int) bool {
	return c.checkReply(n, n.command("CLUSTER", "SETSLOT", strconv.Itoa(slot), "STABLE"), nil)
}

func (c *CLI) delSlot(n *clusterNode, slot int, ignoreUnassigned bool) bool {
	reply := n.command("CLUSTER", "DELSLOTS", strconv.Itoa(slot))
	var e string
	hasErr := reply != nil && reply.Type == hiredis.Error
	success := c.checkReply(n, reply, &e)
	if !success && hasErr && ignoreUnassigned {
		var ownerErr string
		assigned := c.getSlotOwner(n, slot, &ownerErr)
		if assigned == nil {
			if ownerErr == "" {
				success = true
			} else {
				c.printReplyError(n, ownerErr)
			}
		}
	}
	if !success && hasErr {
		c.printReplyError(n, e)
	}
	return success
}

func (c *CLI) addSlot(n *clusterNode, slot int) bool {
	return c.checkReply(n, n.command("CLUSTER", "ADDSLOTS", strconv.Itoa(slot)), nil)
}

func (c *CLI) countKeysInSlot(n *clusterNode, slot int) int {
	reply := n.command("CLUSTER", "COUNTKEYSINSLOT", strconv.Itoa(slot))
	if c.checkReply(n, reply, nil) && reply.Type == hiredis.Integer {
		return int(int32(reply.Integer))
	}
	return -1
}

func (c *CLI) bumpEpoch(n *clusterNode) bool {
	return c.checkReply(n, n.command("CLUSTER", "BUMPEPOCH"), nil)
}

func (c *CLI) setSlotOwner(owner *clusterNode, slot int, doClear bool) bool {
	if !c.startTransaction(owner) {
		return false
	}
	c.delSlot(owner, slot, true)
	c.addSlot(owner, slot)
	if doClear {
		c.clearSlotStatus(owner, slot)
	}
	c.bumpEpoch(owner)
	return c.execTransaction(owner, func(r *hiredis.Reply, n *clusterNode, idx int) bool { return idx != 1 })
}

// compareKeysValues adds to diffs the keys whose values differ on n1 and n2.
func (c *CLI) compareKeysValues(n1, n2 *clusterNode, keys *hiredis.Reply, diffs *[]string) bool {
	const hashZero = "0000000000000000000000000000000000000000"
	argv := []string{"DEBUG", "DIGEST-VALUE"}
	for _, k := range keys.Element {
		argv = append(argv, k.Str)
	}
	r1 := n1.command(argv...)
	if r1 == nil {
		return false
	}
	r2 := n2.command(argv...)
	if r2 == nil {
		return false
	}
	success := r1.Type != hiredis.Error && r2.Type != hiredis.Error
	if r1.Type == hiredis.Error {
		c.printReplyError(n1, r1.Str)
		success = false
	}
	if r2.Type == hiredis.Error {
		c.printReplyError(n2, r2.Str)
		success = false
	}
	if !success {
		return false
	}
	for i, k := range keys.Element {
		h1, h2 := cstr(r1.Element[i].Str), cstr(r2.Element[i].Str)
		if h1 == hashZero || h2 == hashZero {
			continue
		}
		if h1 != h2 {
			*diffs = append(*diffs, cstr(k.Str))
		}
	}
	return true
}

// migrateKeysInReply MIGRATEs the keys in reply from source to target.
func (c *CLI) migrateKeysInReply(source, target *clusterNode, keys *hiredis.Reply, replace bool, timeout int, dots *string) *hiredis.Reply {
	argv := []string{"MIGRATE", target.ip, strconv.Itoa(target.port), "", "0", strconv.Itoa(timeout)}
	if replace {
		argv = append(argv, "REPLACE")
	}
	if auth := c.cfg.connInfo.auth; auth != nil {
		if user := c.cfg.connInfo.user; user != nil {
			argv = append(argv, "AUTH2", cstr(*user), cstr(*auth))
		} else {
			argv = append(argv, "AUTH", cstr(*auth))
		}
	}
	argv = append(argv, "KEYS")
	for _, k := range keys.Element {
		argv = append(argv, k.Str)
	}
	if dots != nil {
		*dots = strings.Repeat(".", len(keys.Element))
	}
	return source.command(argv...)
}

func (c *CLI) migrateKeysInSlot(source, target *clusterNode, slot, timeout, pipeline int, verbose bool, err *string) bool {
	success := true
	doFix := c.cfg.cmc.flags&cmdFlagFix != 0
	doReplace := c.cfg.cmc.flags&cmdFlagReplace != 0
	for {
		var dots string
		reply := source.command("CLUSTER", "GETKEYSINSLOT", strconv.Itoa(slot), strconv.Itoa(pipeline))
		if reply == nil {
			return false
		}
		var migrateReply *hiredis.Reply
		if reply.Type == hiredis.Error {
			success = false
			if err != nil {
				*err = cstr(reply.Str)
				c.printReplyError(source, *err)
			}
			break
		}
		if len(reply.Element) == 0 {
			break
		}
		var dp *string
		if verbose {
			dp = &dots
		}
		migrateReply = c.migrateKeysInReply(source, target, reply, false, timeout, dp)
		if migrateReply == nil {
			break
		}
		if migrateReply.Type == hiredis.Error {
			isBusy := strings.Contains(cstr(migrateReply.Str), "BUSYKEY")
			notServed := false
			if !isBusy {
				var ownerErr string
				servedBy := c.getSlotOwner(source, slot, &ownerErr)
				if servedBy == nil {
					if ownerErr == "" {
						notServed = true
					} else {
						c.printReplyError(source, ownerErr)
					}
				}
			}
			if isBusy || notServed {
				if doFix && notServed {
					c.logWarn("*** Slot was not served, setting owner to node %s:%d.\n", target.ip, target.port)
					c.setSlot(source, target, slot, "node", nil)
				}
				if isBusy {
					c.logWarn("\n*** Target key exists\n")
					if !doReplace {
						c.logWarn("*** Checking key values on both nodes...\n")
						var diffs []string
						if !c.compareKeysValues(source, target, reply, &diffs) {
							c.logErr("*** Value check failed!\n")
							success = false
							break
						}
						if len(diffs) > 0 {
							c.logErr("*** Found %d key(s) in both source node and target node having different values.\n"+
								"    Source node: %s:%d\n"+
								"    Target node: %s:%d\n"+
								"    Keys(s):\n", len(diffs), source.ip, source.port, target.ip, target.port)
							for _, k := range diffs {
								c.logErr("    - %s\n", k)
							}
							c.logErr("Please fix the above key(s) manually and try again or relaunch the command \n" +
								"with --cluster-replace option to force key overriding.\n")
							success = false
							break
						}
					}
					c.logWarn("*** Replacing target keys...\n")
				}
				migrateReply = c.migrateKeysInReply(source, target, reply, isBusy, timeout, nil)
				success = migrateReply != nil && migrateReply.Type != hiredis.Error
			} else {
				success = false
			}
			if !success {
				if migrateReply != nil {
					if err != nil {
						*err = cstr(migrateReply.Str)
					}
					c.printf("\n")
					c.printReplyError(source, migrateReply.Str)
				}
				break
			}
		}
		if verbose {
			c.printf("%s", dots)
			c.fflush()
		}
	}
	return success
}

// moveSlot moves a slot's keys and ownership from source to target.
func (c *CLI) moveSlot(source, target *clusterNode, slot, opts int, err *string) bool {
	if opts&optQuiet == 0 {
		c.printf("Moving slot %d from %s:%d to %s:%d: ", slot, source.ip, source.port, target.ip, target.port)
		c.fflush()
	}
	if err != nil {
		*err = ""
	}
	pipeline := c.cfg.cmc.pipeline
	timeout := c.cfg.cmc.timeout
	printDots := opts&optVerbose != 0
	cold := opts&optCold != 0
	if !cold {
		if !c.setSlot(target, source, slot, "importing", err) {
			return false
		}
		if !c.setSlot(source, target, slot, "migrating", err) {
			return false
		}
	}
	success := c.migrateKeysInSlot(source, target, slot, timeout, pipeline, printDots, err)
	if opts&optQuiet == 0 {
		c.printf("\n")
	}
	if !success {
		return false
	}
	if !cold {
		if !c.setSlot(target, target, slot, "node", err) {
			return false
		}
		ok := c.setSlot(source, target, slot, "node", err)
		const acceptable = "ERR Please use SETSLOT only with masters."
		if !ok && err != nil && strings.HasPrefix(*err, acceptable) {
			*err = ""
		} else if !ok && err != nil {
			return false
		}
		for _, n := range c.cm().nodes {
			if n == target || n == source {
				continue
			}
			if n.flags&nodeFlagSlave != 0 {
				continue
			}
			if !c.setSlot(n, target, slot, "node", err) {
				return false
			}
		}
	}
	if opts&optUpdate != 0 {
		source.slots[slot] = false
		target.slots[slot] = true
	}
	return true
}

// flushNodeConfig sends a dirty node's role: REPLICATE for a replica, the
// slots for a master.
func (c *CLI) flushNodeConfig(n *clusterNode, err *string) bool {
	if !n.dirty {
		return false
	}
	if err != nil {
		*err = ""
	}
	if n.replicate != nil {
		reply := n.command("CLUSTER", "REPLICATE", *n.replicate)
		if reply == nil || reply.Type == hiredis.Error {
			if reply != nil && err != nil {
				*err = cstr(reply.Str)
			}
			return false
		}
	} else {
		var e string
		added := c.addSlots(n, &e)
		if err != nil {
			*err = e
		}
		if !added || e != "" {
			n.dirty = false
			return false
		}
	}
	n.dirty = false
	return true
}

// waitForClusterJoin prints a dot a second until the nodes agree.
func (c *CLI) waitForClusterJoin() {
	c.printf("Waiting for the cluster to join\n")
	counter := 0
	checkAfter := clusterJoinCheckAfter + int(float32(len(c.cm().nodes))*0.15)
	for !c.isConfigConsistent() {
		c.printf(".")
		c.fflush()
		time.Sleep(time.Second)
		counter++
		if counter > checkAfter {
			status, order := c.getLinkStatus()
			if len(status) > 0 {
				c.printf("\n")
				c.logErr("Warning: %d node(s) may be unreachable\n", len(status))
				for _, addr := range order {
					from := status[addr]
					ip, _, busPort, ok := parseClusterNodeAddress(addr)
					if ok && busPort != 0 {
						c.logErr(" - The port %d of node %s may be unreachable from:\n", busPort, ip)
					} else {
						c.logErr(" - Node %s may be unreachable from:\n", addr)
					}
					for _, f := range from {
						c.logErr("   %s\n", f)
					}
					c.logErr("Cluster bus ports must be reachable by every node.\nRemember that cluster bus ports are different from standard instance ports.\n")
				}
			}
			counter = 0
		}
	}
	c.printf("\n")
}

// parseClusterNodeAddress reads ip:port[@bus_port], the ip in brackets
// when it is an IPv6 address.
func parseClusterNodeAddress(addr string) (ip string, port, busPort int, ok bool) {
	if at := strings.LastIndexByte(addr, '@'); at >= 0 {
		busPort = atoi(addr[at+1:])
		addr = addr[:at]
	}
	colon := strings.LastIndexByte(addr, ':')
	if colon < 0 {
		return "", 0, 0, false
	}
	ip = addr[:colon]
	if len(ip) >= 2 && ip[0] == '[' && ip[len(ip)-1] == ']' {
		ip = ip[1 : len(ip)-1]
	}
	return ip, atoi(addr[colon+1:]), busPort, true
}

var _ = math.MaxInt
