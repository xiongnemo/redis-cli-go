package cli

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

type reshardItem struct {
	source *clusterNode
	slot   int
}

func (c *CLI) nodeForResharding(id string, target *clusterNode) (*clusterNode, bool) {
	node := c.nodeByName(id)
	if node == nil || node.flags&nodeFlagSlave != 0 {
		c.logErr("*** The specified node (%s) is not known or not a master, please retry.\n", cstr(id))
		return nil, true
	} else if target != nil && node.nameStr() == target.nameStr() {
		c.logErr("*** It is not possible to use the target node as source node.\n")
		return nil, false
	}
	return node, false
}

func computeReshardTable(sources []*clusterNode, numslots int) []reshardItem {
	var moved []reshardItem
	sorted := append([]*clusterNode(nil), sources...)
	tot := 0
	for _, n := range sorted {
		tot += n.slotsCount
	}
	// qsort with "node2->slots_count - node1->slots_count": not stable,
	// but glibc's qsort is a merge sort for small arrays, which is.
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].slotsCount > sorted[j].slotsCount })
	for i, node := range sorted {
		n := float32(numslots) / float32(tot) * float32(node.slotsCount)
		if i == 0 {
			n = float32(math.Ceil(float64(n)))
		} else {
			n = float32(math.Floor(float64(n)))
		}
		max := int(n)
		count := 0
		for j := 0; j < clusterSlots; j++ {
			if !node.slots[j] {
				continue
			}
			if count >= max || len(moved) >= numslots {
				break
			}
			moved = append(moved, reshardItem{node, j})
			count++
		}
	}
	return moved
}

// readLine is the reshard prompts' read(2) of a line, at most size bytes;
// the rest of a longer line is dropped (with getchar, from stdio).
func (c *CLI) readAnswer(size int) (string, bool) {
	buf := make([]byte, size)
	n, _ := c.stdin.Read(buf)
	if n <= 0 {
		return "", false
	}
	if buf[n-1] != '\n' {
		for {
			ch, err := c.stdinBuf.ReadByte()
			if err != nil || ch == '\n' {
				break
			}
		}
	}
	return cstr(string(buf[:n-1])), true
}

