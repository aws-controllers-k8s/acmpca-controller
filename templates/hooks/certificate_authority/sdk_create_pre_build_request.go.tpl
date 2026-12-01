	if desired.ko.Spec.PrimaryCA == nil && desired.ko.Spec.ReplicaStatus != nil {
		return nil, ackerr.NewTerminalError(fmt.Errorf(
			"spec.replicaStatus can only be set for a replica certificate authority",
		))
	}
	if desired.ko.Spec.PrimaryCA != nil {
		return rm.createCertificateAuthorityReplica(ctx, desired)
	}
