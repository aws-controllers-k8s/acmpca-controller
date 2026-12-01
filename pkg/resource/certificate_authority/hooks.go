// Copyright Amazon.com Inc. or its affiliates. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License"). You may
// not use this file except in compliance with the License. A copy of the
// License is located at
//
//     http://aws.amazon.com/apache2.0/
//
// or in the "license" file accompanying this file. This file is distributed
// on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either
// express or implied. See the License for the specific language governing
// permissions and limitations under the License.

package certificate_authority

import (
	"context"
	"fmt"

	ackv1alpha1 "github.com/aws-controllers-k8s/runtime/apis/core/v1alpha1"
	ackcompare "github.com/aws-controllers-k8s/runtime/pkg/compare"
	ackerr "github.com/aws-controllers-k8s/runtime/pkg/errors"
	ackrequeue "github.com/aws-controllers-k8s/runtime/pkg/requeue"
	ackrtlog "github.com/aws-controllers-k8s/runtime/pkg/runtime/log"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsarn "github.com/aws/aws-sdk-go-v2/aws/arn"
	svcsdk "github.com/aws/aws-sdk-go-v2/service/acmpca"
	svcsdktypes "github.com/aws/aws-sdk-go-v2/service/acmpca/types"

	svcapitypes "github.com/aws-controllers-k8s/acmpca-controller/apis/v1alpha1"
)

func (rm *resourceManager) getCertificateAuthorityCsr(
	ctx context.Context,
	resourceARN string,
) (*string, error) {
	input := &svcsdk.GetCertificateAuthorityCsrInput{}
	input.CertificateAuthorityArn = &resourceARN
	resp, err := rm.sdkapi.GetCertificateAuthorityCsr(ctx, input)
	rm.metrics.RecordAPICall("READ_ONE", "GetCertificateAuthorityCsr", err)
	if err != nil {
		return nil, err
	}
	csr := resp.Csr
	return csr, err
}

// getTags gets tags from given CA.
func (rm *resourceManager) getTags(
	ctx context.Context,
	resourceARN string,
) ([]*svcapitypes.Tag, error) {
	resp, err := rm.sdkapi.ListTags(
		ctx,
		&svcsdk.ListTagsInput{
			CertificateAuthorityArn: &resourceARN,
		},
	)
	rm.metrics.RecordAPICall("GET", "ListTags", err)
	if err != nil {
		return nil, err
	}
	tags := resourceTagsFromSDKTags(resp.Tags)
	return tags, nil
}

// syncTags updates tags of given CA to desired tags.
func (rm *resourceManager) syncTags(
	ctx context.Context,
	desired *resource,
	latest *resource,
) (err error) {
	rlog := ackrtlog.FromContext(ctx)
	exit := rlog.Trace("rm.syncTags")
	defer func(err error) { exit(err) }(err)

	arn := (*string)(latest.ko.Status.ACKResourceMetadata.ARN)

	desiredTags, _ := convertToOrderedACKTags(desired.ko.Spec.Tags)
	latestTags, _ := convertToOrderedACKTags(latest.ko.Spec.Tags)

	added, _, removed := ackcompare.GetTagsDifference(latestTags, desiredTags)

	toAdd := fromACKTags(added, nil)
	toRemove := fromACKTags(removed, nil)

	/*var toDelete []*string
	for _, removedElement := range toRemove {
		toDelete = append(toDelete, removedElement.Key)
	}*/

	if len(toRemove) > 0 {
		rlog.Debug("removing tags from CertificateAuthority", "tags", toRemove)
		_, err = rm.sdkapi.UntagCertificateAuthority(
			ctx,
			&svcsdk.UntagCertificateAuthorityInput{
				CertificateAuthorityArn: arn,
				Tags:                    sdkTagsFromResourceTags(toRemove),
			},
		)
		rm.metrics.RecordAPICall("UPDATE", "UntagCertificateAuthority", err)
		if err != nil {
			return err
		}
	}

	if len(toAdd) > 0 {
		rlog.Debug("adding tags to CertificateAuthority", "tags", toAdd)
		_, err = rm.sdkapi.TagCertificateAuthority(
			ctx,
			&svcsdk.TagCertificateAuthorityInput{
				CertificateAuthorityArn: arn,
				Tags:                    sdkTagsFromResourceTags(toAdd),
			},
		)
		rm.metrics.RecordAPICall("UPDATE", "TagCertificateAuthority", err)
		if err != nil {
			return err
		}
	}

	return nil
}