func (c *CLI) cmdReshard(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv)
	if !ok {
		return c.invalidHostArg()
	}
	node := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(node) {
		return false
	}
	c.checkCluster(false)
	if len(c.cm().errors) > 0 {
		c.fflush()
		c.eprintf("*** Please fix your cluster problems before resharding\n")
		return false
	}
	slots := c.cfg.cmc.slots
	if slots == 0 {
		for slots <= 0 || slots > clusterSlots {
			c.printf("How many slots do you want to move (from 1 to %d)? ", clusterSlots)
			c.fflush()
			s, ok := c.readAnswer(6)
			if !ok {
				continue
			}
			slots = atoi(s)
		}
	}
	to := c.cfg.cmc.to
	for to == "" {
		c.printf("What is the receiving node ID? ")
		c.fflush()
		s, ok := c.readAnswer(255)
		if !ok {
			continue
		}
		to = s
	}
	target, _ := c.nodeForResharding(to, nil)
	if target == nil {
		return false
	}
	var sources []*clusterNode
	all := false
	if c.cfg.cmc.from == "" {
		c.printf("Please enter all the source node IDs.\n")
		c.printf("  Type 'all' to use all the nodes as source nodes for the hash slots.\n")
		c.printf("  Type 'done' once you entered all the source nodes IDs.\n")
		for {
			c.printf("Source node #%d: ", len(sources)+1)
			c.fflush()
			s, ok := c.readAnswer(255)
			if !ok {
				continue
			}
			if s == "done" {
				break
			} else if s == "all" {
				all = true
				break
			}
			src, raise := c.nodeForResharding(s, target)
			if src != nil {
				sources = append(sources, src)
			} else if raise {
				return false
			}
		}
	} else {
		parts := strings.Split(c.cfg.cmc.from, ",")
		for i, p := range parts {
			last := i == len(parts)-1
			if last && p == "" {
				break
			}
			if p == "all" {
				all = true
				break
			}
			src, raise := c.nodeForResharding(p, target)
			if src != nil {
				sources = append(sources, src)
			} else if raise {
				return false
			}
		}
	}
	if all {
		sources = nil
		for _, n := range c.cm().nodes {
			if n.flags&nodeFlagSlave != 0 || n.replicate != nil {
				continue
			}
			if n.nameStr() == target.nameStr() {
				continue
			}
			sources = append(sources, n)
		}
	}
	if len(sources) == 0 {
		c.eprintf("*** No source nodes given, operation aborted.\n")
		return false
	}
	c.printf("\nReady to move %d slots.\n", slots)
	c.printf("  Source nodes:\n")
	for _, s := range sources {
		c.printf("%s\n", s.info(4))
	}
	c.printf("  Destination node:\n")
	c.printf("%s\n", target.info(4))
	table := computeReshardTable(sources, slots)
	c.printf("  Resharding plan:\n")
	for _, item := range table {
		c.printf("    Moving slot %d from %s\n", item.slot, item.source.nameStr())
	}
	if c.cfg.cmc.flags&cmdFlagYes == 0 {
		c.printf("Do you want to proceed with the proposed reshard plan (yes/no)? ")
		c.fflush()
		buf := make([]byte, 4)
		n, _ := c.stdin.Read(buf)
		if n <= 0 || n < 3 || string(buf[:3]) != "yes" {
			return false
		}
	}
	// 8.12 moves each source's slots in one atomic slot migration, where
	// both ends have it, and slot by slot as before where not.
	for _, g := range groupBySource(table) {
		if !c.atomicMigration(g.source) || !c.atomicMigration(target) {
			for _, slot := range g.slots {
				var e string
				if !c.moveSlot(g.source, target, slot, optVerbose, &e) {
					if e != "" {
						c.logErr("clusterManagerMoveSlot failed: %s\n", e)
					}
					return false
				}
			}
			continue
		}
		c.printf("Moving %d slots from %s:%d to %s:%d\n", len(g.slots), g.source.ip, g.source.port, target.ip, target.port)
		if !c.migrateSlots(target, g.slots, true) {
			return false
		}
	}
	return true
}

// atomicMigration reports whether n has atomic slot migration (CLUSTER
// MIGRATION, Redis 8.4 and later), as 8.12 asks: INFO SERVER, once.
func (c *CLI) atomicMigration(n *clusterNode) bool {
	if n.atomic == nil {
		ok := false
		if r := n.command("INFO", "SERVER"); r != nil && r.Type != hiredis.Error {
			for _, line := range strings.Split(r.Str, "\r\n") {
				if v, found := strings.CutPrefix(line, "redis_version:"); found {
					f := strings.SplitN(v, ".", 3)
					if len(f) >= 2 {
						major, minor := atoi(f[0]), atoi(f[1])
						ok = major > 8 || major == 8 && minor >= 4
					}
				}
			}
		}
		n.atomic = &ok
	}
	return *n.atomic
}

type slotGroup struct {
	source *clusterNode
	slots  []int
}

// groupBySource splits a reshard table by source node, in its order.
func groupBySource(table []reshardItem) []slotGroup {
	var groups []slotGroup
	for _, item := range table {
		if n := len(groups); n > 0 && groups[n-1].source == item.source {
			groups[n-1].slots = append(groups[n-1].slots, item.slot)
			continue
		}
		groups = append(groups, slotGroup{item.source, []int{item.slot}})
	}
	return groups
}

// slotRanges is slots as CLUSTER MIGRATION IMPORT takes them: start and
// end of each run of consecutive slots.
func slotRanges(slots []int) []string {
	var out []string
	for i := 0; i < len(slots); {
		j := i
		for j+1 < len(slots) && slots[j+1] == slots[j]+1 {
			j++
		}
		out = append(out, strconv.Itoa(slots[i]), strconv.Itoa(slots[j]))
		i = j + 1
	}
	return out
}

