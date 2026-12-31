// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"io"
	"time"
)

// isValidEnvVarName checks whether name is a valid POSIX environment variable
// name: non-empty, starts with a letter or underscore, and contains only
// alphanumeric characters and underscores.
func isValidEnvVarName(name string) bool {
	if len(name) == 0 {
		return false
	}
	for index, character := range name {
		if index == 0 && character >= '0' && character <= '9' {
			return false
		}
		if (character < 'a' || character > 'z') && (character < 'A' || character > 'Z') && (character < '0' || character > '9') && character != '_' {
			return false
		}
	}
	return true
}

// Spec describes a workload to run. It carries all the information a runtime
// backend needs to start a process or container: the command/image, environment
// variables, and resource hints.
type Spec struct {
	ID           string            // ID is the unique identifier for this workload.
	ServiceName  string            // ServiceName is the name of the service this workload belongs to. Used by ContainerRuntime as a Docker network alias for DNS-based service discovery.
	Image        string            // Image is the OCI image reference for container runtimes, or the shell command for ProcessRuntime (e.g. "python3 -m http.server 8080").
	Command      []string          // Command overrides the container CMD. Empty means use the image default.
	Env          map[string]string // Env holds environment variables to inject into the workload.
	ConfigFiles  map[string]string // ConfigFiles maps container-absolute paths to file content. The runtime materializes and bind-mounts them.
	SecretMounts map[string]string // SecretMounts maps container-absolute paths to host files on tmpfs (Flow 27). Bind-mounted read-only, never copied.
	Ports        []int             // Ports to map from container to host (each port is mapped to a random host port).
	CPUm         int64             // CPUm is the CPU allocation in millicores (informational, not enforced by process runtime).
	MemoryB      int64             // MemoryB is the memory allocation in bytes (informational, not enforced by process runtime).
	IP           string            // IP is the cluster-network IP address allocated to this workload. Used by ContainerRuntime to assign a specific IP via --network/--ip.
	LogMaxSize   string            // LogMaxSize is the max size per log file (e.g. "10m"). Empty means unlimited (runtime default).
	LogMaxFiles  int               // LogMaxFiles is the max number of rotated log files. Zero means unlimited (runtime default).
	VolumeMounts map[string]string // VolumeMounts maps host paths to container mount paths for persistent storage bind mounts.
	startAttempt string            // startAttempt is the number of this start, set on the container by containerd (M374).
}

// unknownTaskStatusReason is the Error of a container whose runtime cannot tell its process's status.
const unknownTaskStatusReason = "the runtime reports the process status as unknown"

// Status describes the current observed state of a running or stopped workload.
type Status struct {
	ID           string // ID is the unique identifier of the workload this status describes.
	Running      bool   // Running is true if the workload is currently alive and executing.
	PID          int    // PID is the OS process ID (only meaningful for ProcessRuntime).
	ExitCode     int    // ExitCode is the exit code of the workload after it has stopped.
	Error        string // Error holds a human-readable description of any failure that occurred.
	IP           string // IP is the container's bridge IP reported by the runtime. Populated for ContainerRuntime and ContainerdRuntime; empty for ProcessRuntime and SimulatorRuntime.
	StateUnknown bool   // StateUnknown means the container exists and its process state cannot be read.
	Leftover     bool   // Leftover means an interrupted start left it: no workload of it ever exited (M374).
	// Unended means the process waits to be started or is paused: no exit, and a start does not end it (M374).
	Unended bool
}

// UnstartedRemover removes an instance's container whose process has not ended, only with proof that its
// workload never started. A runtime without it keeps such a container (M374).
type UnstartedRemover interface {
	// RemoveUnstarted removes it, or says why it is kept.
	RemoveUnstarted(ctx context.Context, instanceID string, serviceName string) error
}

