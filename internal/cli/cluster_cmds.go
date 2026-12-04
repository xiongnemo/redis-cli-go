package cli

import (
	"math"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

type clusterManagerCommandDef struct {
	name    string
	proc    func(c *CLI, argv []string) bool
	arity   int
	args    string
	options string
}

// clusterManagerCommands is set in init: help lists it.
var clusterManagerCommands []clusterManagerCommandDef

func init() {
	clusterManagerCommands = []clusterManagerCommandDef{
		{"create", (*CLI).cmdCreate, -2, "host1:port1 ... hostN:portN", "replicas <arg>"},
		{"check", (*CLI).cmdCheck, -1, "<host:port> or <host> <port> - separated by either colon or space", "search-multiple-owners"},
		{"info", (*CLI).cmdInfo, -1, "<host:port> or <host> <port> - separated by either colon or space", ""},
		{"fix", (*CLI).cmdFix, -1, "<host:port> or <host> <port> - separated by either colon or space", "search-multiple-owners,fix-with-unreachable-masters"},
		{"reshard", (*CLI).cmdReshard, -1, "<host:port> or <host> <port> - separated by either colon or space",
			"from <arg>,to <arg>,slots <arg>,yes,timeout <ms>,pipeline <arg>,replace"},
		{"rebalance", (*CLI).cmdRebalance, -1, "<host:port> or <host> <port> - separated by either colon or space",
			"weight <node1=w1...nodeN=wN>,use-empty-masters,timeout <ms>,simulate,pipeline <arg>,threshold <arg>,replace"},
		{"add-node", (*CLI).cmdAddNode, 2, "new_host:new_port existing_host:existing_port", "slave,master-id <arg>"},
		{"del-node", (*CLI).cmdDeleteNode, 2, "host:port node_id", ""},
		{"call", (*CLI).cmdCall, -2, "host:port command arg arg .. arg", "only-masters,only-replicas"},
		{"set-timeout", (*CLI).cmdSetTimeout, 2, "host:port milliseconds", ""},
		{"import", (*CLI).cmdImport, 1, "host:port", "from <arg>,from-user <arg>,from-pass <arg>,from-askpass,copy,replace"},
		{"backup", (*CLI).cmdBackup, 2, "host:port backup_directory", ""},
		{"help", (*CLI).cmdHelp, 0, "", ""},
	}
}

// validateClusterManagerCommand finds the --cluster subcommand and checks
// its number of arguments.
func (c *CLI) validateClusterManagerCommand() clusterManagerCommandProc {
	name := c.cfg.cmc.name
	argc := len(c.cfg.cmc.argv)
	var proc clusterManagerCommandProc
	for _, d := range clusterManagerCommands {
		if d.name == name {
			if (d.arity > 0 && argc != d.arity) || (d.arity < 0 && argc < -d.arity) {
				c.eprintf("[ERR] Wrong number of arguments for specified --cluster sub command\n")
				return nil
			}
			p := d.proc
			proc = func(argv []string) int {
				if p(c, argv) {
					return 1
				}
				return 0
			}
		}
	}
	if proc == nil {
		c.eprintf("Unknown --cluster subcommand\n")
	}
	return proc
}

// clusterManagerModeRun runs the subcommand and exits with its result.
func (c *CLI) clusterManagerModeRun(proc clusterManagerCommandProc) {
	c.cm().nodesSet = false
	ok := proc(c.cfg.cmc.argv)
	c.closeClusterNodes()
	if ok != 0 {
		c.exit(0)
	}
	c.exit(1)
}

func (c *CLI) closeClusterNodes() {
	for _, n := range c.cm().nodes {
		if n.ctx != nil {
			n.ctx.Free()
		}
	}
}

// getClusterHostFromCmdArgs is ip:port in one argument, or ip and port in
// two.
func getClusterHostFromCmdArgs(argv []string) (string, int, bool) {
	var ip string
	var port int
	if len(argv) == 1 {
		var ok bool
		ip, port, _, ok = parseClusterNodeAddress(argv[0])
		if !ok {
			return "", 0, false
		}
	} else {
		ip = argv[0]
		port = atoi(argv[1])
	}
	if ip == "" || port == 0 {
		return "", 0, false
	}
	return ip, port, true
}

func (c *CLI) invalidHostArg() bool {
	c.stderr.WriteString(invalidHostArg)
	return false
}

// --- create ---

type nodeArray struct {
	nodes []*clusterNode // the slots from the start of the allocation
	start int
	count int
}

func (a *nodeArray) add(n *clusterNode) {
	a.nodes[a.start+a.count] = n
	a.count++
}

func (a *nodeArray) shift() *clusterNode {
	n := a.nodes[a.start]
	if n != nil {
		a.count--
	}
	a.start++
	return n
}

func (a *nodeArray) reset() {
	if a.start > 0 {
		a.nodes = a.nodes[:a.start]
		a.start = 0
		a.count = 0
		for _, n := range a.nodes {
			if n != nil {
				a.count++
			}
		}
	}
}

func (a *nodeArray) live() []*clusterNode { return a.nodes[a.start:] }

func (c *CLI) antiAffinityScore(ipnodes []*nodeArray, offending *[]*clusterNode) int {
	score := 0
	for _, arr := range ipnodes {
		related := newRdict[string]()
		ip := ""
		for _, n := range arr.live() {
			if n == nil {
				continue
			}
			if ip == "" {
				ip = n.ip
			}
			key := n.nameStr()
			if n.replicate != nil {
				key = *n.replicate
			}
			types := ""
			if e, ok := related.Find(key); ok {
				types = e.val
			}
			if n.replicate != nil {
				types += "s"
			} else {
				types = "m" + types
			}
			related.Replace(key, types)
		}
		related.Each(func(name, types string) {
			if len(types) < 2 {
				return
			}
			if types[0] == 'm' {
				score += 10000 * (len(types) - 1)
			} else {
				score += len(types)
			}
			if offending == nil {
				return
			}
			for _, n := range c.cm().nodes {
				if n.replicate == nil {
					continue
				}
				if *n.replicate == name && n.ip == ip {
					*offending = append(*offending, n)
					break
				}
			}
		})
	}
	return score
}

func (c *CLI) optimizeAntiAffinity(ipnodes []*nodeArray) {
	score := c.antiAffinityScore(ipnodes, nil)
	if score == 0 {
		return
	}
	c.logInfo(">>> Trying to optimize slaves allocation for anti-affinity\n")
	nodeLen := len(c.cm().nodes)
	maxiter := 500 * nodeLen
	r := c.rng()
	for maxiter > 0 {
		var offenders []*clusterNode
		score = c.antiAffinityScore(ipnodes, &offenders)
		if score == 0 || len(offenders) == 0 {
			break
		}
		first := offenders[r.Intn(len(offenders))]
		var others []*clusterNode
		for _, n := range c.cm().nodes {
			if n != first && n.replicate != nil {
				others = append(others, n)
			}
		}
		if len(others) == 0 {
			break
		}
		second := others[r.Intn(len(others))]
		firstMaster, secondMaster := first.replicate, second.replicate
		first.replicate, first.dirty = secondMaster, true
		second.replicate, second.dirty = firstMaster, true
		if c.antiAffinityScore(ipnodes, nil) > score {
			first.replicate = firstMaster
			second.replicate = secondMaster
		}
		maxiter--
	}
	score = c.antiAffinityScore(ipnodes, nil)
	switch {
	case score == 0:
		c.clusterManagerLog(logSuccess, "%s\n", "[OK] Perfect anti-affinity obtained!")
	case score >= 10000:
		c.clusterManagerLog(logWarn, "%s\n", "[WARNING] Some slaves are in the same host as their master")
	default:
		c.clusterManagerLog(logWarn, "%s\n", "[WARNING] Some slaves of the same master are in the same host")
	}
}

// resolveIP is anetResolve: the address CLUSTER MEET needs.
func resolveIP(host string) (string, bool) {
	if ip := net.ParseIP(host); ip != nil {
		return ip.String(), true
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return "", false
	}
	return ips[0].String(), true
}

func (c *CLI) meet(node, first *clusterNode, firstIP string) *hiredis.Reply {
	if first.busPort == 0 || first.busPort == first.port+clusterPortIncr {
		return node.command("CLUSTER", "MEET", firstIP, strconv.Itoa(first.port))
	}
	return node.command("CLUSTER", "MEET", firstIP, strconv.Itoa(first.port), strconv.Itoa(first.busPort))
}

func (c *CLI) cmdCreate(argv []string) bool {
	cm := c.cm()
	cm.nodes = nil
	cm.nodesSet = true
	for _, addr := range argv {
		ip, port, _, ok := parseClusterNodeAddress(addr)
		if !ok {
			c.eprintf("Invalid address format: %s\n", addr)
			return false
		}
		node := newClusterNode(ip, port, 0)
		if !c.nodeConnect(node) {
			return false
		}
		var e string
		if !c.nodeIsCluster(node, &e) {
			c.printNotClusterNodeError(node, e)
			return false
		}
		if !c.nodeLoadInfo(node, 0, &e) {
			if e != "" {
				c.printReplyError(node, e)
			}
			return false
		}
		if !c.nodeIsEmpty(node, &e) {
			c.printNotEmptyNodeError(node, e)
			return false
		}
		cm.nodes = append(cm.nodes, node)
	}
	nodeLen := len(cm.nodes)
	replicas := c.cfg.cmc.replicas
	mastersCount := nodeLen / (replicas + 1)
	if mastersCount < 3 {
		c.logErr("*** ERROR: Invalid configuration for cluster creation.\n"+
			"*** Redis Cluster requires at least 3 master nodes.\n"+
			"*** This is not possible with %d nodes and %d replicas per node.", nodeLen, replicas)
		c.logErr("\n*** At least %d nodes are required.\n", 3*(replicas+1))
		return false
	}
	c.logInfo(">>> Performing hash slots allocation on %d nodes...\n", nodeLen)
	var ips []string
	ipNodes := make([]*nodeArray, nodeLen)
	for _, n := range cm.nodes {
		i := 0
		for ; i < len(ips); i++ {
			if ips[i] == n.ip {
				break
			}
		}
		if i == len(ips) {
			ips = append(ips, n.ip)
		}
		if ipNodes[i] == nil {
			ipNodes[i] = &nodeArray{nodes: make([]*clusterNode, nodeLen)}
		}
		ipNodes[i].add(n)
	}
	ipNodes = ipNodes[:len(ips)]
	var interleaved []*clusterNode
	for len(interleaved) < nodeLen {
		for _, arr := range ipNodes {
			if arr.count > 0 {
				interleaved = append(interleaved, arr.shift())
			}
		}
	}
	masters := interleaved[:mastersCount]
	interleaved = interleaved[mastersCount:]
	slotsPerNode := float32(clusterSlots) / float32(mastersCount)
	first := int64(0)
	cursor := float32(0)
	for i, master := range masters {
		last := int64(math.Round(float64(cursor + slotsPerNode - 1)))
		if last > clusterSlots || i == mastersCount-1 {
			last = clusterSlots - 1
		}
		if last < first {
			last = first
		}
		c.printf("Master[%d] -> Slots %d - %d\n", i, first, last)
		master.slotsCount = 0
		for j := first; j <= last; j++ {
			master.slots[j] = true
			master.slotsCount++
		}
		master.dirty = true
		first = last + 1
		cursor += slotsPerNode
	}
	if len(interleaved) > 0 {
		f := interleaved[0]
		copy(interleaved, interleaved[1:])
		interleaved[len(interleaved)-1] = f
	}
	assignUnused := false
	available := len(interleaved)
	for {
		for _, master := range masters {
			assigned := 0
			for assigned < replicas {
				if available == 0 {
					break
				}
				var found, slave *clusterNode
				firstIdx := -1
				for j, n := range interleaved {
					if n == nil {
						continue
					}
					if n.ip != master.ip {
						found = n
						interleaved[j] = nil
						break
					}
					if firstIdx < 0 {
						firstIdx = j
					}
				}
				if found != nil {
					slave = found
				} else if firstIdx >= 0 {
					slave = interleaved[firstIdx]
					interleaved = interleaved[firstIdx+1:]
				}
				if slave == nil {
					break
				}
				assigned++
				available--
				name := master.nameStr()
				slave.replicate = &name
				slave.dirty = true
				c.printf("Adding replica %s:%d to %s:%d\n", slave.ip, slave.port, master.ip, master.port)
				if assignUnused {
					break
				}
			}
		}
		if !assignUnused && available > 0 {
			assignUnused = true
			c.printf("Adding extra replicas...\n")
			continue
		}
		break
	}
	for _, arr := range ipNodes {
		arr.reset()
	}
	c.optimizeAntiAffinity(ipNodes)
	c.showNodes()
	if !c.confirmWithYes("Can I set the above configuration?", false) {
		return true
	}
	for _, node := range cm.nodes {
		var e string
		flushed := c.flushNodeConfig(node, &e)
		if !flushed && node.dirty && node.replicate == nil {
			if e != "" {
				c.printReplyError(node, e)
			}
			return false
		}
	}
	c.logInfo(">>> Nodes configuration updated\n")
	c.logInfo(">>> Assign a different config epoch to each node\n")
	epoch := 1
	for _, node := range cm.nodes {
		node.command("cluster", "set-config-epoch", strconv.Itoa(epoch))
		epoch++
	}
	c.logInfo(">>> Sending CLUSTER MEET messages to join the cluster\n")
	var firstNode *clusterNode
	var firstIP string
	for _, node := range cm.nodes {
		if firstNode == nil {
			firstNode = node
			ip, ok := resolveIP(node.ip)
			if !ok {
				c.eprintf("Invalid IP address or hostname specified: %s\n", node.ip)
				return false
			}
			firstIP = ip
			continue
		}
		reply := c.meet(node, firstNode, firstIP)
		if reply != nil {
			if reply.Type == hiredis.Error {
				c.printReplyError(node, reply.Str)
				return false
			}
		} else {
			c.eprintf("Failed to send CLUSTER MEET command.\n")
			return false
		}
	}
	time.Sleep(time.Second)
	c.waitForClusterJoin()
	for _, node := range cm.nodes {
		if !node.dirty {
			continue
		}
		var e string
		flushed := c.flushNodeConfig(node, &e)
		if !flushed && node.replicate == nil {
			if e != "" {
				c.printReplyError(node, e)
			}
			return false
		}
	}
	for _, node := range cm.nodes[1:] {
		if node.ctx != nil {
			node.ctx.Free()
		}
	}
	firstNode = cm.nodes[0]
	cm.nodes = nil
	if !c.loadInfoFromNode(firstNode) {
		return false
	}
	c.checkCluster(false)
	return true
}

// --- add-node, del-node, info, check, fix ---

func (c *CLI) cmdAddNode(argv []string) bool {
	refIP, refPort, ok := getClusterHostFromCmdArgs(argv[1:])
	if !ok {
		return c.invalidHostArg()
	}
	ip, port, ok := getClusterHostFromCmdArgs(argv[:1])
	if !ok {
		return c.invalidHostArg()
	}
	c.logInfo(">>> Adding node %s:%d to cluster %s:%d\n", ip, port, refIP, refPort)
	refnode := newClusterNode(refIP, refPort, 0)
	if !c.loadInfoFromNode(refnode) {
		return false
	}
	if !c.checkCluster(false) {
		return false
	}
	var masterNode *clusterNode
	if c.cfg.cmc.flags&cmdFlagSlave != 0 {
		if id := c.cfg.cmc.masterID; id != "" {
			masterNode = c.nodeByName(id)
			if masterNode == nil {
				c.logErr("[ERR] No such master ID %s\n", id)
				return false
			}
		} else {
			masterNode = c.nodeWithLeastReplicas()
			c.printf("Automatically selected master %s:%d\n", masterNode.ip, masterNode.port)
		}
	}
	newNode := newClusterNode(ip, port, 0)
	if !c.nodeConnect(newNode) {
		c.logErr("[ERR] Sorry, can't connect to node %s:%d\n", ip, port)
		return false
	}
	var e string
	if !c.nodeIsCluster(newNode, &e) {
		c.printNotClusterNodeError(newNode, e)
		return false
	}
	if !c.nodeLoadInfo(newNode, 0, &e) {
		if e != "" {
			c.printReplyError(newNode, e)
		}
		return false
	}
	if !c.nodeIsEmpty(newNode, &e) {
		c.printNotEmptyNodeError(newNode, e)
		return false
	}
	first := c.cm().nodes[0]
	c.cm().nodes = append(c.cm().nodes, newNode)

	if masterNode == nil {
		c.logInfo(">>> Getting functions from cluster\n")
		reply := refnode.command("FUNCTION", "DUMP")
		e = ""
		if !c.checkReply(refnode, reply, &e) {
			if e == "" {
				e = "NULL reply"
			}
			c.logInfo(">>> Failed retrieving Functions from the cluster, skip this step as Redis version do not support function command (error = '%s')\n", e)
		} else {
			c.logInfo(">>> Send FUNCTION LIST to %s:%d to verify there is no functions in it\n", ip, port)
			list := newNode.command("FUNCTION", "LIST")
			if !c.checkReply(newNode, list, &e) {
				if e == "" {
					e = "NULL reply"
				}
				c.logErr(">>> Failed on CLUSTER LIST (error = '%s')\r\n", e)
				return false
			}
			if len(list.Element) > 0 {
				c.logErr(">>> New node already contains functions and can not be added to the cluster. Use FUNCTION FLUSH and try again.\r\n")
				return false
			}
			c.logInfo(">>> Send FUNCTION RESTORE to %s:%d\n", ip, port)
			restore := newNode.command("FUNCTION", "RESTORE", reply.Str)
			if !c.checkReply(newNode, restore, &e) {
				if e == "" {
					e = "NULL reply"
				}
				c.logErr(">>> Failed loading functions to the new node (error = '%s')\r\n", e)
				return false
			}
		}
	}
	c.logInfo(">>> Send CLUSTER MEET to node %s:%d to make it join the cluster.\n", ip, port)
	firstIP, ok := resolveIP(first.ip)
	if !ok {
		c.eprintf("Invalid IP address or hostname specified: %s\n", first.ip)
		return false
	}
	if !c.checkReply(newNode, c.meet(newNode, first, firstIP), nil) {
		return false
	}
	if masterNode != nil {
		time.Sleep(time.Second)
		c.waitForClusterJoin()
		c.logInfo(">>> Configure node as replica of %s:%d.\n", masterNode.ip, masterNode.port)
		if !c.checkReply(newNode, newNode.command("CLUSTER", "REPLICATE", masterNode.nameStr()), nil) {
			return false
		}
	}
	c.logOk("[OK] New node added correctly.\n")
	return true
}

func (c *CLI) cmdDeleteNode(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv[:1])
	if !ok {
		return c.invalidHostArg()
	}
	nodeID := argv[1]
	c.logInfo(">>> Removing node %s from cluster %s:%d\n", nodeID, ip, port)
	ref := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(ref) {
		return false
	}
	node := c.nodeByName(nodeID)
	if node == nil {
		c.logErr("[ERR] No such node ID %s\n", nodeID)
		return false
	}
	if node.slotsCount != 0 {
		c.logErr("[ERR] Node %s:%d is not empty! Reshard data away and try again.\n", node.ip, node.port)
		return false
	}
	c.logInfo(">>> Sending CLUSTER FORGET messages to the cluster...\n")
	for _, n := range c.cm().nodes {
		if n == node {
			continue
		}
		if n.replicate != nil && strings.EqualFold(*n.replicate, nodeID) {
			master := c.nodeWithLeastReplicas()
			c.logInfo(">>> %s:%d as replica of %s:%d\n", n.ip, n.port, master.ip, master.port)
			if !c.checkReply(n, n.command("CLUSTER", "REPLICATE", master.nameStr()), nil) {
				return false
			}
		}
		if !c.checkReply(n, n.command("CLUSTER", "FORGET", nodeID), nil) {
			return false
		}
	}
	c.logInfo(">>> Sending CLUSTER RESET SOFT to the deleted node.\n")
	return c.checkReply(node, node.command("CLUSTER", "RESET", "SOFT"), nil)
}

func (c *CLI) cmdInfo(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv)
	if !ok {
		return c.invalidHostArg()
	}
	node := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(node) {
		return false
	}
	c.showClusterInfo()
	return true
}

func (c *CLI) cmdCheck(argv []string) bool {
	ip, port, ok := getClusterHostFromCmdArgs(argv)
	if !ok {
		return c.invalidHostArg()
	}
	node := newClusterNode(ip, port, 0)
	if !c.loadInfoFromNode(node) {
		return false
	}
	c.showClusterInfo()
	return c.checkCluster(false)
}

func (c *CLI) cmdFix(argv []string) bool {
	c.cfg.cmc.flags |= cmdFlagFix
	return c.cmdCheck(argv)
}

var _ = sort.Ints
