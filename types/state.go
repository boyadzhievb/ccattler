// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

// InstanceState represents the lifecycle state of a container instance.
// Instances transition through these states as they are created, scheduled,
// started, and eventually stopped or replaced on failure.
type InstanceState string

// Instance lifecycle states.
const (
	// InstancePending means the instance has been created but is not yet running.
	// It is waiting to be scheduled onto a node and started by the node agent.
	InstancePending InstanceState = "pending"

	// InstanceStarting means the runtime accepted the start operation but the
	// workload has not yet been confirmed running by runtime observation. This
	// state prevents treating a successful Start() call as proof of liveness.
	InstanceStarting InstanceState = "starting"

	// InstanceRunning means the instance is actively running on a node.
	// The node agent has confirmed via runtime observation (Status/List) that
	// the container or process is alive.
	InstanceRunning InstanceState = "running"

	// InstancePulling means the agent is downloading the container image for
	// this instance. Not a failure — the failure controller ignores it.
	InstancePulling InstanceState = "pulling"

	// InstanceImagePullBackoff means an image pull failed and the agent is
	// waiting before retrying. Shows the error reason and next retry time
	// via the pull-status/{instanceID} fact.
	InstanceImagePullBackoff InstanceState = "image-pull-backoff"

	// InstanceWaitingForSecrets means the instance needs secrets that have not
	// been delivered yet (Flow 27). Not a failure: no replacement, no crash-loop
	// count. The reason is in observed/instance/{id}/secret-wait.
	InstanceWaitingForSecrets InstanceState = "waiting-for-secrets"

	// InstanceCrashLoopBackoff means the container exited and the agent is waiting
	// before restarting it in place (M233). Not a failure: the failure controller
	// does not replace it. The status reason names the exit and the wait.
	InstanceCrashLoopBackoff InstanceState = "crash-loop-backoff"

	// InstanceFailed means the instance encountered an error and is no longer
	// running. The failure controller will create a replacement instance.
	InstanceFailed InstanceState = "failed"

	// InstanceStopped means the instance was intentionally stopped, typically
	// during a scale-down or service removal. Stopped instances are not replaced.
	InstanceStopped InstanceState = "stopped"
)

// AllInstanceStates lists every instance lifecycle state, in lifecycle order.
// Code that reports a value per state (metrics) iterates it so a new state is
// never missed.
func AllInstanceStates() []InstanceState {
	return []InstanceState{
		InstancePending, InstanceStarting, InstanceRunning, InstancePulling,
		InstanceImagePullBackoff, InstanceWaitingForSecrets, InstanceCrashLoopBackoff,
		InstanceFailed, InstanceStopped,
	}
}

// NodeState represents the availability state of a cluster node.
// The node agent maintains a lease; if the lease expires, the control plane
// marks the node as unreachable.
type NodeState string

// Node availability states.
const (
	// NodeAlive means the node is healthy, maintaining its lease, and ready
	// to accept new instance placements.
	NodeAlive NodeState = "alive"

	// NodeUnreachable means the node's lease has expired or communication
	// has been lost. Instances on unreachable nodes are candidates for
	// rescheduling to healthy nodes.
	NodeUnreachable NodeState = "unreachable"

	// NodeDraining means the node is being taken offline gracefully.
	// Existing instances are being migrated away and no new placements
	// will be scheduled here.
	NodeDraining NodeState = "draining"

	// NodeDisabled means the node is alive but excluded from new placements.
	// Existing workloads remain running. Used for maintenance windows.
	NodeDisabled NodeState = "disabled"
)

// NodeAdministrativeState is what the administrator decided about a node,
// apart from what the node reports (NodeState). A missing fact means available.
type NodeAdministrativeState string

// Administrative states. A value unknown to this version also takes the node
// out of use (M370 D1).
const (
	// NodeAdministrativeDisabled keeps what runs on the node and adds nothing.
	NodeAdministrativeDisabled NodeAdministrativeState = "disabled"

	// NodeAdministrativeDraining evicts what runs on the node and adds nothing.
	NodeAdministrativeDraining NodeAdministrativeState = "draining"
)

