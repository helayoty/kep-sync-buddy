package deployment

// copyDelegationAnnotations propagates both annotations to the new ReplicaSet.
func copyDelegationAnnotations(from, to map[string]string) {
	for _, key := range []string{workloadNameAnnotation, groupTemplateAnnotation} {
		if v, ok := from[key]; ok {
			to[key] = v
		}
	}
}