// migrateSlots has target import the slots (CLUSTER MIGRATION IMPORT) and
// waits for the task to end.
func (c *CLI) migrateSlots(target *clusterNode, slots []int, say bool) bool {
	reply := target.command(append([]string{"CLUSTER", "MIGRATION", "IMPORT"}, slotRanges(slots)...)...)
	if reply == nil {
		c.logErr("*** Failed to start the slot migration on %s:%d\n", target.ip, target.port)
		return false
	}
	if reply.Type == hiredis.Error {
		c.printReplyError(target, reply.Str)
		return false
	}
	id := cstr(reply.Str)
	if say {
		c.printf("Waiting for migration task %s to complete.\n", id)
		c.fflush()
	}
	for {
		status := target.command("CLUSTER", "MIGRATION", "STATUS", "ID", id)
		if status == nil {
			return false
		}
		if status.Type == hiredis.Error {
			c.printReplyError(target, status.Str)
			return false
		}
		state, lastErr := migrationState(status)
		switch state {
		case "completed":
			return true
		case "failed", "canceled", "cancelled":
			c.logErr("*** Migration task %s %s: %s\n", id, state, lastErr)
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// migrationState reads state and last_error from a STATUS reply: an array
// of the task's fields and values (or of such arrays).
func migrationState(r *hiredis.Reply) (string, string) {
	fields := r
	if len(r.Element) > 0 && (r.Element[0].Type == hiredis.Array || r.Element[0].Type == hiredis.Map) {
		fields = r.Element[0]
	}
	state, lastErr := "", ""
	for i := 0; i+1 < len(fields.Element); i += 2 {
		switch cstr(fields.Element[i].Str) {
		case "state":
			state = cstr(fields.Element[i+1].Str)
		case "last_error":
			lastErr = cstr(fields.Element[i+1].Str)
		}
	}
	return state, lastErr
}

func (c *CLI) cmdRebalance(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv)
	if !ok {
		return c.invalidHostArg()
	}
	node := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(node) {
		return false
	}
	for _, w := range c.cfg.cmc.weight {
		eq := strings.IndexByte(w, '=')
		if eq < 0 {
			c.logErr("*** invalid input %s\n", w)
			return false
		}
		name := w[:eq]
		weight := float32(atof(w[eq+1:]))
		n := c.nodeByAbbreviatedName(name)
		if n == nil {
			c.logErr("*** No such master node %s\n", name)
			return false
		}
		n.weight = weight
	}
	totalWeight := float32(0)
	useEmpty := c.cfg.cmc.flags&cmdFlagEmptymaster != 0
	var involved []*clusterNode
	for _, n := range c.cm().nodes {
		if n.flags&nodeFlagSlave != 0 || n.replicate != nil {
			continue
		}
		if !useEmpty && n.slotsCount == 0 {
			n.weight = 0
			continue
		}
		totalWeight += n.weight
		involved = append(involved, n)
	}
	c.checkCluster(true)
	if len(c.cm().errors) > 0 {
		c.logErr("*** Please fix your cluster problems before rebalancing\n")
		return false
	}
	thresholdReached := false
	totalBalance := 0
	threshold := float32(c.cfg.cmc.threshold)
	weighted := append([]*clusterNode(nil), involved...)
	for _, n := range involved {
		expected := int(float32(clusterSlots) / totalWeight * n.weight)
		n.balance = n.slotsCount - expected
		totalBalance += n.balance
		over := false
		if threshold > 0 {
			if n.slotsCount > 0 {
				errPerc := float32(math.Abs(100 - (100.0 * float64(expected) / float64(n.slotsCount))))
				if errPerc > threshold {
					over = true
				}
			} else if expected > 1 {
				over = true
			}
		}
		if over {
			thresholdReached = true
		}
	}
	if !thresholdReached {
		c.logWarn("*** No rebalancing needed! All nodes are within the %.2f%% threshold.\n", c.cfg.cmc.threshold)
		return true
	}
	for totalBalance > 0 {
		for _, n := range involved {
			if n.balance <= 0 && totalBalance > 0 {
				n.balance--
				totalBalance--
			}
		}
	}
	sort.SliceStable(weighted, func(i, j int) bool { return weighted[i].balance < weighted[j].balance })
	c.logInfo(">>> Rebalancing across %d nodes. Total weight = %.2f\n", len(involved), totalWeight)
	if c.cfg.verbose {
		for _, n := range weighted {
			c.printf("%s:%d balance is %d slots\n", n.ip, n.port, n.balance)
		}
	}
	dstIdx, srcIdx := 0, len(weighted)-1
	simulate := c.cfg.cmc.flags&cmdFlagSimulate != 0
	for dstIdx < srcIdx {
		dst, src := weighted[dstIdx], weighted[srcIdx]
		db, sb := abs(dst.balance), abs(src.balance)
		numslots := db
		if sb < db {
			numslots = sb
		}
		if numslots > 0 {
			c.printf("Moving %d slots from %s:%d to %s:%d\n", numslots, src.ip, src.port, dst.ip, dst.port)
			table := computeReshardTable([]*clusterNode{src}, numslots)
			if len(table) != numslots {
				c.logErr("*** Assertion failed: Reshard table != number of slots")
				return false
			}
			switch {
			case simulate:
				c.printf("%s", strings.Repeat("#", len(table)))
			case c.atomicMigration(src) && c.atomicMigration(dst):
				// 8.12 migrates them atomically, then marks them all.
				slots := make([]int, len(table))
				for i, item := range table {
					slots[i] = item.slot
				}
				if !c.migrateSlots(dst, slots, false) {
					return false
				}
				for _, item := range table {
					item.source.slots[item.slot] = false
					dst.slots[item.slot] = true
				}
				c.printf("%s", strings.Repeat("#", len(table)))
			default:
				for _, item := range table {
					var e string
					if !c.moveSlot(item.source, dst, item.slot, optQuiet|optUpdate, &e) {
						c.logErr("*** clusterManagerMoveSlot: %s\n", e)
						return false
					}
					c.printf("#")
					c.fflush()
				}
			}
			c.printf("\n")
			c.fflush()
		}
		dst.balance += numslots
		src.balance -= numslots
		if dst.balance == 0 {
			dstIdx++
		}
		if src.balance == 0 {
			srcIdx--
		}
	}
	return true
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (c *CLI) cmdSetTimeout(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv[:1])
	if !ok {
		return c.invalidHostArg()
	}
	timeout := atoi(argv[1])
	if timeout < 100 {
		c.eprintf("Setting a node timeout of less than 100 milliseconds is a bad idea.\n")
		return false
	}
	node := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(node) {
		return false
	}
	okCount, errCount := 0, 0
	c.logInfo(">>> Reconfiguring node timeout in every cluster node...\n")
	for _, n := range c.cm().nodes {
		var e string
		reply := n.command("CONFIG", "SET", "cluster-node-timeout", strconv.Itoa(timeout))
		good := reply != nil && c.checkReply(n, reply, &e)
		if good {
			reply = n.command("CONFIG", "REWRITE")
			good = reply != nil && c.checkReply(n, reply, &e)
		}
		if good {
			c.logWarn("*** New timeout set for %s:%d\n", n.ip, n.port)
			okCount++
			continue
		}
		c.logErr("ERR setting node-timeout for %s:%d: %s\n", n.ip, n.port, e)
		errCount++
	}
	c.logInfo(">>> New node timeout set. %d OK, %d ERR.\n", okCount, errCount)
	return true
}

func (c *CLI) cmdImport(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv)
	if !ok {
		c.stderr.WriteString(invalidHostArg)
		return false
	}
	if c.cfg.cmc.from == "" {
		c.eprintf("%s", "[ERR] Option '--cluster-from' is required for subcommand 'import'.\n")
		return false
	}
	srcIP, srcPort, ok := getClusterHostFromCmdArgs([]string{c.cfg.cmc.from})
	if !ok {
		c.eprintf("%s", "[ERR] Invalid --cluster-from host. You need to pass a valid address (ie. 120.0.0.1:7000).\n")
		return false
	}
	c.logInfo(">>> Importing data from %s:%d to cluster %s:%d\n", srcIP, srcPort, ip, port)
	refnode := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(refnode) {
		return false
	}
	if !c.checkCluster(false) {
		return false
	}
	replyErr := ""
	success := true
	src := hiredis.ConnectTCP(srcIP, srcPort, c.connOptions())
	defer src.Free()
	finish := func() bool {
		if replyErr != "" {
			c.logErr("Source %s:%d replied with error:\n%s\n", srcIP, srcPort, replyErr)
		}
		return success
	}
	if src.Err != 0 {
		c.eprintf("Could not connect to Redis at %s:%d: %s.\n", srcIP, srcPort, src.Errstr)
		success = false
		return finish()
	}
	var fromUser *string
	if c.cfg.cmc.fromUser != "" {
		u := c.cfg.cmc.fromUser
		fromUser = &u
	}
	if !c.cliAuth(src, fromUser, c.cfg.cmc.fromPass) {
		success = false
		return finish()
	}
	saved := c.ctx
	c.ctx = src
	defer func() { c.ctx = saved }()
	reply := c.reconnectingRedisCommand("INFO")
	if reply == nil || reply.Type == hiredis.Error {
		if reply != nil {
			replyErr = cstr(reply.Str)
		}
		success = false
		return finish()
	}
	if getLongInfoField(cstr(reply.Str), "cluster_enabled") != 0 {
		c.logErr("[ERR] The source node should not be a cluster node.\n")
		success = false
		return finish()
	}
	reply = c.reconnectingRedisCommand("DBSIZE")
	if reply == nil || reply.Type == hiredis.Error {
		if reply != nil {
			replyErr = cstr(reply.Str)
		}
		success = false
		return finish()
	}
	c.logWarn("*** Importing %d keys from DB 0\n", int32(reply.Integer))
	var slotsMap [clusterSlots]*clusterNode
	for i := 0; i < clusterSlots; i++ {
		for _, n := range c.cm().nodes {
			if n.flags&nodeFlagSlave != 0 || n.slotsCount == 0 {
				continue
			}
			if n.slots[i] {
				slotsMap[i] = n
				break
			}
		}
	}
	var extra []string
	if auth := c.cfg.connInfo.auth; auth != nil {
		if user := c.cfg.connInfo.user; user != nil {
			extra = append(extra, "AUTH2", cstr(*user), cstr(*auth))
		} else {
			extra = append(extra, "AUTH", cstr(*auth))
		}
	}
	if c.cfg.cmc.flags&cmdFlagCopy != 0 {
		extra = append(extra, "COPY")
	}
	if c.cfg.cmc.flags&cmdFlagReplace != 0 {
		extra = append(extra, "REPLACE")
	}
	cursor := -999
	timeout := c.cfg.cmc.timeout
	for cursor != 0 {
		if cursor < 0 {
			cursor = 0
		}
		reply = c.reconnectingRedisCommand("SCAN", strconv.Itoa(cursor), "COUNT", "1000")
		if reply == nil || reply.Type == hiredis.Error {
			if reply != nil {
				replyErr = cstr(reply.Str)
			}
			success = false
			return finish()
		}
		if reply.Element[0].Type == hiredis.String {
			cursor = atoi(reply.Element[0].Str)
		} else if reply.Element[0].Type == hiredis.Integer {
			cursor = int(int32(reply.Element[0].Integer))
		}
		for _, kr := range reply.Element[1].Element {
			key := kr.Str
			target := slotsMap[keyHashSlot(key)]
			c.printf("Migrating %s to %s:%d: ", cstr(key), target.ip, target.port)
			args := append([]string{"MIGRATE", target.ip, strconv.Itoa(target.port), key, "0", strconv.Itoa(timeout)}, extra...)
			r := c.reconnectingRedisCommand(args...)
			if r == nil || r.Type == hiredis.Error {
				if r != nil {
					c.logErr("Source %s:%d replied with error:\n%s\n", srcIP, srcPort, cstr(r.Str))
				}
				success = false
				return finish()
			}
			c.logOk("OK\n")
		}
	}
	return finish()
}

func (c *CLI) cmdCall(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv[:1])
	if !ok {
		return c.invalidHostArg()
	}
	refnode := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(refnode) {
		return false
	}
	argv = argv[1:]
	c.logInfo(">>> Calling")
	for _, a := range argv {
		c.printf(" %s", cstr(a))
	}
	c.printf("\n")
	for _, n := range c.cm().nodes {
		if c.cfg.cmc.flags&cmdFlagMastersOnly != 0 && n.replicate != nil {
			continue
		}
		if c.cfg.cmc.flags&cmdFlagSlavesOnly != 0 && n.replicate == nil {
			continue
		}
		if n.ctx == nil && !c.nodeConnect(n) {
			continue
		}
		cs := make([]string, len(argv))
		for i, a := range argv {
			cs[i] = cstr(a)
		}
		n.ctx.AppendCommand(cs...)
		reply, ok := n.ctx.GetReply()
		if !ok || reply == nil {
			c.printf("%s:%d: Failed!\n", n.ip, n.port)
		} else {
			c.printf("%s:%d: %s\n", n.ip, n.port, cstr(string(c.cliFormatReplyRaw(reply))))
		}
	}
	return true
}

