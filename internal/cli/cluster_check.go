package cli

import (
	"fmt"
	"strconv"
	"strings"
)

func (c *CLI) refuseWithUnreachableMasters(what string) {
	if c.cm().unreachableMasters > 0 && c.cfg.cmc.flags&cmdFlagFixWithUnreachableMasters == 0 {
		c.logWarn("*** Fixing %s with %d unreachable masters is dangerous: redis-cli will assume that slots about masters that are not reachable are not covered, and will try to reassign them to the reachable nodes. This can cause data loss and is rarely what you want to do. If you really want to proceed use the --cluster-fix-with-unreachable-masters option.\n", what, c.cm().unreachableMasters)
		c.exit(1)
	}
}

// fixSlotsCoverage covers the slots no node serves. It returns how many
// it fixed, or -1 on an error.
func (c *CLI) fixSlotsCoverage(all *[clusterSlots]bool) int {
	c.refuseWithUnreachableMasters("slots coverage")
	fixed := 0
	c.logInfo(">>> Fixing slots coverage...\n")
	uncovered := newRdict[[]*clusterNode]()
	for i := 0; i < clusterSlots; i++ {
		if all[i] {
			continue
		}
		var slotNodes []*clusterNode
		for _, n := range c.cm().nodes {
			if n.flags&nodeFlagSlave != 0 || n.replicate != nil {
				continue
			}
			reply := n.command("CLUSTER", "GETKEYSINSLOT", strconv.Itoa(i), "1")
			if !c.checkReply(n, reply, nil) {
				return -1
			}
			if len(reply.Element) > 0 {
				slotNodes = append(slotNodes, n)
			}
		}
		uncovered.Add(strconv.Itoa(i), slotNodes)
	}
	var none, single, multi []string
	uncovered.Each(func(slot string, nodes []*clusterNode) {
		switch len(nodes) {
		case 0:
			none = append(none, slot)
		case 1:
			single = append(single, slot)
		default:
			multi = append(multi, slot)
		}
	})
	const ignoreForce = true
	if len(none) > 0 {
		c.printf("The following uncovered slots have no keys across the cluster:\n")
		c.printSlotsList(none)
		if c.confirmWithYes("Fix these slots by covering with a random node?", ignoreForce) {
			for _, slot := range none {
				s := atoi(slot)
				n := c.nodeMasterRandom()
				c.logInfo(">>> Covering slot %s with %s:%d\n", slot, n.ip, n.port)
				if !c.setSlotOwner(n, s, false) {
					return -1
				}
				n.slots[s] = true
				fixed++
			}
		}
	}
	if len(single) > 0 {
		c.printf("The following uncovered slots have keys in just one node:\n")
		c.printSlotsList(single)
		if c.confirmWithYes("Fix these slots by covering with those nodes?", ignoreForce) {
			for _, slot := range single {
				s := atoi(slot)
				e, _ := uncovered.Find(slot)
				n := e.val[0]
				c.logInfo(">>> Covering slot %s with %s:%d\n", slot, n.ip, n.port)
				if !c.setSlotOwner(n, s, false) {
					return -1
				}
				n.slots[s] = true
				fixed++
			}
		}
	}
	if len(multi) > 0 {
		c.printf("The following uncovered slots have keys in multiple nodes:\n")
		c.printSlotsList(multi)
		if c.confirmWithYes("Fix these slots by moving keys into a single node?", ignoreForce) {
			for _, slot := range multi {
				e, _ := uncovered.Find(slot)
				nodes := e.val
				s := atoi(slot)
				target := c.getNodeWithMostKeysInSlot(nodes, s, nil)
				if target == nil {
					return -1
				}
				c.logInfo(">>> Covering slot %s moving keys to %s:%d\n", slot, target.ip, target.port)
				if !c.setSlotOwner(target, s, true) {
					return -1
				}
				target.slots[s] = true
				for _, src := range nodes {
					if src == target {
						continue
					}
					if !c.setSlot(src, target, s, "NODE", nil) {
						return -1
					}
					if !c.setSlot(src, target, s, "IMPORTING", nil) {
						return -1
					}
					if !c.moveSlot(src, target, s, optVerbose|optCold, nil) {
						return -1
					}
					if !c.clearSlotStatus(src, s) {
						return -1
					}
				}
				fixed++
			}
		}
	}
	return fixed
}

func contains(list []*clusterNode, n *clusterNode) bool {
	for _, x := range list {
		if x == n {
			return true
		}
	}
	return false
}

