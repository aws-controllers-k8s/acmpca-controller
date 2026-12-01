# Copyright Amazon.com Inc. or its affiliates. All Rights Reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License"). You may
# not use this file except in compliance with the License. A copy of the
# License is located at
#
#     http://aws.amazon.com/apache2.0/
#
# or in the "license" file accompanying this file. This file is distributed
# on an "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either
# express or implied. See the License for the specific language governing
# permissions and limitations under the License.

"""Integration tests for CertificateAuthority replica creation mode."""

import time

import pytest
from acktest import tags
from acktest.k8s import resource as k8s
from acktest.resources import random_suffix_name
from botocore.exceptions import ClientError

from e2e import CRD_GROUP, CRD_VERSION, load_acmpca_resource, service_marker

CA_RESOURCE_PLURAL = "certificateauthorities"
ACTIVATION_RESOURCE_PLURAL = "certificateauthorityactivations"
PRIMARY_REGION = "us-east-1"
REPLICA_REGION = "us-west-2"
POLL_ATTEMPTS = 60
POLL_SECONDS = 5


def _wait_for_cr(reference, predicate, failure_message):
    resource = None
    for _ in range(POLL_ATTEMPTS):
        resource = k8s.get_resource(reference)
        if predicate(resource):
            return resource
        time.sleep(POLL_SECONDS)
    pytest.fail(f"{failure_message}: {resource}")


def _resource_arn(resource):
    return (
        resource.get("status", {})
        .get("ackResourceMetadata", {})
        .get("arn")
    )


def _condition(resource, condition_type):
    for current in resource.get("status", {}).get("conditions", []):
        if current["type"] == condition_type:
            return current
    return None


def _wait_for_ca_status(acmpca_client, ca_arn, expected_status):
    for _ in range(POLL_ATTEMPTS):
        ca = acmpca_client.describe_certificate_authority(
            CertificateAuthorityArn=ca_arn,
        )["CertificateAuthority"]
        if ca["Status"] == expected_status:
            return ca
        time.sleep(POLL_SECONDS)
    pytest.fail(f"certificate authority did not reach {expected_status}")


def _activate_root_ca(acmpca_client, ca_arn):
    for _ in range(POLL_ATTEMPTS):
        try:
            csr = acmpca_client.get_certificate_authority_csr(
                CertificateAuthorityArn=ca_arn,
            )["Csr"]
            break
        except ClientError as error:
            if error.response["Error"]["Code"] != "RequestInProgressException":
                raise
            time.sleep(POLL_SECONDS)
    else:
        pytest.fail("certificate authority CSR was not created")

    certificate_arn = acmpca_client.issue_certificate(
        CertificateAuthorityArn=ca_arn,
        Csr=csr.encode(),
        SigningAlgorithm="SHA256WITHRSA",
        TemplateArn="arn:aws:acm-pca:::template/RootCACertificate/V1",
        Validity={"Value": 10, "Type": "YEARS"},
        IdempotencyToken=ca_arn.rsplit("/", 1)[1],
    )["CertificateArn"]

    for _ in range(POLL_ATTEMPTS):
        try:
            certificate = acmpca_client.get_certificate(
                CertificateAuthorityArn=ca_arn,
                CertificateArn=certificate_arn,
            )["Certificate"]
            break
        except ClientError as error:
            if error.response["Error"]["Code"] != "RequestInProgressException":
                raise
            time.sleep(POLL_SECONDS)
    else:
        pytest.fail("root CA certificate was not issued")

    acmpca_client.import_certificate_authority_certificate(
        CertificateAuthorityArn=ca_arn,
        Certificate=certificate.encode(),
    )
    _wait_for_ca_status(acmpca_client, ca_arn, "ACTIVE")


def _disable_ca(acmpca_client, ca_arn):
    ca = acmpca_client.describe_certificate_authority(
        CertificateAuthorityArn=ca_arn,
    )["CertificateAuthority"]
    if ca["Status"] == "ACTIVE":
        acmpca_client.update_certificate_authority(
            CertificateAuthorityArn=ca_arn,
            Status="DISABLED",
        )
        _wait_for_ca_status(acmpca_client, ca_arn, "DISABLED")