func (c *CLI) cmdBackup(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv[:1])
	if !ok {
		return c.invalidHostArg()
	}
	refnode := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(refnode) {
		return false
	}
	noIssues := c.checkCluster(false)
	errorsCount := 0
	if !noIssues {
		errorsCount = len(c.cm().errors)
	}
	c.cfg.cmc.backupDir = argv[1]
	var json strings.Builder
	json.WriteString("[\n")
	for i, node := range c.cm().nodes {
		if i > 0 {
			json.WriteString(",\n")
		}
		json.WriteString(node.getJSON(errorsCount))
		if node.replicate != nil {
			continue
		}
		c.logInfo(">>> Node %s:%d -> Saving RDB...\n", node.ip, node.port)
		c.fflush()
		c.getRDB(node)
	}
	json.WriteString("\n]")
	jsonpath := c.cfg.cmc.backupDir
	if !strings.HasSuffix(jsonpath, "/") {
		jsonpath += "/"
	}
	jsonpath += "nodes.json"
	c.fflush()
	c.logInfo("Saving cluster configuration to: %s\n", jsonpath)
	success := true
	if err := os.WriteFile(jsonpath, []byte(json.String()), 0o666); err != nil {
		c.logErr("Could not save nodes to: %s\n", jsonpath)
		success = false
	}
	if success {
		if !noIssues {
			c.logWarn("*** Cluster seems to have some problems, please be aware of it if you're going to restore this backup.\n")
		}
		c.logOk("[OK] Backup created into: %s\n", c.cfg.cmc.backupDir)
	} else {
		c.logOk("[ERR] Failed to back cluster!\n")
	}
	return success
}