// fixOpenSlot closes a slot left importing or migrating.
func (c *CLI) fixOpenSlot(slot int) bool {
	c.refuseWithUnreachableMasters("open slots")
	c.logInfo(">>> Fixing open slot %d\n", slot)
	var owners, migrating, importing []*clusterNode
	var migratingStr, importingStr string
	var owner *clusterNode
	for _, n := range c.cm().nodes {
		if n.flags&nodeFlagSlave != 0 {
			continue
		}
		if n.slots[slot] {
			owners = append(owners, n)
		} else {
			r := n.command("CLUSTER", "COUNTKEYSINSLOT", strconv.Itoa(slot))
			if !c.checkReply(n, r, nil) {
				return false
			}
			if r.Integer > 0 {
				c.logWarn("*** Found keys about slot %d in non-owner node %s:%d!\n", slot, n.ip, n.port)
				owners = append(owners, n)
			}
		}
	}
	if len(owners) == 1 {
		owner = owners[0]
	}
	for _, n := range c.cm().nodes {
		if n.flags&nodeFlagSlave != 0 {
			continue
		}
		isMigrating, isImporting := false, false
		for i := 0; i+1 < len(n.migrating); i += 2 {
			if atoi(n.migrating[i]) == slot {
				sep := ","
				if len(migrating) == 0 {
					sep = ""
				}
				migratingStr += fmt.Sprintf("%s%s:%d", sep, n.ip, n.port)
				migrating = append(migrating, n)
				isMigrating = true
				break
			}
		}
		if !isMigrating {
			for i := 0; i+1 < len(n.importing); i += 2 {
				if atoi(n.importing[i]) == slot {
					sep := ","
					if len(importing) == 0 {
						sep = ""
					}
					importingStr += fmt.Sprintf("%s%s:%d", sep, n.ip, n.port)
					importing = append(importing, n)
					isImporting = true
					break
				}
			}
		}
		if !isMigrating && !isImporting && n != owner {
			r := n.command("CLUSTER", "COUNTKEYSINSLOT", strconv.Itoa(slot))
			if !c.checkReply(n, r, nil) {
				return false
			}
			if r.Integer > 0 {
				c.logWarn("*** Found keys about slot %d in node %s:%d!\n", slot, n.ip, n.port)
				sep := ","
				if len(importing) == 0 {
					sep = ""
				}
				importingStr += fmt.Sprintf("%s%s:%d", sep, n.ip, n.port)
				importing = append(importing, n)
			}
		}
	}
	if migratingStr != "" {
		c.printf("Set as migrating in: %s\n", migratingStr)
	}
	if importingStr != "" {
		c.printf("Set as importing in: %s\n", importingStr)
	}
	if owner == nil {
		c.logInfo(">>> No single clear owner for the slot, selecting an owner by # of keys...\n")
		owner = c.getNodeWithMostKeysInSlot(c.cm().nodes, slot, nil)
		if owner == nil {
			c.logErr("[ERR] Can't select a slot owner. Impossible to fix.\n")
			return false
		}
		c.logWarn("*** Configuring %s:%d as the slot owner\n", owner.ip, owner.port)
		if !c.clearSlotStatus(owner, slot) {
			return false
		}
		if !c.setSlotOwner(owner, slot, false) {
			return false
		}
		owner.slots[slot] = true
		migrating = removeNode(migrating, owner)
		importing = removeNode(importing, owner)
	}
	if len(owners) > 1 {
		for _, n := range owners {
			if n == owner {
				continue
			}
			if !c.delSlot(n, slot, true) {
				return false
			}
			n.slots[slot] = false
			if !c.setSlot(n, owner, slot, "node", nil) {
				return false
			}
			if !c.setSlot(n, owner, slot, "importing", nil) {
				return false
			}
			importing = removeNode(importing, n)
			importing = append(importing, n)
			migrating = removeNode(migrating, n)
		}
	}
	moveOpts := optVerbose
	success := true
	switch {
	case len(migrating) == 1 && len(importing) == 1:
		src, dst := migrating[0], importing[0]
		c.logInfo(">>> Case 1: Moving slot %d from %s:%d to %s:%d\n", slot, src.ip, src.port, dst.ip, dst.port)
		moveOpts |= optUpdate
		success = c.moveSlot(src, dst, slot, moveOpts, nil)
	case len(migrating) == 0 && len(importing) > 0:
		c.logInfo(">>> Case 2: Moving all the %d slot keys to its owner %s:%d\n", slot, owner.ip, owner.port)
		moveOpts |= optCold
		for _, n := range importing {
			if n == owner {
				continue
			}
			if !c.moveSlot(n, owner, slot, moveOpts, nil) {
				return false
			}
			c.logInfo(">>> Setting %d as STABLE in %s:%d\n", slot, n.ip, n.port)
			if !c.clearSlotStatus(n, slot) {
				return false
			}
		}
		for _, n := range c.cm().nodes {
			if n == owner || n.flags&nodeFlagSlave != 0 {
				continue
			}
			if !c.setSlot(n, owner, slot, "NODE", nil) {
				return false
			}
		}
	case len(migrating) == 1 && len(importing) > 1:
		src := migrating[0]
		var dst *clusterNode
		targetID := ""
		for i := 0; i+1 < len(src.migrating); i += 2 {
			if atoi(src.migrating[i]) == slot {
				targetID = src.migrating[i+1]
				break
			}
		}
		tryToFix := true
		for _, n := range importing {
			if c.countKeysInSlot(n, slot) > 0 {
				tryToFix = false
				break
			}
			if n.nameStr() == targetID {
				dst = n
			}
		}
		if !tryToFix {
			return c.unhandledOpenSlot(migratingStr, importingStr, owner)
		}
		if dst != nil {
			c.logInfo(">>> Case 3: Moving slot %d from %s:%d to %s:%d and closing it on all the other importing nodes.\n",
				slot, src.ip, src.port, dst.ip, dst.port)
			if !c.moveSlot(src, dst, slot, moveOpts, nil) {
				return false
			}
			for _, n := range importing {
				if n == dst {
					continue
				}
				if !c.clearSlotStatus(n, slot) {
					return false
				}
			}
		} else {
			c.logInfo(">>> Case 3: Closing slot %d on both migrating and importing nodes.\n", slot)
			if !c.clearSlotStatus(src, slot) {
				return false
			}
			for _, n := range importing {
				if !c.clearSlotStatus(n, slot) {
					return false
				}
			}
		}
	default:
		tryToClose := len(importing) == 0 && len(migrating) == 1
		if tryToClose {
			n := migrating[0]
			if owner == nil || owner != n {
				r := n.command("CLUSTER", "GETKEYSINSLOT", strconv.Itoa(slot), "10")
				ok := c.checkReply(n, r, nil)
				if r != nil && ok {
					tryToClose = len(r.Element) == 0
				}
				if !ok {
					return false
				}
			}
		}
		if tryToClose {
			n := migrating[0]
			c.logInfo(">>> Case 4: Closing slot %d on %s:%d\n", slot, n.ip, n.port)
			if !c.checkReply(n, n.command("CLUSTER", "SETSLOT", strconv.Itoa(slot), "STABLE"), nil) {
				return false
			}
		} else {
			return c.unhandledOpenSlot(migratingStr, importingStr, owner)
		}
	}
	return success
}

