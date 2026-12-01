	if err := rm.validateCertificateAuthorityActivationTarget(ctx, desired); err != nil {
		return nil, err
	}