def _delete_backend_ca(acmpca_client, ca_arn):
    try:
        ca = acmpca_client.describe_certificate_authority(
            CertificateAuthorityArn=ca_arn,
        )["CertificateAuthority"]
    except ClientError as error:
        if error.response["Error"]["Code"] == "ResourceNotFoundException":
            return
        raise

    if ca["Status"] == "DELETED":
        return
    _disable_ca(acmpca_client, ca_arn)
    acmpca_client.delete_certificate_authority(CertificateAuthorityArn=ca_arn)
    _wait_for_ca_status(acmpca_client, ca_arn, "DELETED")


@service_marker
class TestCertificateAuthorityReplicaMode:

    def test_replica_creation_mode(
        self,
        service_affiliated_acmpca_client,
        replica_acmpca_client,
    ):
        run_id = random_suffix_name("ca-replica-mode", 40)
        primary_ref = k8s.create_reference(
            CRD_GROUP,
            CRD_VERSION,
            CA_RESOURCE_PLURAL,
            f"{run_id}-primary",
            namespace="default",
        )
        replica_ref = k8s.create_reference(
            CRD_GROUP,
            CRD_VERSION,
            CA_RESOURCE_PLURAL,
            f"{run_id}-replica",
            namespace="default",
        )
        invalid_replica_ref = k8s.create_reference(
            CRD_GROUP,
            CRD_VERSION,
            CA_RESOURCE_PLURAL,
            f"{run_id}-replica-invalid",
            namespace="default",
        )
        activation_ref = k8s.create_reference(
            CRD_GROUP,
            CRD_VERSION,
            ACTIVATION_RESOURCE_PLURAL,
            f"{run_id}-replica-status",
            namespace="default",
        )
        adoption_ref = k8s.create_reference(
            CRD_GROUP,
            CRD_VERSION,
            CA_RESOURCE_PLURAL,
            f"{run_id}-replica-adopt",
            namespace="default",
        )
        conflict_ref = k8s.create_reference(
            CRD_GROUP,
            CRD_VERSION,
            CA_RESOURCE_PLURAL,
            f"{run_id}-replica-conflict",
            namespace="default",
        )
        primary_arn = None
        replica_arn = None

        try:
            primary = load_acmpca_resource(
                "certificate_authority_service_affiliated",
                additional_replacements={
                    "NAME": primary_ref.name,
                    "COMMON_NAME": primary_ref.name,
                },
            )
            primary["metadata"]["annotations"][
                "services.k8s.aws/deletion-policy"
            ] = "delete"
            k8s.create_custom_resource(primary_ref, primary)
            primary_cr = _wait_for_cr(
                primary_ref,
                lambda resource: _resource_arn(resource) is not None,
                "primary CA did not receive an ARN",
            )
            primary_arn = _resource_arn(primary_cr)
            replica_arn = primary_arn.replace(
                f":{PRIMARY_REGION}:",
                f":{REPLICA_REGION}:",
                1,
            )
            _activate_root_ca(service_affiliated_acmpca_client, primary_arn)

            invalid_replica = load_acmpca_resource(
                "certificate_authority_replica_mode",
                additional_replacements={
                    "NAME": invalid_replica_ref.name,
                    "PRIMARY_CA_NAME": primary_ref.name,
                    "REPLICA_REGION": REPLICA_REGION,
                },
            )
            invalid_replica["spec"]["type"] = "SUBORDINATE"
            k8s.create_custom_resource(invalid_replica_ref, invalid_replica)
            rejected_replica = _wait_for_cr(
                invalid_replica_ref,
                lambda resource: (
                    (_condition(resource, "ACK.Terminal") or {}).get("status")
                    == "True"
                ),
                "replica with an inherited immutable field was not rejected",
            )
            assert "spec.type cannot be set" in (
                _condition(rejected_replica, "ACK.Terminal")["message"]
            )
            assert _resource_arn(rejected_replica) is None
            _, invalid_replica_deleted = k8s.delete_custom_resource(
                invalid_replica_ref,
            )
            assert invalid_replica_deleted is True

            replica = load_acmpca_resource(
                "certificate_authority_replica_mode",
                additional_replacements={
                    "NAME": replica_ref.name,
                    "PRIMARY_CA_NAME": primary_ref.name,
                    "REPLICA_REGION": REPLICA_REGION,
                },
            )
            k8s.create_custom_resource(replica_ref, replica)
            replica_cr = _wait_for_cr(
                replica_ref,
                lambda resource: (
                    _resource_arn(resource) == replica_arn
                    and resource.get("status", {}).get("status") == "ACTIVE"
                    and resource.get("status", {})
                    .get("multiRegionConfiguration", {})
                    .get("multiRegionType")
                    == "REPLICA"
                    and resource.get("spec", {}).get("type") == "ROOT"
                    and "certificateAuthorityConfiguration"
                    in resource.get("spec", {})
                    and (_condition(resource, "Ready") or {}).get("status")
                    == "True"
                ),
                "replica CA did not become ACTIVE",
            )
            assert replica_cr["spec"]["primaryCARef"] == {
                "from": {"name": primary_ref.name},
            }
            assert "primaryCA" not in replica_cr["spec"]
            assert replica_cr["spec"]["type"] == "ROOT"
            assert "certificateAuthorityConfiguration" in replica_cr["spec"]
            assert replica_cr["spec"]["serviceAffiliation"] == {
                "serviceAffiliationCode": "IAM_WORKLOAD_IDENTITY",
            }
            assert "certificateSigningRequest" not in replica_cr.get("status", {})

            backend = replica_acmpca_client.describe_certificate_authority(
                CertificateAuthorityArn=replica_arn,
            )["CertificateAuthority"]
            assert backend["Status"] == "ACTIVE"
            assert backend["MultiRegionConfiguration"] == {
                "MultiRegionType": "REPLICA",
            }

            observed_tags = replica_acmpca_client.list_tags(
                CertificateAuthorityArn=replica_arn,
            )["Tags"]
            tags.assert_equal_without_ack_tags(
                {"ack-e2e-test": "certificate-authority-replica-mode"},
                observed_tags,
            )
            tags.assert_ack_system_tags(observed_tags)

            k8s.patch_custom_resource(
                replica_ref,
                {"spec": {"replicaStatus": "DISABLED"}},
            )
            _wait_for_ca_status(replica_acmpca_client, replica_arn, "DISABLED")
            _wait_for_cr(
                replica_ref,
                lambda resource: (
                    resource.get("spec", {}).get("replicaStatus") == "DISABLED"
                    and resource.get("status", {}).get("status") == "DISABLED"
                    and (_condition(resource, "ACK.ResourceSynced") or {}).get(
                        "status"
                    )
                    == "True"
                ),
                "replicaStatus did not disable the replica",
            )

            k8s.patch_custom_resource(
                replica_ref,
                {"spec": {"replicaStatus": "ACTIVE"}},
            )
            _wait_for_ca_status(replica_acmpca_client, replica_arn, "ACTIVE")
            _wait_for_cr(
                replica_ref,
                lambda resource: (
                    resource.get("spec", {}).get("replicaStatus") == "ACTIVE"
                    and resource.get("status", {}).get("status") == "ACTIVE"
                ),
                "replicaStatus did not reactivate the replica",
            )

            activation = {
                "apiVersion": f"{CRD_GROUP}/{CRD_VERSION}",
                "kind": "CertificateAuthorityActivation",
                "metadata": {
                    "name": activation_ref.name,
                    "namespace": "default",
                    "annotations": {
                        "services.k8s.aws/region": REPLICA_REGION,
                    },
                },
                "spec": {
                    "certificateAuthorityARN": replica_arn,
                    "certificate": {
                        "namespace": "default",
                        "name": f"{run_id}-deliberately-missing-secret",
                        "key": "certificate",
                    },
                    "status": "DISABLED",
                },
            }
            k8s.create_custom_resource(activation_ref, activation)
            rejected_activation = _wait_for_cr(
                activation_ref,
                lambda resource: (
                    (_condition(resource, "ACK.Terminal") or {}).get("status")
                    == "True"
                ),
                "Activation CR did not reject the replica target",
            )
            assert "use spec.replicaStatus" in (
                _condition(rejected_activation, "ACK.Terminal")["message"]
            )
            _, activation_deleted = k8s.delete_custom_resource(activation_ref)
            assert activation_deleted is True

            replica_uid = k8s.get_resource(replica_ref)["metadata"]["uid"]
            _disable_ca(replica_acmpca_client, replica_arn)
            replica_acmpca_client.delete_certificate_authority(
                CertificateAuthorityArn=replica_arn,
            )
            _wait_for_ca_status(replica_acmpca_client, replica_arn, "DELETED")
            _wait_for_ca_status(replica_acmpca_client, replica_arn, "ACTIVE")
            recreated = _wait_for_cr(
                replica_ref,
                lambda resource: (
                    resource.get("status", {}).get("status") == "ACTIVE"
                    and (_condition(resource, "ACK.ResourceSynced") or {}).get(
                        "status"
                    )
                    == "True"
                ),
                "controller did not recreate the deleted replica",
            )
            assert recreated["metadata"]["uid"] == replica_uid
            assert _resource_arn(recreated) == replica_arn

            k8s.patch_custom_resource(
                replica_ref,
                {
                    "metadata": {
                        "annotations": {
                            "services.k8s.aws/deletion-policy": "retain",
                        },
                    },
                },
            )
            _, replica_cr_deleted = k8s.delete_custom_resource(replica_ref)
            assert replica_cr_deleted is True
            assert replica_acmpca_client.describe_certificate_authority(
                CertificateAuthorityArn=replica_arn,
            )["CertificateAuthority"]["Status"] == "ACTIVE"

            conflicting = load_acmpca_resource(
                "certificate_authority_replica_mode",
                additional_replacements={
                    "NAME": conflict_ref.name,
                    "PRIMARY_CA_NAME": primary_ref.name,
                    "REPLICA_REGION": REPLICA_REGION,
                },
            )
            k8s.create_custom_resource(conflict_ref, conflicting)
            conflict = _wait_for_cr(
                conflict_ref,
                lambda resource: (
                    (_condition(resource, "ACK.Recoverable") or {}).get("status")
                    == "True"
                ),
                "existing replica did not report a recoverable conflict",
            )
            assert "ConflictException" in (
                _condition(conflict, "ACK.Recoverable")["message"]
            )
            assert _resource_arn(conflict) is None
            _, conflict_deleted = k8s.delete_custom_resource(conflict_ref)
            assert conflict_deleted is True
            assert replica_acmpca_client.describe_certificate_authority(
                CertificateAuthorityArn=replica_arn,
            )["CertificateAuthority"]["Status"] == "ACTIVE"

            adoption = {
                "apiVersion": f"{CRD_GROUP}/{CRD_VERSION}",
                "kind": "CertificateAuthority",
                "metadata": {
                    "name": adoption_ref.name,
                    "namespace": "default",
                    "annotations": {
                        "services.k8s.aws/region": REPLICA_REGION,
                        "services.k8s.aws/deletion-policy": "delete",
                        "services.k8s.aws/adoption-policy": "adopt",
                        "services.k8s.aws/adoption-fields": (
                            f'{{"arn":"{replica_arn}"}}'
                        ),
                    },
                },
                "spec": {},
            }
            k8s.create_custom_resource(adoption_ref, adoption)
            adopted_replica = _wait_for_cr(
                adoption_ref,
                lambda resource: (
                    resource.get("metadata", {})
                    .get("annotations", {})
                    .get("services.k8s.aws/adopted")
                    == "true"
                    and resource.get("status", {}).get("status") == "ACTIVE"
                    and "replicaStatus" not in resource.get("spec", {})
                    and resource.get("status", {})
                    .get("multiRegionConfiguration", {})
                    .get("multiRegionType")
                    == "REPLICA"
                ),
                "replica adoption did not preserve unmanaged status",
            )
            assert _resource_arn(adopted_replica) == replica_arn

            k8s.patch_custom_resource(
                adoption_ref,
                {"spec": {"replicaStatus": "ACTIVE"}},
            )
            _wait_for_cr(
                adoption_ref,
                lambda resource: (
                    resource.get("spec", {}).get("replicaStatus") == "ACTIVE"
                    and resource.get("status", {}).get("status") == "ACTIVE"
                ),
                "adopted replica did not begin managing ACTIVE status",
            )

            _disable_ca(replica_acmpca_client, replica_arn)
            _, deleted = k8s.delete_custom_resource(adoption_ref)
            assert deleted is False
            _wait_for_ca_status(replica_acmpca_client, replica_arn, "ACTIVE")
            assert k8s.get_resource_exists(adoption_ref)

            k8s.patch_custom_resource(
                adoption_ref,
                {"spec": {"replicaStatus": "DISABLED"}},
            )
            for _ in range(36):
                if not k8s.get_resource_exists(adoption_ref):
                    break
                time.sleep(5)
            else:
                pytest.fail(
                    "adopted replica was not deleted after replicaStatus was disabled"
                )
            _wait_for_ca_status(replica_acmpca_client, replica_arn, "DELETED")

            k8s.patch_custom_resource(
                primary_ref,
                {"spec": {"replicaStatus": "ACTIVE"}},
            )
            rejected_primary_status = _wait_for_cr(
                primary_ref,
                lambda resource: (
                    (_condition(resource, "ACK.Terminal") or {}).get("status")
                    == "True"
                ),
                "primary CA did not reject replicaStatus",
            )
            assert "only be set for a replica" in (
                _condition(rejected_primary_status, "ACK.Terminal")["message"]
            )
            k8s.patch_custom_resource(
                primary_ref,
                {"spec": {"replicaStatus": None}},
            )
            _wait_for_cr(
                primary_ref,
                lambda resource: (
                    (_condition(resource, "ACK.Terminal") or {}).get("status")
                    != "True"
                ),
                "primary CA terminal condition did not clear",
            )
        finally:
            if k8s.get_resource_exists(invalid_replica_ref):
                k8s.patch_custom_resource(
                    invalid_replica_ref,
                    {
                        "metadata": {
                            "annotations": {
                                "services.k8s.aws/deletion-policy": "retain",
                            },
                        },
                    },
                )
                k8s.delete_custom_resource(invalid_replica_ref)

            if k8s.get_resource_exists(activation_ref):
                k8s.patch_custom_resource(
                    activation_ref,
                    {
                        "metadata": {
                            "annotations": {
                                "services.k8s.aws/deletion-policy": "retain",
                            },
                        },
                    },
                )
                k8s.delete_custom_resource(activation_ref)

            if k8s.get_resource_exists(conflict_ref):
                k8s.patch_custom_resource(
                    conflict_ref,
                    {
                        "metadata": {
                            "annotations": {
                                "services.k8s.aws/deletion-policy": "retain",
                            },
                        },
                    },
                )
                k8s.delete_custom_resource(conflict_ref)

            if k8s.get_resource_exists(adoption_ref):
                k8s.patch_custom_resource(
                    adoption_ref,
                    {
                        "metadata": {
                            "annotations": {
                                "services.k8s.aws/deletion-policy": "retain",
                            },
                        },
                    },
                )
                k8s.delete_custom_resource(adoption_ref)

            if replica_arn is not None:
                _delete_backend_ca(replica_acmpca_client, replica_arn)
            if k8s.get_resource_exists(replica_ref):
                k8s.patch_custom_resource(
                    replica_ref,
                    {
                        "metadata": {
                            "annotations": {
                                "services.k8s.aws/deletion-policy": "retain",
                            },
                        },
                    },
                )
                k8s.delete_custom_resource(replica_ref)

            if primary_arn is not None:
                _disable_ca(service_affiliated_acmpca_client, primary_arn)
            if k8s.get_resource_exists(primary_ref):
                k8s.delete_custom_resource(primary_ref)
            elif primary_arn is not None:
                _delete_backend_ca(service_affiliated_acmpca_client, primary_arn)