func (c *CLI) unhandledOpenSlot(migratingStr, importingStr string, owner *clusterNode) bool {
	c.logErr("[ERR] Sorry, redis-cli can't fix this slot yet (work in progress). Slot is set as migrating in %s, as importing in %s, owner is %s:%d\n",
		migratingStr, importingStr, owner.ip, owner.port)
	return false
}

func (c *CLI) fixMultipleSlotOwners(slot int, owners []*clusterNode) bool {
	c.logInfo(">>> Fixing multiple owners for slot %d...\n", slot)
	success := false
	owner := c.getNodeWithMostKeysInSlot(owners, slot, nil)
	if owner == nil {
		owner = owners[0]
	}
	c.logInfo(">>> Setting slot %d owner: %s:%d\n", slot, owner.ip, owner.port)
	if !c.setSlotOwner(owner, slot, false) {
		return false
	}
	for _, n := range c.cm().nodes {
		if n == owner || n.flags&nodeFlagSlave != 0 {
			continue
		}
		count := c.countKeysInSlot(n, slot)
		success = count >= 0
		if !success {
			break
		}
		c.delSlot(n, slot, true)
		if !c.setSlot(n, owner, slot, "node", nil) {
			return false
		}
		if count > 0 {
			success = c.moveSlot(n, owner, slot, optVerbose|optCold, nil)
			if !success {
				break
			}
		}
	}
	return success
}

