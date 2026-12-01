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

package certificate_authority_activation

import (
	"strings"
	"testing"

	svcsdktypes "github.com/aws/aws-sdk-go-v2/service/acmpca/types"
)

func TestCertificateAuthorityIsReplica(t *testing.T) {
	replica := &svcsdktypes.CertificateAuthority{
		MultiRegionConfiguration: &svcsdktypes.MultiRegionConfiguration{
			MultiRegionType: svcsdktypes.MultiRegionTypeReplica,
		},
	}
	if !certificateAuthorityIsReplica(replica) {
		t.Fatal("expected replica certificate authority")
	}

	primary := &svcsdktypes.CertificateAuthority{
		MultiRegionConfiguration: &svcsdktypes.MultiRegionConfiguration{
			MultiRegionType: svcsdktypes.MultiRegionTypePrimary,
		},
	}
	if certificateAuthorityIsReplica(primary) {
		t.Fatal("primary certificate authority was classified as a replica")
	}
}

func TestReplicaActivationNotSupportedError(t *testing.T) {
	err := replicaActivationNotSupportedError()
	if err == nil || !strings.Contains(err.Error(), "use spec.replicaStatus") {
		t.Fatalf("error = %v, want replicaStatus guidance", err)
	}
}
