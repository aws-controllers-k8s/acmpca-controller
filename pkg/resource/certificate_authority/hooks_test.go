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
	"strings"
	"testing"

	ackv1alpha1 "github.com/aws-controllers-k8s/runtime/apis/core/v1alpha1"
	ackcompare "github.com/aws-controllers-k8s/runtime/pkg/compare"
	"github.com/aws/aws-sdk-go-v2/aws"
	svcsdktypes "github.com/aws/aws-sdk-go-v2/service/acmpca/types"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	svcapitypes "github.com/aws-controllers-k8s/acmpca-controller/apis/v1alpha1"
)

func TestCertificateAuthorityFromReplica(t *testing.T) {
	const replicaARN = "arn:aws:acm-pca:us-west-2:111122223333:certificate-authority/12345678-1234-1234-1234-123456789012"
	rm := &resourceManager{
		awsAccountID: ackv1alpha1.AWSAccountID("111122223333"),
		awsPartition: ackv1alpha1.AWSPartition("aws"),
		awsRegion:    ackv1alpha1.AWSRegion("us-west-2"),
	}
	desired := &resource{ko: &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			PrimaryCA: aws.String("arn:aws:acm-pca:us-east-1:111122223333:certificate-authority/12345678-1234-1234-1234-123456789012"),
		},
	}}

	got, err := rm.certificateAuthorityFromReplica(desired, &svcsdktypes.Replica{
		Arn:           aws.String(replicaARN),
		Status:        svcsdktypes.CertificateAuthorityStatusFailed,
		FailureReason: svcsdktypes.FailureReasonOther,
	})
	if err != nil {
		t.Fatalf("certificateAuthorityFromReplica returned an error: %v", err)
	}
	if got.ko.Status.ACKResourceMetadata == nil || got.ko.Status.ACKResourceMetadata.ARN == nil {
		t.Fatal("certificateAuthorityFromReplica did not set the replica ARN")
	}
	if arn := string(*got.ko.Status.ACKResourceMetadata.ARN); arn != replicaARN {
		t.Fatalf("replica ARN = %q, want %q", arn, replicaARN)
	}
	if got.ko.Status.ACKResourceMetadata.Region == nil || string(*got.ko.Status.ACKResourceMetadata.Region) != "us-west-2" {
		t.Fatalf("resource metadata Region = %v, want us-west-2", got.ko.Status.ACKResourceMetadata.Region)
	}
	if got.ko.Status.Status == nil || *got.ko.Status.Status != "FAILED" {
		t.Fatalf("status = %v, want FAILED", got.ko.Status.Status)
	}
	if got.ko.Status.FailureReason == nil || *got.ko.Status.FailureReason != "OTHER" {
		t.Fatalf("failure reason = %v, want OTHER", got.ko.Status.FailureReason)
	}
	if got.ko.Status.MultiRegionConfiguration == nil ||
		got.ko.Status.MultiRegionConfiguration.MultiRegionType == nil ||
		*got.ko.Status.MultiRegionConfiguration.MultiRegionType != "REPLICA" {
		t.Fatalf("multi-Region configuration = %#v, want REPLICA", got.ko.Status.MultiRegionConfiguration)
	}
}

func TestSetReplicaStatusFromObservedLeavesNilUnmanaged(t *testing.T) {
	rm := &resourceManager{}
	ko := &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			PrimaryCA: aws.String("arn:aws:acm-pca:us-east-1:111122223333:certificate-authority/12345678-1234-1234-1234-123456789012"),
		},
		Status: svcapitypes.CertificateAuthorityStatus{
			Status: aws.String("ACTIVE"),
		},
	}

	rm.setReplicaStatusFromObserved(ko)

	if ko.Spec.ReplicaStatus != nil {
		t.Fatalf("replicaStatus = %v, want nil", ko.Spec.ReplicaStatus)
	}
}