// checkCluster is the cluster check that check, fix and most commands run.
func (c *CLI) checkCluster(quiet bool) bool {
	cm := c.cm()
	if len(cm.nodes) == 0 {
		return false
	}
	node := cm.nodes[0]
	c.logInfo(">>> Performing Cluster Check (using node %s:%d)\n", node.ip, node.port)
	result := true
	doFix := c.cfg.cmc.flags&cmdFlagFix != 0
	if !quiet {
		c.showNodes()
	}
	if !c.isConfigConsistent() {
		c.onError("[ERR] Nodes don't agree about configuration!")
		result = false
	} else {
		c.logOk("[OK] All nodes agree about slots configuration.\n")
	}
	c.logInfo(">>> Check for open slots...\n")
	var openSlots *rdict[string]
	for _, n := range cm.nodes {
		if n.migrating != nil {
			if openSlots == nil {
				openSlots = newRdict[string]()
			}
			var b strings.Builder
			fmt.Fprintf(&b, "[WARNING] Node %s:%d has slots in migrating state ", n.ip, n.port)
			for i := 0; i+1 < len(n.migrating); i += 2 {
				openSlots.Replace(n.migrating[i], n.migrating[i+1])
				if i > 0 {
					b.WriteString(",")
				}
				b.WriteString(n.migrating[i])
			}
			b.WriteString(".")
			c.onError(b.String())
		}
		if n.importing != nil {
			if openSlots == nil {
				openSlots = newRdict[string]()
			}
			var b strings.Builder
			fmt.Fprintf(&b, "[WARNING] Node %s:%d has slots in importing state ", n.ip, n.port)
			for i := 0; i+1 < len(n.importing); i += 2 {
				openSlots.Replace(n.importing[i], n.importing[i+1])
				if i > 0 {
					b.WriteString(",")
				}
				b.WriteString(n.importing[i])
			}
			b.WriteString(".")
			c.onError(b.String())
		}
	}
	if openSlots != nil {
		result = false
		var slots []string
		openSlots.Each(func(slot string, _ string) { slots = append(slots, slot) })
		c.logErr("%s.\n", "[WARNING] The following slots are open: "+strings.Join(slots, ","))
		if doFix {
			for _, slot := range slots {
				result = c.fixOpenSlot(atoi(slot))
				if !result {
					break
				}
			}
		}
	}
	c.logInfo(">>> Check slots coverage...\n")
	var all [clusterSlots]bool
	coverage := c.getCoveredSlots(&all)
	if coverage == clusterSlots {
		c.logOk("[OK] All %d slots covered.\n", clusterSlots)
	} else {
		c.onError(fmt.Sprintf("[ERR] Not all %d slots are covered by nodes.\n", clusterSlots))
		result = false
		if doFix {
			if c.fixSlotsCoverage(&all) > 0 {
				result = true
			}
		}
	}
	if c.cfg.cmc.flags&cmdFlagCheckOwners != 0 {
		c.logInfo(">>> Check for multiple slot owners...\n")
		withMultiple := 0
		for slot := 0; slot < clusterSlots; slot++ {
			var owners []*clusterNode
			for _, n := range cm.nodes {
				if n.flags&nodeFlagSlave != 0 {
					continue
				}
				if n.slots[slot] {
					owners = append(owners, n)
				} else if c.countKeysInSlot(n, slot) > 0 {
					owners = append(owners, n)
				}
			}
			if len(owners) > 1 {
				result = false
				c.logErr("[WARNING] Slot %d has %d owners:\n", slot, len(owners))
				for _, n := range owners {
					c.logErr("    %s:%d\n", n.ip, n.port)
				}
				withMultiple++
				if doFix {
					result = c.fixMultipleSlotOwners(slot, owners)
					if !result {
						c.logErr("Failed to fix multiple owners for slot %d\n", slot)
						break
					}
					withMultiple--
				}
			}
		}
		if withMultiple == 0 {
			c.logOk("[OK] No multiple owners found.\n")
		}
	}
	return result
}

// confirmWithYes asks, unless --cluster-yes answers for the user.
func (c *CLI) confirmWithYes(msg string, ignoreForce bool) bool {
	if !ignoreForce && c.cfg.cmc.flags&cmdFlagYes != 0 {
		return true
	}
	c.printf("%s (type 'yes' to accept): ", msg)
	c.fflush()
	buf := make([]byte, 4)
	n, _ := c.stdin.Read(buf)
	if n == 0 {
		return false
	}
	s := string(buf[:3])
	if n < 3 {
		s = string(buf[:n])
	}
	return s == "yes"
}
