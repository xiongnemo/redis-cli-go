package conformance

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Cluster nodes have ports of their own, from nodeBase, maxNodes a case,
// and their bus ports busOffset above: all below Linux's ephemeral range
// and apart from the cases' single servers (basePort).
const (
	maxNodes  = 8
	nodeBase  = 12000
	busOffset = 4000
)

func (h *harness) nodePorts(index int) []int {
	ports := make([]int, maxNodes)
	for k := range ports {
		ports[k] = nodeBase + index*maxNodes + k
	}
	return ports
}

// query sends one command and returns its reply's text: a simple or bulk
// string, or an integer.
func (s *server) query(args ...string) (string, error) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.port)), time.Second)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write(encode(args)); err != nil {
		return "", err
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimSuffix(line, "\r\n")
	switch {
	case line == "":
		return "", fmt.Errorf("an empty reply")
	case line[0] == '+' || line[0] == ':':
		return line[1:], nil
	case line[0] == '-':
		return "", fmt.Errorf("%w: %s", errReply, line[1:])
	case line[0] == '$':
		n, _ := strconv.Atoi(line[1:])
		if n < 0 {
			return "", nil
		}
		b := make([]byte, n+2)
		if _, err := io.ReadFull(r, b); err != nil {
			return "", err
		}
		return string(b[:n]), nil
	}
	return "", fmt.Errorf("%q: not a string reply", line)
}

// startNodes starts n cluster-enabled servers.
func (h *harness) startNodes(p place, n int, extra []string) ([]*server, error) {
	var nodes []*server
	for k := 0; k < n; k++ {
		port := p.nodes[k]
		dir := filepath.Join(p.data, "node"+strconv.Itoa(k+1))
		// A fixed ID: CLUSTER NODES lists nodes in an order their IDs
		// decide, and random ones would make the two runs differ.
		if err := os.MkdirAll(dir, 0o755); err != nil {
			stopAll(nodes)
			return nil, err
		}
		conf := fmt.Sprintf("%s 127.0.0.1:%d@%d myself,master - 0 0 0 connected\nvars currentEpoch 0 lastVoteEpoch 0\n",
			NodeID(k+1), port, port+busOffset)
		if err := os.WriteFile(filepath.Join(dir, "nodes.conf"), []byte(conf), 0o644); err != nil {
			stopAll(nodes)
			return nil, err
		}
		args := append([]string{
			"--cluster-enabled", "yes",
			"--cluster-port", strconv.Itoa(port + busOffset),
			"--cluster-config-file", filepath.Join(dir, "nodes.conf"),
			"--cluster-node-timeout", "2000",
			// 8.12 refuses a cluster bus without TLS unless told it is
			// reachable by trusted hosts only.
			"--cluster-bus-port-protected-mode", "no",
		}, extra...)
		s, err := startServer(h.server, dir, port, p.sock+"."+strconv.Itoa(k+1), args)
		if err != nil {
			stopAll(nodes)
			return nil, err
		}
		nodes = append(nodes, s)
	}
	return nodes, nil
}

// NodeID is the k-th node's cluster ID (from 1): the SHA-1 of "node<k>",
// in hex, as random-looking as a real one.
func NodeID(k int) string {
	sum := sha1.Sum([]byte("node" + strconv.Itoa(k)))
	return hex.EncodeToString(sum[:])
}

func stopAll(nodes []*server) {
	for _, s := range nodes {
		s.stop()
	}
}

// joinCluster makes the nodes a cluster: masters taking the slots in
// even ranges, each with its replicas, every node agreeing on all of it.
func joinCluster(nodes []*server, masters, replicas int) error {
	ids := make([]string, len(nodes))
	for i, s := range nodes {
		id, err := s.query("CLUSTER", "MYID")
		if err != nil {
			return fmt.Errorf("CLUSTER MYID: %w", err)
		}
		ids[i] = id
	}
	for i := 0; i < masters; i++ {
		first := i * 16384 / masters
		last := (i+1)*16384/masters - 1
		if err := nodes[i].send([][]string{{"CLUSTER", "ADDSLOTSRANGE", strconv.Itoa(first), strconv.Itoa(last)}}); err != nil {
			return err
		}
	}
	for i, s := range nodes {
		if err := s.send([][]string{{"CLUSTER", "SET-CONFIG-EPOCH", strconv.Itoa(i + 1)}}); err != nil {
			return err
		}
	}
	for _, s := range nodes[1:] {
		meet := []string{"CLUSTER", "MEET", "127.0.0.1", strconv.Itoa(nodes[0].port), strconv.Itoa(nodes[0].port + busOffset)}
		if err := s.send([][]string{meet}); err != nil {
			return err
		}
	}
	known := func(s *server) (int, error) {
		out, err := s.query("CLUSTER", "NODES")
		if err != nil {
			return 0, err
		}
		n := 0
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if line != "" && !strings.Contains(line, "handshake") && !strings.Contains(line, "noaddr") {
				n++
			}
		}
		return n, nil
	}
	if err := waitFor(func() (bool, error) {
		for _, s := range nodes {
			n, err := known(s)
			if err != nil || n != len(nodes) {
				return false, err
			}
		}
		return true, nil
	}); err != nil {
		return fmt.Errorf("the nodes did not meet: %w", err)
	}
	for i := 0; i < masters; i++ {
		for j := 0; j < replicas; j++ {
			r := nodes[masters+i*replicas+j]
			if err := r.send([][]string{{"CLUSTER", "REPLICATE", ids[i]}}); err != nil {
				return err
			}
		}
	}
	// Every node sees the same slots and roles, the cluster is ok, and
	// replicas are in sync.
	return waitFor(func() (bool, error) {
		var first string
		for i, s := range nodes {
			info, err := s.query("CLUSTER", "INFO")
			if err != nil {
				return false, err
			}
			if !strings.Contains(info, "cluster_state:ok") {
				return false, nil
			}
			out, err := s.query("CLUSTER", "NODES")
			if err != nil {
				return false, err
			}
			sig := signature(out)
			if i == 0 {
				first = sig
			} else if sig != first {
				return false, nil
			}
			if i >= masters {
				repl, err := s.query("INFO", "replication")
				if err != nil {
					return false, err
				}
				if !strings.Contains(repl, "master_link_status:up") {
					return false, nil
				}
			}
		}
		return true, nil
	})
}

// signature is the slots and masters a CLUSTER NODES reply says, sorted.
func signature(nodes string) string {
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(nodes), "\n") {
		f := strings.Fields(line)
		if len(f) < 8 {
			continue
		}
		role := "master"
		if strings.Contains(f[2], "slave") {
			role = "slave-of-" + f[3]
		}
		lines = append(lines, f[0]+" "+role+" "+strings.Join(f[8:], " "))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

func waitFor(ok func() (bool, error)) error {
	deadline := time.Now().Add(30 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		done, err := ok()
		if done {
			return nil
		}
		last = err
		time.Sleep(100 * time.Millisecond)
	}
	if last != nil {
		return last
	}
	return fmt.Errorf("timed out")
}
