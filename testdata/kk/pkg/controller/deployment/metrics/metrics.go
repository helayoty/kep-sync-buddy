package metrics

const deploymentSubsystem = "deployment"

// Opts mirrors the shape of a component-base metric definition.
type Opts struct {
	Subsystem string
	Name      string
	Help      string
}

var workloadSync = Opts{
	Subsystem: deploymentSubsystem,
	Name:      "workload_sync_total",
	Help:      "Number of Workload syncs done by the deployment controller.",
}
