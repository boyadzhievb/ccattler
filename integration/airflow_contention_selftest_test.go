// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import "testing"

// airflowContentionSelfTestPath is the contention check's measurement self-test, relative to the project root.
const airflowContentionSelfTestPath = "test/e2e/airflow_startup_contention_selftest.sh"

// TestE2EAirflowContentionBootMeasurementReadsTheLog runs the self-test of the
// contention check's boot-time measurement (M336): 38 s from the sample log
// lines, a missing line or a negative result fails, 61 s is over the limit.
func TestE2EAirflowContentionBootMeasurementReadsTheLog(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, airflowContentionSelfTestPath)
}

// volumeRecreationSelfTestPath is the volume-recreation check's decision self-test, relative to the project root.
const volumeRecreationSelfTestPath = "test/e2e/volume_recreation_checks_selftest.sh"

// TestE2EVolumeRecreationDecisionLogic runs the self-test of the M316 volume
// check's decisions for a stateful redis (M336 task 3.5): same ID with a new
// runtime identity passes; an unchanged identity, another ID, or a missing
// mount, record or marker fails.
func TestE2EVolumeRecreationDecisionLogic(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, volumeRecreationSelfTestPath)
}

// airflowDagLoadSelfTestPath is the DAG-load check's judgement self-test, relative to the project root.
const airflowDagLoadSelfTestPath = "test/e2e/airflow_dag_load_selftest.sh"

// TestE2EAirflowDagLoadJudgementReadsTheEvidence runs the self-test of the DAG-load
// check's judgement (M341): a clean load passes; an OOM kill with every run
// successful, a failed run, a load below the declared concurrency and a cleanup
// left over each fail, cleanup first.
func TestE2EAirflowDagLoadJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, airflowDagLoadSelfTestPath)
}

// exclusiveVolumeSelfTestPath is the self-test of the exclusive-volume checks' judgements, relative to the project root.
const exclusiveVolumeSelfTestPath = "test/e2e/exclusive_volume_checks_selftest.sh"

// TestE2EExclusiveVolumeJudgementReadsTheEvidence runs the self-test of the M358 checks: an overlap on one or two
// machines, incomplete records, a missing control overlap and an unclean database shutdown each fail.
func TestE2EExclusiveVolumeJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, exclusiveVolumeSelfTestPath, "python3")
}

// containerNetworkSelfTestPath is the self-test of the container-network check's judgements (M360).
const containerNetworkSelfTestPath = "test/e2e/container_network_checks_selftest.sh"

// TestE2EContainerNetworkJudgementReadsTheEvidence runs the self-test of the M360 check: a leftover namespace,
// a second address and an empty reading each fail.
func TestE2EContainerNetworkJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, containerNetworkSelfTestPath)
}

// TestE2ENodeStateJudgementReadsTheEvidence runs the self-test of the disabled-node deploy check (M370).
func TestE2ENodeStateJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, "test/e2e/node_state_checks_selftest.sh")
}

// TestE2ENetworkStartJudgementReadsTheEvidence runs the self-test of the network start deploy check (M372).
func TestE2ENetworkStartJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, "test/e2e/network_start_checks_selftest.sh")
}

// TestE2EExtraAddressJudgementReadsTheEvidence runs the self-test of the extra node address check (M375).
func TestE2EExtraAddressJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, "test/e2e/extra_address_checks_selftest.sh")
}

// TestE2EAgentRestartTrafficJudgementReadsTheEvidence runs the self-test of the agent restart check (M379).
func TestE2EAgentRestartTrafficJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, "test/e2e/agent_restart_traffic_checks_selftest.sh")
}

// TestE2EEgressAfterFlushJudgementReadsTheEvidence runs the self-test of the egress check (M376).
func TestE2EEgressAfterFlushJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, "test/e2e/egress_after_flush_checks_selftest.sh")
}

// TestE2ELongStopJudgementReadsTheEvidence runs the self-test of the long stop check (M381).
func TestE2ELongStopJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, "test/e2e/long_stop_checks_selftest.sh")
}

// TestE2EServiceReachesItselfJudgementReadsTheEvidence runs the self-test of the own service address check (M384).
func TestE2EServiceReachesItselfJudgementReadsTheEvidence(testContext *testing.T) {
	testContext.Parallel()
	runShellSelfTest(testContext, "test/e2e/service_reaches_itself_checks_selftest.sh")
}
