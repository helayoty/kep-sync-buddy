# KEP-6276: Integrate Workload with Deployment

## Summary

A Deployment can ask for gang scheduling of its Pods.

## Design Details

The Deployment controller creates one Workload per Deployment.
Alpha only uses objects it creates and owns.

```sh
# this is a shell comment, not a heading
kubectl get workloads
```

### Validation

The spec.scheduling field is immutable after creation.

## Future Work

### BYO Workload and PodGroup

Bring-your-own Workload support is left for a later release.
Bring-your-own PodGroup through schedulingGroup.podGroupName is not part of Alpha.

## Test Plan

Unit tests cover Workload creation.