func TestSetReplicaStatusFromObservedMirrorsActionableStatus(t *testing.T) {
	rm := &resourceManager{}
	ko := &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			PrimaryCA:     aws.String("arn:aws:acm-pca:us-east-1:111122223333:certificate-authority/12345678-1234-1234-1234-123456789012"),
			ReplicaStatus: aws.String("ACTIVE"),
		},
		Status: svcapitypes.CertificateAuthorityStatus{
			Status: aws.String("DISABLED"),
		},
	}

	rm.setReplicaStatusFromObserved(ko)

	if ko.Spec.ReplicaStatus == nil || *ko.Spec.ReplicaStatus != "DISABLED" {
		t.Fatalf("replicaStatus = %v, want DISABLED", ko.Spec.ReplicaStatus)
	}
}

func TestSetReplicaStatusFromObservedDoesNotMirrorCreating(t *testing.T) {
	rm := &resourceManager{}
	ko := &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			PrimaryCA:     aws.String("arn:aws:acm-pca:us-east-1:111122223333:certificate-authority/12345678-1234-1234-1234-123456789012"),
			ReplicaStatus: aws.String("DISABLED"),
		},
		Status: svcapitypes.CertificateAuthorityStatus{
			Status: aws.String("CREATING"),
		},
	}

	rm.setReplicaStatusFromObserved(ko)

	if ko.Spec.ReplicaStatus == nil || *ko.Spec.ReplicaStatus != "DISABLED" {
		t.Fatalf("replicaStatus = %v, want desired DISABLED", ko.Spec.ReplicaStatus)
	}
}

func TestSetReplicaStatusFromObservedClearsPrimary(t *testing.T) {
	rm := &resourceManager{}
	ko := &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			PrimaryCA:     aws.String("arn:aws:acm-pca:us-east-1:111122223333:certificate-authority/12345678-1234-1234-1234-123456789012"),
			ReplicaStatus: aws.String("ACTIVE"),
		},
		Status: svcapitypes.CertificateAuthorityStatus{
			Status: aws.String("ACTIVE"),
			MultiRegionConfiguration: &svcapitypes.MultiRegionConfiguration{
				MultiRegionType: aws.String("PRIMARY"),
			},
		},
	}

	rm.setReplicaStatusFromObserved(ko)

	if ko.Spec.ReplicaStatus != nil {
		t.Fatalf("replicaStatus = %v, want nil for primary", ko.Spec.ReplicaStatus)
	}
}

func TestUpdateReplicaStatusRejectsPrimary(t *testing.T) {
	rm := &resourceManager{}
	desired := &resource{ko: &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			ReplicaStatus: aws.String("ACTIVE"),
		},
	}}
	latest := &resource{ko: &svcapitypes.CertificateAuthority{}}

	_, err := rm.updateReplicaStatus(context.Background(), desired, latest)
	if err == nil || !strings.Contains(err.Error(), "only be set for a replica") {
		t.Fatalf("error = %v, want replica-only terminal error", err)
	}
}

func TestCertificateAuthorityIsReplicaFallsBackToPrimaryCA(t *testing.T) {
	ko := &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			PrimaryCA: aws.String("arn:aws:acm-pca:us-east-1:111122223333:certificate-authority/12345678-1234-1234-1234-123456789012"),
		},
	}

	if !certificateAuthorityIsReplica(ko) {
		t.Fatal("primaryCA did not identify a replica before observed role was available")
	}
}

func TestUpdateReplicaStatusAllowsDeletingPrimary(t *testing.T) {
	rm := &resourceManager{}
	desired := &resource{ko: &svcapitypes.CertificateAuthority{
		ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &metav1.Time{}},
		Spec: svcapitypes.CertificateAuthoritySpec{
			ReplicaStatus: aws.String("DISABLED"),
		},
	}}
	latest := &resource{ko: &svcapitypes.CertificateAuthority{
		Status: svcapitypes.CertificateAuthorityStatus{
			MultiRegionConfiguration: &svcapitypes.MultiRegionConfiguration{
				MultiRegionType: aws.String("PRIMARY"),
			},
		},
	}}

	got, err := rm.updateReplicaStatus(context.Background(), desired, latest)
	if err != nil {
		t.Fatalf("deleting primary returned an error: %v", err)
	}
	if got != latest {
		t.Fatal("deleting primary did not return the observed resource")
	}
}