// RouteTLSMode describes how a gate obtains its TLS certificate.
type RouteTLSMode string

// Gate TLS termination modes.
const (
	// RouteTLSModeAuto means the RouteTLSController issues and renews the
	// certificate from the cluster CA for the gate's host.
	RouteTLSModeAuto RouteTLSMode = "auto"

	// RouteTLSModeManual means the user supplies cert and key PEM files,
	// read at compile time into desired facts.
	RouteTLSModeManual RouteTLSMode = "manual"
)

// HealthStatus represents the result of a health check probe against
// an instance. Health checks can be HTTP, TCP, or exec-based.
type HealthStatus string

// VolumeState represents the lifecycle state of a persistent volume.
// Volumes transition between available (unattached) and attached (bound
// to a node and mounted into an instance).
type VolumeState string

// Volume lifecycle states.
const (
	// VolumeAvailable means the volume exists and is not attached to any node.
	// It is ready to be attached by an agent when an instance needs it.
	VolumeAvailable VolumeState = "available"

	// VolumeAttached means the volume is currently bound to a node and
	// mounted into an instance. Only one node can hold a ReadWriteOnce
	// volume at a time.
	VolumeAttached VolumeState = "attached"

	// VolumeMigrating means the volume is being moved from an unreachable node
	// to a new node. The storage controller sets this state before force-detach
	// and clears it when the volume is successfully reattached elsewhere.
	VolumeMigrating VolumeState = "migrating"

	// VolumeDetaching means the agent of the volume's node is releasing the
	// volume: its provider detach is not finished, so no other node may attach
	// it (M326 design decision 1). The record keeps node and instance.
	VolumeDetaching VolumeState = "detaching"
)

// VolumeLocality says where a volume's data lives: on one node, or reachable
// from every node over the network. Stored at observed/volume/{name}/locality
// (M320); a missing fact counts as node-local.
type VolumeLocality string

// Volume localities.
const (
	// VolumeLocalityNode means the data lives on one node's disk (local-path).
	VolumeLocalityNode VolumeLocality = "node"

	// VolumeLocalityNetwork means the data is reachable from any node (NFS, simulator).
	VolumeLocalityNetwork VolumeLocality = "network"
)

// VolumeAccessMode says whether a volume may be attached to one node or to
// several nodes at once. Stored at observed/volume/{name}/access; a missing
// fact means exclusive.
type VolumeAccessMode string

// Volume access modes.
const (
	// VolumeAccessExclusive means one node at a time (ReadWriteOnce), tracked
	// by the single node/instance/mount_path facts.
	VolumeAccessExclusive VolumeAccessMode = "exclusive"

	// VolumeAccessShared means many nodes at once (ReadWriteMany), tracked by
	// per-instance attachment facts (Flow 14).
	VolumeAccessShared VolumeAccessMode = "shared"
)

// ReplicaState represents the synchronization state of a replicated volume.
type ReplicaState string

// Replication sync states.
const (
	// ReplicaSynced means all replicas are synchronized and up-to-date.
	ReplicaSynced ReplicaState = "synced"

	// ReplicaSyncing means replicas are being synchronized to match the primary.
	ReplicaSyncing ReplicaState = "syncing"

	// ReplicaDegraded means one or more replicas are out of sync or unavailable.
	ReplicaDegraded ReplicaState = "degraded"
)

// InitStepState represents the execution state of a single initialization step.
type InitStepState string

// Init step execution states.
const (
	// InitStepPending means the step has not started yet.
	InitStepPending InitStepState = "pending"

	// InitStepRunning means the step is currently executing.
	InitStepRunning InitStepState = "running"

	// InitStepSucceeded means the step completed successfully.
	InitStepSucceeded InitStepState = "succeeded"

	// InitStepFailed means the step failed to complete.
	InitStepFailed InitStepState = "failed"
)

// InitPhase represents the overall initialization phase of an instance.
type InitPhase string

