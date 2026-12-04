package cli

import (
	"sort"
	"strconv"
	"strings"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

// splitFields splits a CLUSTER NODES line at its first max spaces; rest is
// what follows the last split.
func splitFields(line string, max int) (fields []string, rest string, full bool) {
	for len(fields) < max {
		p := strings.IndexByte(line, ' ')
		if p < 0 {
			return fields, line, false
		}
		fields = append(fields, line[:p])
		line = line[p+1:]
	}
	return fields, line, true
}

// nodeLoadInfo reads CLUSTER NODES into the node (and, with
// optGetfriends, makes friends of the other nodes it lists).
func (c *CLI) nodeLoadInfo(node *clusterNode, opts int, err *string) bool {
	reply := node.command("CLUSTER", "NODES")
	*err = ""
	if !c.checkReply(node, reply, err) {
		return false
	}
	getfriends := opts&optGetfriends != 0
	lines := cstr(reply.Str)
	for {
		nl := strings.Index(lines, "\n")
		if nl < 0 {
			break
		}
		line := lines[:nl]
		lines = lines[nl+1:]
		fields, rest, full := splitFields(line, 8)
		get := func(i int) (string, bool) {
			if i < len(fields) {
				return fields[i], true
			}
			return "", false
		}
		name, hasName := get(0)
		addr, hasAddr := get(1)
		flags, hasFlags := get(2)
		masterID, hasMaster := get(3)
		pingSent, hasPingSent := get(4)
		pingRecv, hasPingRecv := get(5)
		configEpoch, hasEpoch := get(6)
		if !hasFlags {
			return false
		}
		if !hasAddr {
			c.eprintf("Error: invalid CLUSTER NODES reply\n")
			return false
		}
		ip, port, busPort, ok := parseClusterNodeAddress(addr)
		if !ok {
			c.eprintf("Error: invalid CLUSTER NODES reply\n")
			return false
		}
		myself := strings.Contains(flags, "myself")
		var current *clusterNode
		if myself {
			node.busPort = busPort
			node.flags |= nodeFlagMyself
			current = node
			node.resetSlots()
			if full {
				for _, slotsdef := range strings.Split(rest, " ") {
					if slotsdef == "" {
						continue
					}
					if slotsdef[0] == '[' {
						def := slotsdef[1:]
						if p := strings.Index(def, "->-"); p >= 0 {
							dst := def[p+3:]
							if b := strings.IndexByte(dst, ']'); b >= 0 {
								dst = dst[:b]
							}
							node.migrating = append(node.migrating, def[:p], dst)
						} else if p := strings.Index(def, "-<-"); p >= 0 {
							src := def[p+3:]
							if b := strings.IndexByte(src, ']'); b >= 0 {
								src = src[:b]
							}
							node.importing = append(node.importing, def[:p], src)
						}
					} else if dash := strings.IndexByte(slotsdef, '-'); dash >= 0 {
						start := atoi(slotsdef[:dash])
						stop := atoi(slotsdef[dash+1:])
						node.slotsCount += stop - (start - 1)
						for ; start <= stop; start++ {
							if start >= 0 && start < clusterSlots {
								node.slots[start] = true
							}
						}
					} else {
						s := atoi(slotsdef)
						if s >= 0 && s < clusterSlots {
							node.slots[s] = true
						}
						node.slotsCount++
					}
				}
			}
			node.dirty = false
		} else if !getfriends {
			if node.flags&nodeFlagMyself == 0 {
				continue
			}
			break
		} else {
			current = newClusterNode(ip, port, busPort)
			current.flags |= nodeFlagFriend
			node.friends = append(node.friends, current)
		}
		if hasName {
			n := name
			current.name = &n
		}
		current.flagsStr = []string{}
		for _, flag := range strings.Split(flags, ",") {
			if flag == "" {
				continue
			}
			switch flag {
			case "noaddr":
				current.flags |= nodeFlagNoaddr
			case "disconnected":
				current.flags |= nodeFlagDisconnect
			case "fail":
				current.flags |= nodeFlagFail
			case "slave":
				current.flags |= nodeFlagSlave
				if hasMaster {
					m := masterID
					current.replicate = &m
				}
			}
			current.flagsStr = append(current.flagsStr, flag)
		}
		if hasEpoch {
			current.currentEpoch = uint64(atoll(configEpoch))
		}
		if hasPingSent {
			current.pingSent = atoll(pingSent)
		}
		if hasPingRecv {
			current.pingRecv = atoll(pingRecv)
		}
		if !getfriends && myself {
			break
		}
	}
	return true
}

// loadInfoFromNode loads the whole cluster as node sees it.
func (c *CLI) loadInfoFromNode(node *clusterNode) bool {
	if node.ctx == nil && !c.nodeConnect(node) {
		return false
	}
	var e string
	if !c.nodeIsCluster(node, &e) {
		c.printNotClusterNodeError(node, e)
		return false
	}
	if !c.nodeLoadInfo(node, optGetfriends, &e) {
		if e != "" {
			c.printReplyError(node, e)
		}
		return false
	}
	cm := c.cm()
	cm.nodes = []*clusterNode{node}
	cm.nodesSet = true
	for _, friend := range node.friends {
		valid := false
		if friend.ip != "" && friend.port != 0 && (friend.ctx != nil || c.nodeConnect(friend)) {
			if c.nodeLoadInfo(friend, 0, &e) {
				if friend.flags&(nodeFlagNoaddr|nodeFlagDisconnect|nodeFlagFail) == 0 {
					cm.nodes = append(cm.nodes, friend)
					valid = true
				}
			} else {
				c.logErr("[ERR] Unable to load info for node %s:%d\n", friend.ip, friend.port)
			}
		}
		if !valid {
			if friend.flags&nodeFlagSlave == 0 {
				cm.unreachableMasters++
			}
			if friend.ctx != nil {
				friend.ctx.Free()
			}
		}
	}
	node.friends = nil
	for _, n := range cm.nodes {
		if n.replicate != nil {
			master := c.nodeByName(*n.replicate)
			if master == nil {
				c.logWarn("*** WARNING: %s:%d claims to be slave of unknown node ID %s.\n", n.ip, n.port, *n.replicate)
			} else {
				master.replicasCount++
			}
		}
	}
	return true
}

// getConfigSignature is the node's view of who serves which slots, sorted.
func (c *CLI) getConfigSignature(node *clusterNode) (string, bool) {
	reply := node.command("CLUSTER", "NODES")
	if reply == nil || reply.Type == hiredis.Error {
		return "", false
	}
	var configs []string
	lines := cstr(reply.Str)
	for {
		nl := strings.Index(lines, "\n")
		if nl < 0 {
			break
		}
		line := lines[:nl]
		lines = lines[nl+1:]
		fields, rest, full := splitFields(line, 8)
		if !full || len(fields) == 0 {
			continue
		}
		if rest == "" {
			continue
		}
		var slots []string
		for _, s := range strings.Split(rest, " ") {
			if s != "" && s[0] != '[' {
				slots = append(slots, s)
			}
		}
		if len(slots) > 0 {
			sort.Strings(slots)
			configs = append(configs, fields[0]+":"+strings.Join(slots, ","))
		}
	}
	if len(configs) == 0 {
		return "", false
	}
	sort.Strings(configs)
	return strings.Join(configs, "|"), true
}

func (c *CLI) isConfigConsistent() bool {
	cm := c.cm()
	if !cm.nodesSet {
		return false
	}
	if len(cm.nodes) <= 1 {
		return true
	}
	first, haveFirst := "", false
	for _, n := range cm.nodes {
		cfg, ok := c.getConfigSignature(n)
		if !ok {
			return false
		}
		if !haveFirst {
			first, haveFirst = cfg, true
		} else if cfg != first {
			return false
		}
	}
	return true
}

type clusterLink struct {
	name, addr  string
	handshaking bool
}

func (c *CLI) getDisconnectedLinks(node *clusterNode) ([]clusterLink, bool) {
	reply := node.command("CLUSTER", "NODES")
	if !c.checkReply(node, reply, nil) {
		return nil, false
	}
	var links []clusterLink
	lines := cstr(reply.Str)
	for {
		nl := strings.Index(lines, "\n")
		if nl < 0 {
			break
		}
		line := lines[:nl]
		lines = lines[nl+1:]
		fields, rest, _ := splitFields(line, 8)
		var name, addr, flags, link string
		if len(fields) > 0 {
			name = fields[0]
		}
		if len(fields) > 1 {
			addr = fields[1]
		}
		if len(fields) > 2 {
			flags = fields[2]
		}
		haveLink := false
		if len(fields) > 7 {
			link, haveLink = fields[7], true
		} else if len(fields) == 7 {
			link, haveLink = rest, true
		}
		if len(fields) < 3 || !haveLink {
			continue
		}
		if strings.Contains(flags, "myself") {
			continue
		}
		disconnected := strings.Contains(flags, "disconnected") || strings.Contains(link, "disconnected")
		handshaking := strings.Contains(flags, "handshake")
		if disconnected || handshaking {
			links = append(links, clusterLink{name: name, addr: addr, handshaking: handshaking})
		}
	}
	return links, true
}

// getLinkStatus maps each unreachable node's address to the nodes that
// cannot reach it.
func (c *CLI) getLinkStatus() (map[string][]string, []string) {
	cm := c.cm()
	if !cm.nodesSet {
		return nil, nil
	}
	status := map[string][]string{}
	var order []string
	for _, n := range cm.nodes {
		links, ok := c.getDisconnectedLinks(n)
		if !ok {
			continue
		}
		for _, l := range links {
			if _, seen := status[l.addr]; !seen {
				order = append(order, l.addr)
			}
			status[l.addr] = append(status[l.addr], formatAddrPlain(n.ip, n.port))
		}
	}
	return status, order
}

func formatAddrPlain(ip string, port int) string { return ip + ":" + itoa(port) }

func itoa(n int) string { return strconv.Itoa(n) }

func (c *CLI) onError(err string) {
	cm := c.cm()
	cm.errors = append(cm.errors, err)
	c.logErr("%s\n", err)
}

func (c *CLI) getCoveredSlots(all *[clusterSlots]bool) int {
	tot := 0
	for _, n := range c.cm().nodes {
		for i := 0; i < clusterSlots; i++ {
			if n.slots[i] && !all[i] {
				all[i] = true
				tot++
			}
		}
	}
	return tot
}

func (c *CLI) printSlotsList(slots []string) {
	var n clusterNode
	for _, s := range slots {
		slot := atoi(s)
		if slot >= 0 && slot < clusterSlots {
			n.slots[slot] = true
		}
	}
	c.printf("%s\n", n.slotsString())
}

func (c *CLI) getNodeWithMostKeysInSlot(nodes []*clusterNode, slot int, err *string) *clusterNode {
	var node *clusterNode
	numkeys := int64(0)
	if err != nil {
		*err = ""
	}
	for _, n := range nodes {
		if n.flags&nodeFlagSlave != 0 || n.replicate != nil {
			continue
		}
		r := n.command("CLUSTER", "COUNTKEYSINSLOT", itoa(slot))
		success := c.checkReply(n, r, err)
		if success {
			if r.Integer > numkeys || node == nil {
				numkeys = r.Integer
				node = n
			}
		}
		if !success {
			if err != nil && *err != "" {
				c.printReplyError(n, *err)
			}
			node = nil
			break
		}
	}
	return node
}

func (c *CLI) nodeWithLeastReplicas() *clusterNode {
	var node *clusterNode
	lowest := 0
	for _, n := range c.cm().nodes {
		if n.flags&nodeFlagSlave != 0 {
			continue
		}
		if node == nil || n.replicasCount < lowest {
			node = n
			lowest = n.replicasCount
		}
	}
	return node
}

func (c *CLI) nodeMasterRandom() *clusterNode {
	var masters []*clusterNode
	for _, n := range c.cm().nodes {
		if n.flags&nodeFlagSlave == 0 {
			masters = append(masters, n)
		}
	}
	if len(masters) == 0 {
		return nil
	}
	return masters[c.rng().Intn(len(masters))]
}

func (c *CLI) printNotEmptyNodeError(n *clusterNode, err string) {
	msg := err
	if msg == "" {
		msg = "is not empty. Either the node already knows other nodes (check with CLUSTER NODES) or contains some key in database 0."
	}
	c.logErr("[ERR] Node %s:%d %s\n", n.ip, n.port, msg)
}

func (c *CLI) printNotClusterNodeError(n *clusterNode, err string) {
	msg := err
	if msg == "" {
		msg = "is not configured as a cluster node."
	}
	c.logErr("[ERR] Node %s:%d %s\n", n.ip, n.port, msg)
}