// Runtime is the pluggable interface for running workloads.
// Controllers never know which backend they are using — the same reconciliation
// logic works against a simulator, OS processes, or real containers.
type Runtime interface {
	// Start ensures a workload described by spec is running. Idempotent — if the
	// workload is already running, this is a no-op.
	Start(ctx context.Context, spec Spec) error

	// Stop ensures a workload identified by id is gone. Idempotent: an unknown
	// workload returns nil. nil means the runtime itself confirms that the
	// workload and its process are gone; anything it cannot confirm is an error
	// naming the step, and the workload stays known (M358).
	Stop(ctx context.Context, id string) error

	// Status returns the current observed state of the workload identified by id.
	// Returns ErrNotFound only when the runtime confirms it has no such workload
	// (never started, or stopped); a question it cannot answer is another error.
	Status(ctx context.Context, id string) (Status, error)

	// List returns the current state of all known workloads managed by this runtime.
	List(ctx context.Context) ([]Status, error)

	// ContainerMounts reports every workload of the runtime, also one it was not
	// asked to start by this process, with its mounted host paths and whether its
	// process is gone. A failed read is an error, never an empty list (M358 D1).
	ContainerMounts(ctx context.Context) ([]ContainerMounts, error)

	// Exec runs a command inside the context of a workload. For init steps, the
	// workload may not yet be started — implementations should handle this by
	// running the command in the workload's environment. Returns nil on success
	// or an error if the command fails.
	Exec(ctx context.Context, id string, execSpec ExecSpec) error

	// ExecInit runs an initialization command in the context of the given image
	// before the main workload starts. For container runtimes, this creates a
	// temporary container from the image, runs the command, and removes it.
	// For process/simulator runtimes, this executes the command directly.
	ExecInit(ctx context.Context, image string, execSpec ExecSpec) error

	// Stats returns the current resource usage of the workload identified by id.
	// Returns ErrNotFound if the workload has never been started. Returns zero
	// values for metrics that are unavailable (e.g. stopped workloads).
	Stats(ctx context.Context, id string) (ResourceStats, error)

	// Logs returns the stdout/stderr output of a workload. The caller must
	// close the returned ReadCloser when done.
	Logs(ctx context.Context, id string, options LogsOptions) (io.ReadCloser, error)

	// Resize updates the resource allocation of a running workload in place
	// (e.g. cgroup v2 resource limits). Returns ErrResizeUnsupported if the
	// runtime does not support live resize, in which case the caller should
	// stop and restart the workload with the new resources.
	Resize(ctx context.Context, id string, cpuMillicores int64, memoryBytes int64) error
}

// GracefulStopper is an optional interface for runtimes that support
// a per-stop grace period: the image's stop signal (SIGTERM if it names none),
// the period, then SIGKILL, with Stop's confirmation. Runtimes that
// implement this are used when a service has termination_grace_period set.
type GracefulStopper interface {
	StopWithGracePeriod(ctx context.Context, instanceID string, gracePeriod time.Duration) error
}

// HostPortProvider is an optional interface for runtimes that expose
// container-to-host port mappings. Both ContainerRuntime and ContainerdRuntime
// implement this.
type HostPortProvider interface {
	HostPortsForInstance(instanceID string) map[int]int
}

// LogsOptions controls how container logs are retrieved.
type LogsOptions struct {
	Follow     bool   // Follow streams new lines as they are written.
	TailLines  string // TailLines limits the output to the last N lines.
	Since      string // Since limits the output to lines after this time.
	Timestamps bool   // Timestamps prefixes each line with its time.
	Previous   bool   // Previous reads the run before the current one of the same instance (M234).
}

// InstanceDataRemover is implemented by runtimes that keep data for an
// instance beyond its container, such as the logs of its current and previous
// run. The agent removes it when the instance leaves the node, and sweeps data
// of instances it no longer knows (left while the agent was down) (M234).
type InstanceDataRemover interface {
	RemoveInstanceData(ctx context.Context, instanceID string) error
	ListInstanceDataIDs(ctx context.Context) ([]string, error)
}

// ResourceStats describes the observed resource usage of a running workload.
// A zero value for any field indicates the metric is unavailable.
type ResourceStats struct {
	CPUMillicores    int64  // CPUMillicores is the current CPU usage in millicores (1000 = 1 core).
	MemoryBytes      int64  // MemoryBytes is the current resident memory usage in bytes.
	MemoryLimitBytes int64  // MemoryLimitBytes is the container's cgroup memory limit (0 if unlimited).
	OOMKillCount     uint64 // OOMKillCount is the cumulative number of OOM kills in this container's cgroup.
}