func TestValidateInitialReplicaImmutableFields(t *testing.T) {
	tests := map[string]func(*svcapitypes.CertificateAuthoritySpec){
		"certificateAuthorityConfiguration": func(spec *svcapitypes.CertificateAuthoritySpec) {
			spec.CertificateAuthorityConfiguration = &svcapitypes.CertificateAuthorityConfiguration{}
		},
		"keyStorageSecurityStandard": func(spec *svcapitypes.CertificateAuthoritySpec) {
			spec.KeyStorageSecurityStandard = aws.String("FIPS_140_2_LEVEL_3_OR_HIGHER")
		},
		"serviceAffiliation": func(spec *svcapitypes.CertificateAuthoritySpec) {
			spec.ServiceAffiliation = &svcapitypes.ServiceAffiliation{}
		},
		"type": func(spec *svcapitypes.CertificateAuthoritySpec) {
			spec.Type = aws.String("ROOT")
		},
		"usageMode": func(spec *svcapitypes.CertificateAuthoritySpec) {
			spec.UsageMode = aws.String("SERVICE_AFFILIATED")
		},
	}

	for name, setField := range tests {
		t.Run(name, func(t *testing.T) {
			desired := &resource{ko: &svcapitypes.CertificateAuthority{}}
			setField(&desired.ko.Spec)

			err := validateInitialReplicaImmutableFields(desired)
			if err == nil || !strings.Contains(err.Error(), "spec."+name) {
				t.Fatalf("error = %v, want terminal error naming spec.%s", err, name)
			}
		})
	}
}

func TestValidateInitialReplicaImmutableFieldsAllowsRecreation(t *testing.T) {
	arn := ackv1alpha1.AWSResourceName("arn:aws:acm-pca:us-west-2:111122223333:certificate-authority/12345678-1234-1234-1234-123456789012")
	desired := &resource{ko: &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			CertificateAuthorityConfiguration: &svcapitypes.CertificateAuthorityConfiguration{},
			KeyStorageSecurityStandard:        aws.String("FIPS_140_2_LEVEL_3_OR_HIGHER"),
			ServiceAffiliation:                &svcapitypes.ServiceAffiliation{},
			Type:                              aws.String("ROOT"),
			UsageMode:                         aws.String("SERVICE_AFFILIATED"),
		},
		Status: svcapitypes.CertificateAuthorityStatus{
			ACKResourceMetadata: &ackv1alpha1.ResourceMetadata{ARN: &arn},
		},
	}}

	if err := validateInitialReplicaImmutableFields(desired); err != nil {
		t.Fatalf("recreation with late-initialized fields returned an error: %v", err)
	}
}

func TestImmutableReplicaFieldDifference(t *testing.T) {
	tests := map[string]string{
		"certificate authority configuration": "Spec.CertificateAuthorityConfiguration.Subject.CommonName",
		"key storage security standard":       "Spec.KeyStorageSecurityStandard",
		"service affiliation":                 "Spec.ServiceAffiliation.ServiceAffiliationCode",
		"type":                                "Spec.Type",
		"usage mode":                          "Spec.UsageMode",
	}
	for name, path := range tests {
		t.Run(name, func(t *testing.T) {
			delta := ackcompare.NewDelta()
			delta.Add(path, nil, "different")
			if got := immutableReplicaFieldDifference(delta); got == "" {
				t.Fatalf("immutableReplicaFieldDifference(%s) returned no field", path)
			}
		})
	}

	delta := ackcompare.NewDelta()
	delta.Add("Spec.RevocationConfiguration", nil, "different")
	if got := immutableReplicaFieldDifference(delta); got != "" {
		t.Fatalf("mutable revocation configuration returned immutable field %q", got)
	}
}
