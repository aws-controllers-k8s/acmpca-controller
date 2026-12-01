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
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"

	svcapitypes "github.com/aws-controllers-k8s/acmpca-controller/apis/v1alpha1"
)

func TestResourceDeltaForPreDeleteIncludesReplicaStatus(t *testing.T) {
	desired := &resource{ko: &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			ReplicaStatus: aws.String("DISABLED"),
		},
	}}
	observed := &resource{ko: &svcapitypes.CertificateAuthority{
		Spec: svcapitypes.CertificateAuthoritySpec{
			ReplicaStatus: aws.String("ACTIVE"),
		},
	}}

	delta, merged := newResourceDeltaForPreDelete(desired, observed)

	if !delta.DifferentAt("Spec.ReplicaStatus") {
		t.Fatal("pre-delete delta did not include spec.replicaStatus")
	}
	if merged == nil || merged.ko.Spec.ReplicaStatus == nil ||
		*merged.ko.Spec.ReplicaStatus != "DISABLED" {
		t.Fatalf("merged replicaStatus = %v, want DISABLED", merged)
	}
}