// ImageInfo describes a container image available on the local node.
type ImageInfo struct {
	Repository string // Repository is the image name (e.g. "nginx", "docker.io/library/nginx").
	Tag        string // Tag is the image tag (e.g. "1.27", "latest").
	ImageID    string // ImageID is the content-addressable image digest.
	SizeBytes  int64  // SizeBytes is the on-disk size of the image in bytes.
}

// ImageLister is an optional interface implemented by runtimes that can
// enumerate locally cached container images. Not all runtimes support this —
// ProcessRuntime and SimulatorRuntime do not have images.
type ImageLister interface {
	ListImages(ctx context.Context) ([]ImageInfo, error)
}

// ExecCapturer is an optional interface for runtimes that can capture the
// combined stdout and stderr output of an exec command. Every call names its
// capture policy (stop-at-limit or keep-tail); one without is refused with
// ErrExecCapturePolicyMissing and no command runs.
type ExecCapturer interface {
	ExecCapture(ctx context.Context, instanceID string, execSpec ExecSpec, policy ExecCapturePolicy) (ExecCaptureResult, error)
}

// ContainerEgressProvider is implemented by runtimes whose containers reach machines outside the cluster through
// the bridge plugin's masquerade (M376).
type ContainerEgressProvider interface {
	// ContainerEgress returns the keeper of the node's own egress rule, nil without a container network.
	ContainerEgress() *EgressKeeper
}

// ContainerNetworkCreator is an optional interface for runtimes whose container network has to exist before
// the node's tunnel address does (nerdctl refuses a subnet in which an interface has an address, M375).
type ContainerNetworkCreator interface {
	// EnsureContainerNetwork creates the network when it is missing; beforeCreate runs first, only then.
	EnsureContainerNetwork(ctx context.Context, beforeCreate func(context.Context) error) error
}

// ImagePuller is an optional interface for runtimes that can pull container
// images from a registry. Not all runtimes support this — ProcessRuntime
// and SimulatorRuntime do not pull real images.
type ImagePuller interface {
	PullImage(ctx context.Context, imageReference string, credentials string) error
	IsImageCached(ctx context.Context, imageReference string) bool
}

// execProcessArgs returns the argv for an exec: Args as given when set,
// otherwise Command wrapped in "sh -c" (probes, hooks and init commands).
func execProcessArgs(execSpec ExecSpec) []string {
	if len(execSpec.Args) > 0 {
		return execSpec.Args
	}
	return []string{"sh", "-c", execSpec.Command}
}

// ExecSpec describes a command to execute inside or alongside a workload.
type ExecSpec struct {
	Command      string            // Command is the shell command to execute (via sh -c) when Args is empty.
	Args         []string          // Args, when set, is executed as given without a shell (debug exec); Command is ignored.
	Env          map[string]string // Env holds environment variables to inject into the exec context (used by init containers for secret API access).
	ConfigFiles  map[string]string // ConfigFiles maps container-absolute paths to file content. Init containers get the same secret/connection mounts as the main container.
	SecretMounts map[string]string // SecretMounts maps container-absolute paths to host files on tmpfs; same secret mounts as the main container, read-only.
}

// OwnerScoped is implemented by runtimes that act only on the containers of one owner, also across restarts
// of the agent (M358).
type OwnerScoped interface {
	// ClaimOwner sets the owner ID; ErrContainerOwnerHeld while another process holds it.
	ClaimOwner(ownerID string) error
}

// ExclusiveVolumeAware is implemented by runtimes that verify, after an interrupted start, that an exclusive
// volume is mounted nowhere (M374); only the agent knows which directories those are.
type ExclusiveVolumeAware interface {
	// SetExclusivePathFilter names the directories of exclusive volumes.
	SetExclusivePathFilter(filter ExclusivePathFilter)
}
