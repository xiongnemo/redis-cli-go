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

func (c *CLI) keyStats(samples uint, cursor uint64, top int) { c.notYet("--keystats") }
