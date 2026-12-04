package cli

// The modes not ported yet (milestones M4 to M6). Each is replaced by its
// port; until then it says so and fails.

const (
	clusterManagerMigrateTimeout     = 60000
	clusterManagerMigratePipeline    = 10
	clusterManagerRebalanceThreshold = 2
)

func (c *CLI) notYet(what string) {
	c.eprintf("%s: %s is not implemented yet\n", c.name, what)
	c.exit(1)
}

type clusterManagerCommandProc func(argv []string) int

func (c *CLI) validateClusterManagerCommand() clusterManagerCommandProc {
	c.notYet("--cluster")
	return nil
}

func (c *CLI) clusterManagerModeRun(proc clusterManagerCommandProc) { c.notYet("--cluster") }
func (c *CLI) latencyMode()                                         { c.notYet("--latency") }
func (c *CLI) latencyDistMode()                                     { c.notYet("--latency-dist") }
func (c *CLI) vsetRecallMode()                                      { c.notYet("--vset-recall") }
func (c *CLI) sendCapa()                                            {}
func (c *CLI) sendReplconf(arg1, arg2 string) bool                  { return true }
func (c *CLI) slaveMode(sendSync bool)                              { c.notYet("--replica") }
func (c *CLI) sendRdbOnly()                                         {}
func (c *CLI) getRDB(node any)                                      { c.notYet("--rdb") }
func (c *CLI) pipeMode()                                            { c.notYet("--pipe") }
func (c *CLI) findBigKeys(memkeys bool, samples uint)               { c.notYet("--bigkeys") }
func (c *CLI) keyStats(samples uint, cursor uint64, top int)        { c.notYet("--keystats") }
func (c *CLI) findHotKeys()                                         { c.notYet("--hotkeys") }
func (c *CLI) statMode()                                            { c.notYet("--stat") }
func (c *CLI) scanMode()                                            { c.notYet("--scan") }
func (c *CLI) lruTestMode()                                         { c.notYet("--lru-test") }
func (c *CLI) intrinsicLatencyMode()                                { c.notYet("--intrinsic-latency") }
func (c *CLI) testHintSuite(file string)                            { c.notYet("--test_hint_file") }
