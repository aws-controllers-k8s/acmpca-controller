    if ko.Status.Status != nil &&
        *ko.Status.Status == string(svcsdktypes.CertificateAuthorityStatusDeleted) {
        if ko.Spec.PrimaryCA != nil {
            return nil, ackerr.NotFound
        }
        rm.setReplicaStatusFromObserved(ko)
        return &resource{ko}, nil
    }

    rm.setReplicaStatusFromObserved(ko)

    resourceARN := (*string)(ko.Status.ACKResourceMetadata.ARN)
    tags, err := rm.getTags(ctx, *resourceARN)
    if err != nil {
        return nil, err
    }
    ko.Spec.Tags = tags

    if ko.Spec.PrimaryCA == nil &&
        (ko.Status.MultiRegionConfiguration == nil ||
            ko.Status.MultiRegionConfiguration.MultiRegionType == nil ||
            *ko.Status.MultiRegionConfiguration.MultiRegionType != string(svcsdktypes.MultiRegionTypeReplica)) {
        ko.Status.CertificateSigningRequest, err = rm.getCertificateAuthorityCsr(ctx, *resourceARN)
        if err != nil && strings.HasPrefix(err.Error(), "RequestInProgressException") {
            return nil, ackrequeue.NeededAfter(err, ackrequeue.DefaultRequeueAfterDuration)
        }
        if err != nil {
            return nil, err
        }
    } else {
        ko.Status.CertificateSigningRequest = nil
    }