func sdkTagsFromResourceTags(
	rTags []*svcapitypes.Tag,
) []svcsdktypes.Tag {
	tags := make([]svcsdktypes.Tag, len(rTags))
	for i := range rTags {
		tags[i] = svcsdktypes.Tag{
			Key:   rTags[i].Key,
			Value: rTags[i].Value,
		}
	}
	return tags
}

func resourceTagsFromSDKTags(
	sdkTags []svcsdktypes.Tag,
) []*svcapitypes.Tag {
	tags := make([]*svcapitypes.Tag, len(sdkTags))
	for i := range sdkTags {
		tags[i] = &svcapitypes.Tag{
			Key:   sdkTags[i].Key,
			Value: sdkTags[i].Value,
		}
	}
	return tags
}

func validateInitialReplicaImmutableFields(desired *resource) error {
	if desired.ko.Status.ACKResourceMetadata != nil &&
		desired.ko.Status.ACKResourceMetadata.ARN != nil {
		return nil
	}

	var field string
	switch {
	case desired.ko.Spec.CertificateAuthorityConfiguration != nil:
		field = "spec.certificateAuthorityConfiguration"
	case desired.ko.Spec.KeyStorageSecurityStandard != nil:
		field = "spec.keyStorageSecurityStandard"
	case desired.ko.Spec.ServiceAffiliation != nil:
		field = "spec.serviceAffiliation"
	case desired.ko.Spec.Type != nil:
		field = "spec.type"
	case desired.ko.Spec.UsageMode != nil:
		field = "spec.usageMode"
	}
	if field == "" {
		return nil
	}
	return ackerr.NewTerminalError(fmt.Errorf(
		"%s cannot be set when creating a replica certificate authority; it is inherited from the primary CA",
		field,
	))
}

func immutableReplicaFieldDifference(delta *ackcompare.Delta) string {
	for _, field := range []string{
		"Spec.CertificateAuthorityConfiguration",
		"Spec.KeyStorageSecurityStandard",
		"Spec.ServiceAffiliation",
		"Spec.Type",
		"Spec.UsageMode",
	} {
		if delta.DifferentAt(field) {
			return field
		}
	}
	return ""
}

func (rm *resourceManager) createCertificateAuthorityReplica(
	ctx context.Context,
	desired *resource,
) (*resource, error) {
	if desired.ko.Spec.PrimaryCA == nil {
		return nil, ackerr.NewTerminalError(fmt.Errorf("spec.primaryCA is required for replica creation"))
	}
	if err := validateInitialReplicaImmutableFields(desired); err != nil {
		return nil, err
	}

	primaryARN, err := awsarn.Parse(*desired.ko.Spec.PrimaryCA)
	if err != nil {
		return nil, ackerr.NewTerminalError(fmt.Errorf("spec.primaryCA must be a valid ARN: %w", err))
	}

	input := &svcsdk.CreateCertificateAuthorityReplicaInput{
		CertificateAuthorityArn: desired.ko.Spec.PrimaryCA,
		ReplicaRegion:           aws.String(string(rm.awsRegion)),
		Tags:                    sdkTagsFromResourceTags(desired.ko.Spec.Tags),
	}
	resp, err := rm.sdkapi.CreateCertificateAuthorityReplica(
		ctx,
		input,
		withRegion(primaryARN.Region),
	)
	rm.metrics.RecordAPICall("CREATE", "CreateCertificateAuthorityReplica", err)
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.Replica == nil {
		return desired, ackerr.WrapPostCreateError(fmt.Errorf("CreateCertificateAuthorityReplica returned no replica"))
	}
	return rm.certificateAuthorityFromReplica(desired, resp.Replica)
}