// Instance initialization phases.
const (
	// InitPhasePending means initialization has not started yet.
	InitPhasePending InitPhase = "pending"

	// InitPhaseRunning means at least one init step is in progress.
	InitPhaseRunning InitPhase = "running"

	// InitPhaseComplete means all init steps completed successfully.
	InitPhaseComplete InitPhase = "complete"

	// InitPhaseFailed means an init step failed and initialization cannot proceed.
	InitPhaseFailed InitPhase = "failed"
)

// Health check result values.
const (
	// HealthHealthy means the instance passed its most recent health check.
	HealthHealthy HealthStatus = "healthy"

	// HealthUnhealthy means the instance failed its most recent health check.
	// Repeated failures may trigger replacement by the failure controller.
	HealthUnhealthy HealthStatus = "unhealthy"

	// HealthUnknown means no health check result is available yet, either
	// because the instance just started or no health probe is configured.
	HealthUnknown HealthStatus = "unknown"
)

// StartupProbeState represents the result of a startup probe sequence.
type StartupProbeState string

// Startup probe states.
const (
	// StartupProbePending means the startup probe has not yet succeeded.
	StartupProbePending StartupProbeState = "pending"

	// StartupProbeSucceeded means the startup probe passed its success threshold.
	StartupProbeSucceeded StartupProbeState = "succeeded"

	// StartupProbeFailed means the startup probe exceeded its failure threshold.
	StartupProbeFailed StartupProbeState = "failed"
)

// LivenessProbeState represents the result of the most recent liveness evaluation.
type LivenessProbeState string

// Liveness probe states.
const (
	// LivenessProbeHealthy means the liveness probe is passing.
	LivenessProbeHealthy LivenessProbeState = "healthy"

	// LivenessProbeUnhealthy means the liveness probe has exceeded its failure threshold.
	LivenessProbeUnhealthy LivenessProbeState = "unhealthy"

	// LivenessProbeUnknown means no liveness result is available yet.
	LivenessProbeUnknown LivenessProbeState = "unknown"
)

// ReadinessProbeState represents whether an instance should receive traffic.
type ReadinessProbeState string

// Readiness probe states.
const (
	// ReadinessProbeReady means the readiness probe is passing and the instance
	// should be included in endpoint sets.
	ReadinessProbeReady ReadinessProbeState = "ready"

	// ReadinessProbeNotReady means the readiness probe is failing and the instance
	// should be excluded from endpoints but NOT restarted.
	ReadinessProbeNotReady ReadinessProbeState = "not-ready"

	// ReadinessProbeUnknown means no readiness result is available yet.
	ReadinessProbeUnknown ReadinessProbeState = "unknown"
)

// ProbeType identifies the kind of health probe configured for a service.
// Each probe type has different semantics: startup gates readiness/liveness,
// liveness triggers restarts, readiness controls endpoint membership.
type ProbeType string

// Probe type identifiers used in store key paths and probe configuration.
const (
	// ProbeStartup is evaluated once after instance creation. It must pass
	// before liveness and readiness probes begin.
	ProbeStartup ProbeType = "startup"

	// ProbeLiveness is evaluated periodically after startup succeeds. Repeated
	// failures trigger an instance restart by the failure controller.
	ProbeLiveness ProbeType = "liveness"

	// ProbeReadiness is evaluated periodically after startup succeeds. Failures
	// remove the instance from endpoint sets without restarting it.
	ProbeReadiness ProbeType = "readiness"
)

// AllProbeTypes lists every probe type for iteration in probe scheduling and
// cleanup loops.
var AllProbeTypes = []ProbeType{ProbeStartup, ProbeLiveness, ProbeReadiness}

// InitProgress is the JSON-serializable init step progress published to the
// store so CLI and API can show convergence status without parsing agent logs.
type InitProgress struct {
	Step       int    `json:"step"`
	TotalSteps int    `json:"total_steps"`
	Attempt    int    `json:"attempt"`
	MaxRetries int    `json:"max_retries"`
	StepLabel  string `json:"step_label"`
	LastError  string `json:"last_error,omitempty"`
}

