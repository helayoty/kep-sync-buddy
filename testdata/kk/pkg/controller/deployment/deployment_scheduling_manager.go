package deployment

const (
	workloadNameAnnotation  = "scheduling.k8s.io/workload-name"
	groupTemplateAnnotation = "scheduling.k8s.io/group-template-name"
)

type schedulingManager struct{}

// hasDelegatedPodGroup reports whether another owner supplies the Workload.
func hasDelegatedPodGroup(annotations map[string]string) bool {
	return annotations[workloadNameAnnotation] != "" && annotations[groupTemplateAnnotation] != ""
}

func (m *schedulingManager) syncWorkload(annotations map[string]string) error {
	if hasDelegatedPodGroup(annotations) {
		// A delegated Deployment does not create its own Workload.
		return nil
	}
	return m.createWorkload()
}

func (m *schedulingManager) createWorkload() error { return nil }
