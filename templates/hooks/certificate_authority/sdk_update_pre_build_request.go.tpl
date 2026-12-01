	if certificateAuthorityIsReplica(latest.ko) {
		if field := immutableReplicaFieldDifference(delta); field != "" {
			return nil, ackerr.NewTerminalError(fmt.Errorf(
				"%s cannot be changed for a replica certificate authority; it is inherited from the primary CA",
				field,
			))
		}
	}
	if delta.DifferentAt("Spec.ReplicaStatus") && desired.ko.Spec.ReplicaStatus != nil {
		return rm.updateReplicaStatus(ctx, desired, latest)
	}
	if delta.DifferentAt("Spec.Tags") {
		err := rm.syncTags(ctx, desired, latest)
		if err != nil {
			return nil, err
		}
	}
	if !delta.DifferentExcept("Spec.Tags", "Spec.ReplicaStatus") {
		return desired, nil
	}