// nodeRDBFilename is where backup writes a node's RDB.
func (c *CLI) nodeRDBFilename(n *clusterNode) string {
	f := c.cfg.cmc.backupDir
	if !strings.HasSuffix(f, "/") {
		f += "/"
	}
	return f + fmt.Sprintf("redis-node-%s-%d-%s.rdb", n.ip, n.port, n.nameStr())
}

func (c *CLI) cmdHelp(argv []string) bool {
	c.printf("Cluster Manager Commands:\n")
	const padding = 15
	for _, d := range clusterManagerCommands {
		c.printf("  %s%s%s\n", d.name, strings.Repeat(" ", max(0, padding-len(d.name))), d.args)
		if d.options != "" {
			for _, o := range strings.Split(d.options, ",") {
				if o == "" {
					continue
				}
				c.printf("%s  --cluster-%s\n", strings.Repeat(" ", padding), o)
			}
		}
	}
	c.printf("\nFor check, fix, reshard, del-node, set-timeout, info, rebalance, call, import, backup you can specify the host and port of any working node in the cluster.\n")
	c.printf("\nCluster Manager Options:\n")
	name := "--cluster-yes"
	c.printf("  %s%s%s\n", name, strings.Repeat(" ", max(0, padding-len(name))), "Automatic yes to cluster commands prompts")
	c.printf("\n")
	return false
}