func (rm *resourceManager) certificateAuthorityFromReplica(
	desired *resource,
	replica *svcsdktypes.Replica,
) (*resource, error) {
	if replica.Arn == nil {
		return desired, ackerr.WrapPostCreateError(fmt.Errorf("certificate authority replica has no ARN"))
	}

	ko := desired.ko.DeepCopy()
	rm.setStatusDefaults(ko)
	arn := ackv1alpha1.AWSResourceName(*replica.Arn)
	ko.Status.ACKResourceMetadata.ARN = &arn
	if replica.Status != "" {
		ko.Status.Status = aws.String(string(replica.Status))
	}
	if replica.FailureReason != "" {
		ko.Status.FailureReason = aws.String(string(replica.FailureReason))
	}
	ko.Status.MultiRegionConfiguration = &svcapitypes.MultiRegionConfiguration{
		MultiRegionType: aws.String(string(svcsdktypes.MultiRegionTypeReplica)),
	}
	return &resource{ko}, nil
}

func certificateAuthorityIsReplica(ko *svcapitypes.CertificateAuthority) bool {
	if ko.Status.MultiRegionConfiguration != nil &&
		ko.Status.MultiRegionConfiguration.MultiRegionType != nil {
		return *ko.Status.MultiRegionConfiguration.MultiRegionType ==
			string(svcsdktypes.MultiRegionTypeReplica)
	}
	return ko.Spec.PrimaryCA != nil
}

func (rm *resourceManager) setReplicaStatusFromObserved(
	ko *svcapitypes.CertificateAuthority,
) {
	if !certificateAuthorityIsReplica(ko) {
		ko.Spec.ReplicaStatus = nil
		return
	}
	if ko.Spec.ReplicaStatus == nil || ko.Status.Status == nil {
		return
	}
	observed := svcsdktypes.CertificateAuthorityStatus(*ko.Status.Status)
	if observed == svcsdktypes.CertificateAuthorityStatusActive ||
		observed == svcsdktypes.CertificateAuthorityStatusDisabled {
		ko.Spec.ReplicaStatus = aws.String(string(observed))
	}
}

func (rm *resourceManager) updateReplicaStatus(
	ctx context.Context,
	desired *resource,
	latest *resource,
) (*resource, error) {
	if !certificateAuthorityIsReplica(latest.ko) {
		if desired.ko.GetDeletionTimestamp() != nil {
			return latest, nil
		}
		return nil, ackerr.NewTerminalError(fmt.Errorf(
			"spec.replicaStatus can only be set for a replica certificate authority",
		))
	}
	if latest.ko.Status.ACKResourceMetadata == nil ||
		latest.ko.Status.ACKResourceMetadata.ARN == nil {
		return nil, fmt.Errorf("cannot update replica status without an ARN")
	}

	arn := string(*latest.ko.Status.ACKResourceMetadata.ARN)
	_, err := rm.sdkapi.UpdateCertificateAuthority(
		ctx,
		&svcsdk.UpdateCertificateAuthorityInput{
			CertificateAuthorityArn: &arn,
			Status:                  svcsdktypes.CertificateAuthorityStatus(*desired.ko.Spec.ReplicaStatus),
		},
	)
	rm.metrics.RecordAPICall("UPDATE", "UpdateCertificateAuthority", err)
	if err != nil {
		return nil, err
	}

	updated := latest.ko.DeepCopy()
	updated.Spec.ReplicaStatus = desired.ko.Spec.ReplicaStatus
	return &resource{updated}, ackrequeue.NeededAfter(
		nil,
		ackrequeue.DefaultRequeueAfterDuration,
	)
}

func withRegion(region string) func(*svcsdk.Options) {
	return func(options *svcsdk.Options) {
		options.Region = region
	}
}