// ProbeProgress is the JSON-serializable probe progress published to the store
// so CLI and API can show convergence status without parsing agent logs.
type ProbeProgress struct {
	StartupFailures    int    `json:"startup_failures,omitempty"`
	StartupThreshold   int    `json:"startup_threshold,omitempty"`
	StartupError       string `json:"startup_error,omitempty"`
	LivenessFailures   int    `json:"liveness_failures,omitempty"`
	LivenessThreshold  int    `json:"liveness_threshold,omitempty"`
	LivenessError      string `json:"liveness_error,omitempty"`
	ReadinessFailures  int    `json:"readiness_failures,omitempty"`
	ReadinessThreshold int    `json:"readiness_threshold,omitempty"`
	ReadinessError     string `json:"readiness_error,omitempty"`
}

// CapacityRequestState represents the lifecycle of a durable capacity request
// managed by the ClusterAutoscaleController.
type CapacityRequestState string

const (
	// CapacityRequestPending means the request has been committed to the store
	// but the infrastructure provider has not yet been called.
	CapacityRequestPending CapacityRequestState = "pending"

	// CapacityRequestLaunching means the provider accepted the request and a
	// node is being provisioned. Waiting for the node to appear in observed state.
	CapacityRequestLaunching CapacityRequestState = "launching"

	// CapacityRequestReady means the provisioned node is alive and registered.
	CapacityRequestReady CapacityRequestState = "ready"

	// CapacityRequestFailed means the provider call failed. The request remains
	// for the autoscaler to evaluate for retry or cleanup.
	CapacityRequestFailed CapacityRequestState = "failed"

	// CapacityRequestRemoving means a scale-down removal request has been
	// committed and the provider call is pending.
	CapacityRequestRemoving CapacityRequestState = "removing"
)

// UnplacedReason describes why the scheduler could not place an instance.
type UnplacedReason string

const (
	// UnplacedInsufficientCapacity means candidate nodes exist but none has
	// enough CPU or memory to fit the instance.
	UnplacedInsufficientCapacity UnplacedReason = "insufficient_capacity"

	// UnplacedUnsatisfiableConstraint means no alive node matches the
	// instance's placement constraints (architecture, labels, restrict/accept).
	UnplacedUnsatisfiableConstraint UnplacedReason = "unsatisfiable_constraint"

	// UnplacedNoNodes means there are no alive nodes in the cluster at all.
	UnplacedNoNodes UnplacedReason = "no_nodes"

	// UnplacedVolumeHomeNodeUnavailable means the service mounts a node-local
	// volume whose home node is not alive or cannot host the instance (Flow 26).
	UnplacedVolumeHomeNodeUnavailable UnplacedReason = "volume_home_node_unavailable"

	// UnplacedInvalidResourceRequest means the service's stored CPU or memory
	// request cannot be parsed, so its size is unknown and it is not placed
	// (M243 D5). Cluster scaling does not count it as demand for a node.
	UnplacedInvalidResourceRequest UnplacedReason = "invalid_resource_request"

	// UnplacedInitialPlacementGracePeriod means the scheduler holds the first
	// placement of a cluster so agents can register (M330 D1). It is not a
	// capacity shortage: cluster scaling does not count it as demand.
	UnplacedInitialPlacementGracePeriod UnplacedReason = "initial_placement_grace_period"
)

// RolloutState is the state of a service's image rollout, stored in
// derived/service/{name}/rollout/state by the rollout controller (M241 D5).
type RolloutState string

// Rollout states.
const (
	// RolloutRolling means instances are being moved to a new image.
	RolloutRolling RolloutState = "rolling"

	// RolloutComplete means every instance runs the image the rollout moved to.
	RolloutComplete RolloutState = "complete"

	// RolloutRollback means the rollout failed and instances are moved back to
	// the previous image.
	RolloutRollback RolloutState = "rollback"

	// RolloutRolledBack means a rollback finished: every instance runs the
	// previous image again. The rollback reason stays until the next rollout.
	RolloutRolledBack RolloutState = "rolled-back"

	// RolloutStalled means a rollback made no progress within the progress
	// deadline. It keeps retrying and clears once it progresses.
	RolloutStalled RolloutState = "stalled"
)
