// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	cgroupstats "github.com/containerd/cgroups/v3/cgroup2/stats"
	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/remotes/docker"
	dockerconfig "github.com/containerd/containerd/v2/core/remotes/docker/config"
	"github.com/containerd/containerd/v2/pkg/cio"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/containerd/v2/pkg/oci"
	"github.com/containerd/errdefs"
	gocni "github.com/containerd/go-cni"
	"github.com/containerd/typeurl/v2"
	specs "github.com/opencontainers/runtime-spec/specs-go"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/types"
)

// containerdNamespace is the containerd namespace used for all CCattler workloads.
const containerdNamespace = "ccattler"

// defaultContainerdSocketPath is the default path to the containerd UNIX socket.
const defaultContainerdSocketPath = "/run/containerd/containerd.sock"

// containerLabelInstanceID is the containerd label key for the CCattler instance ID.
const containerLabelInstanceID = "ccattler.instance.id"

// containerLabelServiceName is the containerd label key for the CCattler service name.
const containerLabelServiceName = "ccattler.service.name"

// containerLabelLogPath is the containerd label key for the container's json-file log path.
const containerLabelLogPath = "ccattler.log.path"

// ContainerdLogBaseDir is the base directory for CCattler container log files.
const ContainerdLogBaseDir = "/var/lib/ccattler/logs"

// cniPluginDirectories are searched in order for CNI plugin binaries: the
// upstream tarball location first, then where distribution packages install
// them (EL9 containernetworking-plugins: /usr/libexec/cni).
var cniPluginDirectories = []string{"/opt/cni/bin", "/usr/libexec/cni", "/usr/lib/cni"}

// cniBridgeName is the Linux bridge device created by the CNI bridge plugin.
const cniBridgeName = "cca0"

// cniConfVersion is the CNI specification version used in generated conflists.
const cniConfVersion = "1.0.0"

// netnsBaseDirectory is the directory for named network namespaces.
const netnsBaseDirectory = "/var/run/netns"

// ErrNotImplemented is returned by stub methods that have not yet been
// migrated from the nerdctl-based ContainerRuntime.
var ErrNotImplemented = errors.New("not implemented in containerd runtime")

// containerNetworkState tracks the CNI-assigned network state for a container.
type containerNetworkState struct {
	netnsPath string // netnsPath is the path to the named network namespace.
	ipAddress string // ipAddress is the CNI-assigned IP address.
}

// ContainerdRuntime runs workloads as OCI containers via the containerd gRPC
// API, bypassing the nerdctl CLI entirely. It implements the same Runtime
// interface as ContainerRuntime but communicates with containerd directly.
type ContainerdRuntime struct {
	mutex              sync.Mutex                        // mutex guards concurrent access to state maps.
	client             *containerd.Client                // client is the containerd gRPC client.
	unreadableWarnings unreadableWarnings                // unreadableWarnings remembers the unreadable containers already logged.
	trackedContainers  map[string]string                 // trackedContainers maps instance IDs to their containerd container name.
	instanceHostPorts  map[string]map[int]int            // instanceHostPorts maps workload IDs to containerPort→hostPort mappings.
	containerCNIStates map[string]*containerNetworkState // containerCNIStates tracks per-container CNI network state.
	networkName        string                            // networkName is the CNI network for container IP assignment.
	networkCIDR        string                            // networkCIDR is the subnet CIDR for the container network.
	dnsAddress         string                            // dnsAddress is the DNS server address for containers.
	dnsSearchDomain    string                            // dnsSearchDomain is the search domain for containers.
	cniNetwork         gocni.CNI                         // cniNetwork is the lazily-initialized go-cni instance.
	containerStore     containerdContainerStore          // containerStore is the client as stop, status and mount reports see it.
	killWaitTimeout    time.Duration                     // killWaitTimeout bounds the wait for a killed process.
	callTimeout        time.Duration                     // callTimeout bounds one containerd call.
}

// NewContainerdRuntime creates a ContainerdRuntime connected to the containerd
// socket at the given path. Pass an empty string to use the default socket path.
func NewContainerdRuntime(socketPath string) (*ContainerdRuntime, error) {
	if socketPath == "" {
		socketPath = defaultContainerdSocketPath
	}

	containerdClient, connectError := containerd.New(socketPath)
	if connectError != nil {
		return nil, fmt.Errorf("connect to containerd at %s: %w", socketPath, connectError)
	}

	return &ContainerdRuntime{
		client:             containerdClient,
		containerStore:     containerdClient,
		killWaitTimeout:    containerdKillWaitTimeout,
		callTimeout:        containerdCallTimeout,
		trackedContainers:  make(map[string]string),
		instanceHostPorts:  make(map[string]map[int]int),
		containerCNIStates: make(map[string]*containerNetworkState),
		dnsSearchDomain:    defaultDNSSearchDomain,
	}, nil
}

// containerdContext returns a context with the CCattler namespace set.
func (containerdRuntime *ContainerdRuntime) containerdContext(parent context.Context) context.Context {
	return namespaces.WithNamespace(parent, containerdNamespace)
}

// SetNetwork configures the CNI network name and subnet for container IP
// assignment. Must be called before Start.
func (containerdRuntime *ContainerdRuntime) SetNetwork(networkName string, subnetCIDR string) {
	containerdRuntime.networkName = networkName
	containerdRuntime.networkCIDR = subnetCIDR
}

// SetDNS configures the DNS server address injected into containers.
func (containerdRuntime *ContainerdRuntime) SetDNS(dnsAddress string) {
	containerdRuntime.dnsAddress = dnsAddress
}

// Close disconnects from the containerd socket.
func (containerdRuntime *ContainerdRuntime) Close() error {
	return containerdRuntime.client.Close()
}

// --- Runtime interface: Phase B (read-only) ---

// Status returns the current state of the instance's container. ErrNotFound only when containerd confirms
// there is none; an unanswered question is an error (M358).
func (containerdRuntime *ContainerdRuntime) Status(ctx context.Context, id string) (Status, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containers, lookupError := containerdRuntime.findInstanceContainers(namespacedCtx, id)
	if lookupError != nil {
		return Status{}, lookupError
	}
	if len(containers) == 0 {
		return Status{}, ErrNotFound
	}
	state, stateError := askContainerd(namespacedCtx, containerdRuntime.callTimeout,
		func(callContext context.Context) (containerdTaskState, error) {
			return readContainerTask(callContext, containers[0])
		})
	if stateError != nil {
		return Status{}, fmt.Errorf("status of %s: %w", id, stateError)
	}
	return containerdRuntime.statusOf(id, state), nil
}

// statusOf turns a task state into the instance's status, with its CNI address.
func (containerdRuntime *ContainerdRuntime) statusOf(instanceID string, state containerdTaskState) Status {
	status := Status{ID: instanceID}
	if state.task != nil {
		status.Running = state.status.Status == containerd.Running
		status.PID = int(state.task.Pid())
		status.ExitCode = int(state.status.ExitStatus)
		if state.status.Status == containerd.Unknown {
			status.StateUnknown, status.Error = true, unknownTaskStatusReason
		}
	}
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()
	if cniState, hasCNI := containerdRuntime.containerCNIStates[instanceID]; hasCNI {
		status.IP = cniState.ipAddress
	}
	return status
}

// List returns the status of all containers managed by CCattler in the containerd namespace. A container
// whose process cannot be queried stays listed with the error; one whose labels cannot be read fails the list.
func (containerdRuntime *ContainerdRuntime) List(ctx context.Context) ([]Status, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)

	containers, listError := containerdRuntime.listContainers(namespacedCtx,
		fmt.Sprintf("labels.%q", containerLabelInstanceID))
	if listError != nil {
		return nil, fmt.Errorf("list containers: %w", listError)
	}

	found := make([]listedContainer, len(containers))
	queryEachContainer(namespacedCtx, containerdRuntime.callTimeout, containers,
		func(containerContext context.Context, index int, container containerd.Container) {
			found[index] = readListedContainer(containerContext, container)
		})

	var results []Status
	for index, container := range containers {
		listed := found[index]
		if errdefs.IsNotFound(listed.labelError) {
			continue
		}
		if listed.labelError != nil {
			return nil, fmt.Errorf("list containers: labels of %s: %w", container.ID(), listed.labelError)
		}
		if listed.instanceID == "" {
			continue
		}
		status := containerdRuntime.statusOf(listed.instanceID, listed.state)
		if listed.stateError != nil {
			status.Error = listed.stateError.Error()
			status.StateUnknown = true
		}
		containerdRuntime.mutex.Lock()
		if containerdRuntime.trackedContainers[listed.instanceID] == "" {
			containerdRuntime.trackedContainers[listed.instanceID] = container.ID()
		}
		containerdRuntime.mutex.Unlock()
		results = append(results, status)
	}
	return results, nil
}

// listedContainer is what one container of the list said about itself.
type listedContainer struct {
	instanceID string              // instanceID is the CCattler label, empty without one.
	labelError error               // labelError is why the labels could not be read.
	state      containerdTaskState // state is the process state.
	stateError error               // stateError is why the process state could not be read.
}

// readListedContainer reads one container's instance label and process state.
func readListedContainer(namespacedCtx context.Context, container containerd.Container) listedContainer {
	labels, labelError := container.Labels(namespacedCtx)
	listed := listedContainer{instanceID: establishedInstance(container.ID(), labels), labelError: labelError}
	if labelError == nil && listed.instanceID != "" {
		listed.state, listed.stateError = readContainerTask(namespacedCtx, container)
	}
	return listed
}

// cpuSampleInterval is the delay between two CPU usage samples used to
// compute the instantaneous CPU rate in millicores.
const cpuSampleInterval = 200 * time.Millisecond

// Stats returns the resource usage of the container identified by id by
// reading cgroup v2 metrics from containerd. CPU millicores are computed
// from two usage samples taken cpuSampleInterval apart.
func (containerdRuntime *ContainerdRuntime) Stats(ctx context.Context, instanceID string) (ResourceStats, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containerName := containerdRuntime.resolveContainerName(instanceID)

	// The agent's loop reads statistics, so these calls are bounded too: both samples and the pause between.
	statsContext, cancelStats := context.WithTimeout(namespacedCtx, containerdRuntime.callTimeout+cpuSampleInterval)
	defer cancelStats()

	container, loadError := containerdRuntime.client.LoadContainer(statsContext, containerName)
	if loadError != nil {
		return ResourceStats{}, ErrNotFound
	}

	task, taskError := container.Task(statsContext, nil)
	if taskError != nil {
		return ResourceStats{}, nil
	}

	firstSample, firstError := containerdRuntime.readCgroupMetrics(statsContext, task)
	if firstError != nil {
		return ResourceStats{}, nil
	}

	select {
	case <-time.After(cpuSampleInterval):
	case <-ctx.Done():
		return ResourceStats{}, ctx.Err()
	}

	secondSample, secondError := containerdRuntime.readCgroupMetrics(statsContext, task)
	if secondError != nil {
		return ResourceStats{
			MemoryBytes: firstSample.memoryUsageBytes,
		}, nil
	}

	cpuDeltaUsec := secondSample.cpuUsageUsec - firstSample.cpuUsageUsec
	intervalUsec := uint64(cpuSampleInterval / time.Microsecond)
	cpuMillicores := int64(0)
	if intervalUsec > 0 {
		cpuMillicores = safeUint64ToInt64(cpuDeltaUsec * 1000 / intervalUsec)
	}

	return ResourceStats{
		CPUMillicores:    cpuMillicores,
		MemoryBytes:      secondSample.memoryUsageBytes,
		MemoryLimitBytes: secondSample.memoryLimitBytes,
		OOMKillCount:     secondSample.oomKillCount,
	}, nil
}

// cgroupSample holds the raw cgroup metrics extracted from a single reading.
type cgroupSample struct {
	cpuUsageUsec     uint64 // cpuUsageUsec is the cumulative CPU time in microseconds.
	memoryUsageBytes int64  // memoryUsageBytes is the current memory usage in bytes.
	memoryLimitBytes int64  // memoryLimitBytes is the cgroup memory limit (0 if unlimited).
	oomKillCount     uint64 // oomKillCount is the cumulative number of OOM kills in this cgroup.
}

// readCgroupMetrics extracts CPU and memory values from a containerd task's
// cgroup v2 metrics, following the same typeurl pattern as ctr metrics.
func (containerdRuntime *ContainerdRuntime) readCgroupMetrics(ctx context.Context, task containerd.Task) (cgroupSample, error) {
	metric, metricsError := task.Metrics(ctx)
	if metricsError != nil {
		return cgroupSample{}, metricsError
	}

	if metric.Data == nil {
		return cgroupSample{}, errors.New("no metric data returned")
	}

	if !typeurl.Is(metric.Data, (*cgroupstats.Metrics)(nil)) {
		return cgroupSample{}, fmt.Errorf("unsupported metric type: %s", metric.Data.GetTypeUrl())
	}

	var cgroupMetrics cgroupstats.Metrics
	if unmarshalError := typeurl.UnmarshalTo(metric.Data, &cgroupMetrics); unmarshalError != nil {
		return cgroupSample{}, unmarshalError
	}

	sample := cgroupSample{}
	if cgroupMetrics.CPU != nil {
		sample.cpuUsageUsec = cgroupMetrics.CPU.UsageUsec
	}
	if cgroupMetrics.Memory != nil {
		sample.memoryUsageBytes = safeUint64ToInt64(cgroupMetrics.Memory.Usage)
		sample.memoryLimitBytes = safeUint64ToInt64(cgroupMetrics.Memory.UsageLimit)
	}
	if cgroupMetrics.MemoryEvents != nil {
		sample.oomKillCount = cgroupMetrics.MemoryEvents.OomKill
	}

	return sample, nil
}

// detectOOMKill checks the container's cgroup memory events for OOM kills.
// Returns a human-readable suffix like " (OOM killed: memory limit 2048Mi)"
// if an OOM kill is detected, or empty string otherwise.
func (containerdRuntime *ContainerdRuntime) detectOOMKill(ctx context.Context, task containerd.Task) string {
	metric, metricsError := task.Metrics(ctx)
	if metricsError != nil || metric.Data == nil {
		return ""
	}
	if !typeurl.Is(metric.Data, (*cgroupstats.Metrics)(nil)) {
		return ""
	}
	var cgroupMetrics cgroupstats.Metrics
	if unmarshalError := typeurl.UnmarshalTo(metric.Data, &cgroupMetrics); unmarshalError != nil {
		return ""
	}
	if cgroupMetrics.MemoryEvents != nil && cgroupMetrics.MemoryEvents.OomKill > 0 {
		if cgroupMetrics.Memory != nil && cgroupMetrics.Memory.UsageLimit > 0 {
			limitMiB := cgroupMetrics.Memory.UsageLimit / (1024 * 1024)
			return fmt.Sprintf(" (OOM killed: memory limit %dMi)", limitMiB)
		}
		return " (OOM killed)"
	}
	return ""
}

// safeUint64ToInt64 converts a uint64 to int64, capping at math.MaxInt64 to
// prevent overflow on values larger than 2^63-1.
func safeUint64ToInt64(value uint64) int64 {
	const maxInt64 = uint64(1<<63 - 1)
	if value > maxInt64 {
		return int64(maxInt64)
	}
	return int64(value) // #nosec G115 — overflow prevented by the check above.
}

// --- Runtime interface: Phase D (lifecycle) ---

// Start creates and starts a container from the given spec via the containerd
// gRPC API. Creates the OCI spec, containerd container, snapshot, log file,
// and task. Sets up CNI networking with an isolated network namespace when
// networkCIDR is configured. Idempotent — returns nil if already running.
func (containerdRuntime *ContainerdRuntime) Start(ctx context.Context, spec Spec) error {
	if _, mountError := sortedSecretMountBindings(spec.SecretMounts); mountError != nil {
		return &StartError{ID: spec.ID, Reason: mountError.Error()}
	}
	containerdRuntime.mutex.Lock()
	if containerdRuntime.trackedContainers[spec.ID] != "" {
		containerdRuntime.mutex.Unlock()
		running, removeError := containerdRuntime.removeExitedContainer(ctx, spec.ID)
		if removeError != nil {
			return previousContainerStartError(spec.ID, removeError)
		}
		if running {
			return nil
		}
	} else {
		containerdRuntime.mutex.Unlock()
	}

	namespacedCtx := containerdRuntime.containerdContext(ctx)

	image, getImageError := containerdRuntime.client.GetImage(namespacedCtx, spec.Image)
	if getImageError != nil {
		return &StartError{ID: spec.ID, Reason: fmt.Sprintf("image not found: %s", spec.Image)}
	}

	containerName := buildContainerName(spec.ServiceName, spec.ID)
	logFilePath := instanceRunLogPath(ContainerdLogBaseDir, spec.ID)

	if mkdirError := os.MkdirAll(filepath.Dir(logFilePath), 0750); mkdirError != nil {
		return &StartError{ID: spec.ID, Reason: fmt.Sprintf("create log dir: %v", mkdirError)}
	}
	// The shim appends to the log file: keep the run before as the previous
	// log and start this run with an empty one (M234).
	if rotateError := rotateInstanceRunLog(ContainerdLogBaseDir, spec.ID); rotateError != nil {
		logging.Default().Warn("previous run log not kept", "instance", spec.ID, "error", rotateError.Error())
	}

	netnsPath := ""
	if containerdRuntime.networkCIDR != "" {
		if initError := containerdRuntime.ensureCNIInitialized(); initError != nil {
			return &StartError{ID: spec.ID, Reason: fmt.Sprintf("CNI init: %v", initError)}
		}
		createdNetnsPath, netnsError := createNetworkNamespace(spec.ID) //nolint:staticcheck // stub always errors on non-Linux
		if netnsError != nil {                                          //nolint:staticcheck // stub always errors on non-Linux
			return &StartError{ID: spec.ID, Reason: fmt.Sprintf("create netns: %v", netnsError)}
		}
		netnsPath = createdNetnsPath
	}

	// Image config first: the options after it override its args and add to its env.
	ociSpecOptions := append([]oci.SpecOpts{oci.WithImageConfig(image)}, containerdRuntime.buildOCISpecOptions(spec, netnsPath)...)

	newContainer, createError := containerdRuntime.client.NewContainer(
		namespacedCtx,
		containerName,
		containerd.WithImage(image),
		containerd.WithNewSnapshot(containerName+"-snap", image),
		containerd.WithNewSpec(ociSpecOptions...),
		containerd.WithContainerLabels(map[string]string{
			containerLabelInstanceID:  spec.ID,
			containerLabelServiceName: spec.ServiceName,
			containerLabelLogPath:     logFilePath,
		}),
	)
	if createError != nil {
		if netnsPath != "" {
			deleteNetworkNamespace(spec.ID)
		}
		return &StartError{ID: spec.ID, Reason: fmt.Sprintf("create container: %v", createError)}
	}

	assignedIP := ""
	if netnsPath != "" {
		cniResult, setupError := containerdRuntime.cniNetwork.Setup(ctx, spec.ID, netnsPath)
		if setupError != nil {
			_ = newContainer.Delete(namespacedCtx, containerd.WithSnapshotCleanup)
			containerdRuntime.teardownCNINetwork(ctx, spec.ID, netnsPath)
			return &StartError{ID: spec.ID, Reason: fmt.Sprintf("CNI setup: %v", setupError)}
		}
		assignedIP = extractIPFromCNIResult(cniResult)
		if spec.ServiceName != "" && assignedIP != "" && assignedIP != spec.IP {
			containerHostname := types.ContainerHostname(spec.ServiceName, spec.ID)
			hostsContent := generateHostsFile(containerHostname, assignedIP)
			hostsHostPath := filepath.Join(ContainerdLogBaseDir, spec.ID, "config", "hosts")
			_ = os.WriteFile(hostsHostPath, []byte(hostsContent), 0644) // #nosec G306
		}
	}

	task, taskError := newContainer.NewTask(namespacedCtx,
		cio.LogFile(logFilePath))
	if taskError != nil {
		containerdRuntime.teardownCNINetwork(ctx, spec.ID, netnsPath)
		_ = newContainer.Delete(namespacedCtx, containerd.WithSnapshotCleanup)
		return newContainerdTaskStartError(spec.ID, containerdTaskPhaseCreate, taskError)
	}

	if startError := task.Start(namespacedCtx); startError != nil {
		_, _ = task.Delete(namespacedCtx)
		containerdRuntime.teardownCNINetwork(ctx, spec.ID, netnsPath)
		_ = newContainer.Delete(namespacedCtx, containerd.WithSnapshotCleanup)
		return newContainerdTaskStartError(spec.ID, containerdTaskPhaseStart, startError)
	}

	containerdRuntime.mutex.Lock()
	containerdRuntime.trackedContainers[spec.ID] = containerName

	if netnsPath != "" {
		containerdRuntime.containerCNIStates[spec.ID] = &containerNetworkState{
			netnsPath: netnsPath,
			ipAddress: assignedIP,
		}
	}

	portMappings := make(map[int]int, len(spec.Ports))
	for _, containerPort := range spec.Ports {
		portMappings[containerPort] = containerPort
	}
	if len(portMappings) > 0 {
		containerdRuntime.instanceHostPorts[spec.ID] = portMappings
	}
	containerdRuntime.mutex.Unlock()

	return nil
}

// removeExitedContainer removes a tracked container that does not run, with its snapshot, so NewContainer
// can reuse the name. It returns true when the container runs. Without a confirmed removal no other starts.
func (containerdRuntime *ContainerdRuntime) removeExitedContainer(ctx context.Context, instanceID string) (bool, error) {
	currentStatus, statusError := containerdRuntime.Status(ctx, instanceID)
	if statusError != nil && !errors.Is(statusError, ErrNotFound) {
		return false, fmt.Errorf("look up the previous container: %w", statusError)
	}
	if currentStatus.StateUnknown {
		return false, fmt.Errorf("look up the previous container: %s", currentStatus.Error)
	}
	if currentStatus.Running {
		return true, nil
	}
	if stopError := containerdRuntime.Stop(ctx, instanceID); stopError != nil {
		return false, fmt.Errorf("%w: %w", errPreviousNotRemoved, stopError)
	}
	return false, nil
}

const (
	// containerdTaskPhaseCreate names the NewTask step (runc create) in a start error.
	containerdTaskPhaseCreate = "create task"

	// containerdTaskPhaseStart names the task Start step (runc start) in a start error.
	containerdTaskPhaseStart = "start task"

	// runcStartProcessFailurePrefix starts every runc failure to start the
	// container process, the workload's own and container init failures alike.
	runcStartProcessFailurePrefix = "unable to start container process: "

	// runcContainerInitPrefix follows runcStartProcessFailurePrefix for failures
	// inside container init; runc 1.4 puts it before an exec failure too.
	runcContainerInitPrefix = "error during container init: "

	// runcExecFailurePrefix starts runc's description of a failed exec of the
	// workload's process: `exec: "/no/such/binary": stat …` (runc 1.1.15, 1.4.0).
	runcExecFailurePrefix = `exec: "`

	// containerdUnknownCodeSuffix is the gRPC code containerd appends to a runc error.
	containerdUnknownCodeSuffix = ": unknown"
)

// newContainerdTaskStartError builds the start error of a failed containerd task
// step and marks it ProcessFailed when runc could not exec the workload's
// process, so the agent backs off in place instead of replacing it (M238).
func newContainerdTaskStartError(instanceID string, taskPhase string, taskError error) *StartError {
	processError, isProcessFailure := extractRuncProcessExecFailure(taskError)
	return &StartError{
		ID:            instanceID,
		Reason:        fmt.Sprintf("%s: %v", taskPhase, taskError),
		ProcessFailed: isProcessFailure,
		ProcessError:  processError,
	}
}

// extractRuncProcessExecFailure reports whether a containerd task error says
// runc could not exec the workload's process (not a cgroup, seccomp, mount,
// namespace or shim failure) and returns runc's "exec: …" part of it: the
// start prefix, an optional container init prefix, then `exec: "`.
func extractRuncProcessExecFailure(taskError error) (string, bool) {
	_, afterStartPrefix, hasStartPrefix := strings.Cut(taskError.Error(), runcStartProcessFailurePrefix)
	if !hasStartPrefix {
		return "", false
	}
	processError := strings.TrimPrefix(afterStartPrefix, runcContainerInitPrefix)
	if !strings.HasPrefix(processError, runcExecFailurePrefix) {
		return "", false
	}
	return strings.TrimSuffix(processError, containerdUnknownCodeSuffix), true
}

// containerBaseSpecOptions returns the options every main and init container
// gets. containerd's default spec mounts a tmpfs on /run, which hides what the
// image ships there (MariaDB needs /run/mysqld); Docker, nerdctl and the CRI
// plugin do not mount it, so it is removed (M232, spec container-filesystem).
func containerBaseSpecOptions() []oci.SpecOpts {
	return []oci.SpecOpts{oci.WithoutRunMount}
}

// buildOCISpecOptions constructs the OCI spec options from a workload Spec:
// env vars, hostname, resource limits, mounts, network namespace and DNS. The
// caller prepends oci.WithImageConfig. Empty netnsPath skips networking.
func (containerdRuntime *ContainerdRuntime) buildOCISpecOptions(spec Spec, netnsPath string) []oci.SpecOpts {
	ociOptions := containerBaseSpecOptions()

	if len(spec.Command) > 0 {
		ociOptions = append(ociOptions, oci.WithProcessArgs(spec.Command...))
	}

	if len(spec.Env) > 0 {
		envVars := make([]string, 0, len(spec.Env))
		for envKey, envValue := range spec.Env {
			envVars = append(envVars, envKey+"="+envValue)
		}
		ociOptions = append(ociOptions, oci.WithEnv(envVars))
	}

	var bindMounts []specs.Mount

	if spec.ServiceName != "" {
		containerHostname := types.ContainerHostname(spec.ServiceName, spec.ID)
		ociOptions = append(ociOptions, oci.WithHostname(containerHostname))
		bindMounts = append(bindMounts, writeContainerHostsFile(spec.ID, containerHostname, spec.IP))
	}

	if spec.MemoryB > 0 {
		ociOptions = append(ociOptions, oci.WithMemoryLimit(uint64(spec.MemoryB)))
	}

	if spec.CPUm > 0 {
		cpuQuota := int64(spec.CPUm) * 100
		ociOptions = append(ociOptions, oci.WithCPUCFS(cpuQuota, 100000))
	}

	if netnsPath != "" {
		ociOptions = append(ociOptions, oci.WithLinuxNamespace(specs.LinuxNamespace{
			Type: specs.NetworkNamespace,
			Path: netnsPath,
		}))
	}

	if containerdRuntime.dnsAddress != "" {
		bindMounts = append(bindMounts, writeContainerResolvConf(spec.ID, containerdRuntime.dnsAddress, containerdRuntime.dnsSearchDomain))
	}

	for containerPath, fileContent := range spec.ConfigFiles {
		hostPath := filepath.Join(ContainerdLogBaseDir, spec.ID, "config", filepath.Base(containerPath))
		_ = os.MkdirAll(filepath.Dir(hostPath), 0750)
		_ = os.WriteFile(hostPath, []byte(fileContent), 0755) // #nosec G306 — 0755 so scripts like cca-secret are executable; bind-mounted :ro
		bindMounts = append(bindMounts, specs.Mount{
			Destination: containerPath,
			Type:        "bind",
			Source:      hostPath,
			Options:     []string{"rbind", "ro"},
		})
	}

	bindMounts = append(bindMounts, buildSecretOCIMounts(spec.SecretMounts)...)

	for hostPath, containerPath := range spec.VolumeMounts {
		bindMounts = append(bindMounts, specs.Mount{
			Destination: containerPath,
			Type:        "bind",
			Source:      hostPath,
			Options:     []string{"rbind", "rw"},
		})
	}

	if len(bindMounts) > 0 {
		ociOptions = append(ociOptions, oci.WithMounts(bindMounts))
	}

	return ociOptions
}

// buildInitContainerSpecOptions constructs the OCI spec options for an init
// step: bash -c command on the host network, env, hostname, resolv.conf, secret
// and config file mounts. Writes the resolv.conf and config files under the
// init container's host directory. The caller prepends oci.WithImageConfig.
func (containerdRuntime *ContainerdRuntime) buildInitContainerSpecOptions(execSpec ExecSpec, initContainerName string) []oci.SpecOpts {
	ociOptions := append(containerBaseSpecOptions(),
		oci.WithProcessArgs("bash", "-c", execSpec.Command),
		oci.WithHostNamespace(specs.NetworkNamespace),
	)
	if len(execSpec.Env) > 0 {
		envVars := make([]string, 0, len(execSpec.Env))
		for envKey, envValue := range execSpec.Env {
			envVars = append(envVars, envKey+"="+envValue)
		}
		ociOptions = append(ociOptions, oci.WithEnv(envVars))
	}
	if containerdRuntime.dnsSearchDomain != "" {
		ociOptions = append(ociOptions, oci.WithHostname(initContainerName))
	}
	var bindMounts []specs.Mount
	if containerdRuntime.dnsAddress != "" {
		resolvConfContent := generateResolvConf(containerdRuntime.dnsAddress, containerdRuntime.dnsSearchDomain)
		resolvHostPath := filepath.Join(ContainerdLogBaseDir, initContainerName, "config", "resolv.conf")
		_ = os.MkdirAll(filepath.Dir(resolvHostPath), 0750)
		_ = os.WriteFile(resolvHostPath, []byte(resolvConfContent), 0644) // #nosec G306
		bindMounts = append(bindMounts, specs.Mount{
			Destination: "/etc/resolv.conf",
			Type:        "bind",
			Source:      resolvHostPath,
			Options:     []string{"rbind", "ro"},
		})
	}
	bindMounts = append(bindMounts, buildSecretOCIMounts(execSpec.SecretMounts)...)
	for containerPath, fileContent := range execSpec.ConfigFiles {
		hostPath := filepath.Join(ContainerdLogBaseDir, initContainerName, "config", filepath.Base(containerPath))
		_ = os.MkdirAll(filepath.Dir(hostPath), 0750)
		_ = os.WriteFile(hostPath, []byte(fileContent), 0755) // #nosec G306 — 0755 so scripts like cca-secret are executable; bind-mounted :ro
		bindMounts = append(bindMounts, specs.Mount{
			Destination: containerPath,
			Type:        "bind",
			Source:      hostPath,
			Options:     []string{"rbind", "ro"},
		})
	}
	if len(bindMounts) > 0 {
		ociOptions = append(ociOptions, oci.WithMounts(bindMounts))
	}
	return ociOptions
}

// ensureCNIInitialized lazily creates the go-cni instance from the configured
// network name and CIDR. Retries on transient failures (e.g., missing plugin
// dir during early boot). Thread-safe via mutex.
func (containerdRuntime *ContainerdRuntime) ensureCNIInitialized() error {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()

	if containerdRuntime.cniNetwork != nil {
		return nil
	}
	if containerdRuntime.networkCIDR == "" {
		return errors.New("networkCIDR not configured: call SetNetwork before Start")
	}
	// A cca0 left from an earlier node subnet makes the bridge plugin refuse
	// every container (Flow 7, M222); runs once, before the first start.
	if bridgeError := ensureBridgeAddressMatchesSubnet(cniBridgeName, containerdRuntime.networkCIDR); bridgeError != nil {
		return fmt.Errorf("container bridge %s: %w", cniBridgeName, bridgeError)
	}
	conflistJSON := buildCNIConflist(containerdRuntime.networkName, containerdRuntime.networkCIDR)
	cniInstance, initError := newContainerdCNINetwork(conflistJSON)
	if initError != nil {
		return fmt.Errorf("initialize CNI: %w", initError)
	}
	containerdRuntime.cniNetwork = cniInstance
	return nil
}

// newContainerdCNINetwork creates the go-cni instance for the given conflist,
// searching the CNI plugin directories for the plugin binaries.
func newContainerdCNINetwork(conflistJSON []byte) (gocni.CNI, error) {
	return gocni.New(
		gocni.WithMinNetworkCount(1),
		gocni.WithPluginDir(cniPluginDirectories),
		gocni.WithConfListBytes(conflistJSON),
	)
}

// buildCNIConflist generates a CNI conflist JSON with bridge + host-local IPAM
// and portmap plugins for the given network name and subnet CIDR.
func buildCNIConflist(networkName string, subnetCIDR string) []byte {
	conflist := map[string]interface{}{
		"cniVersion": cniConfVersion,
		"name":       networkName,
		"plugins": []map[string]interface{}{
			{
				"type":      "bridge",
				"bridge":    cniBridgeName,
				"isGateway": true,
				"ipMasq":    true,
				"ipam": map[string]interface{}{
					"type":   "host-local",
					"subnet": subnetCIDR,
					"routes": []map[string]string{
						{"dst": "0.0.0.0/0"},
					},
				},
			},
			{
				"type":         "portmap",
				"capabilities": map[string]bool{"portMappings": true},
			},
		},
	}
	conflistJSON, _ := json.Marshal(conflist)
	return conflistJSON
}

// extractIPFromCNIResult extracts the first IP address from a CNI setup result.
func extractIPFromCNIResult(result *gocni.Result) string {
	if result == nil {
		return ""
	}
	for _, interfaceConfig := range result.Interfaces {
		if len(interfaceConfig.IPConfigs) > 0 {
			return interfaceConfig.IPConfigs[0].IP.String()
		}
	}
	return ""
}

// teardownCNINetwork calls CNI Remove and deletes the network namespace.
func (containerdRuntime *ContainerdRuntime) teardownCNINetwork(ctx context.Context, instanceID string, netnsPath string) {
	if netnsPath == "" || containerdRuntime.cniNetwork == nil {
		return
	}
	_ = containerdRuntime.cniNetwork.Remove(ctx, instanceID, netnsPath)
	deleteNetworkNamespace(instanceID)
}

// generateResolvConf builds resolv.conf content from DNS config.
func generateResolvConf(dnsAddress string, searchDomain string) string {
	content := "nameserver " + dnsAddress + "\n"
	if searchDomain != "" {
		content += "search " + searchDomain + "\n"
	}
	return content
}

// generateHostsFile builds /etc/hosts content mapping the container hostname
// to its assigned IP address. Mirrors Docker's automatic /etc/hosts generation
// so that socket.getfqdn(), hostname -i, and getaddrinfo(hostname) work inside
// containers without relying on DNS.
func generateHostsFile(containerHostname string, containerIP string) string {
	var builder strings.Builder
	builder.WriteString("127.0.0.1\tlocalhost\n")
	builder.WriteString("::1\tlocalhost ip6-localhost ip6-loopback\n")
	if containerHostname != "" && containerIP != "" {
		builder.WriteString(containerIP + "\t" + containerHostname + "\n")
	}
	return builder.String()
}

// writeContainerResolvConf writes resolv.conf to the config dir and returns the bind mount.
func writeContainerResolvConf(specID string, dnsAddress string, searchDomain string) specs.Mount {
	resolvConfContent := generateResolvConf(dnsAddress, searchDomain)
	resolvHostPath := filepath.Join(ContainerdLogBaseDir, specID, "config", "resolv.conf")
	_ = os.MkdirAll(filepath.Dir(resolvHostPath), 0750)
	_ = os.WriteFile(resolvHostPath, []byte(resolvConfContent), 0644) // #nosec G306
	return specs.Mount{
		Destination: "/etc/resolv.conf",
		Type:        "bind",
		Source:      resolvHostPath,
		Options:     []string{"rbind", "ro"},
	}
}

// writeContainerHostsFile writes /etc/hosts to the config dir and returns the bind mount.
func writeContainerHostsFile(specID string, containerHostname string, containerIP string) specs.Mount {
	hostsContent := generateHostsFile(containerHostname, containerIP)
	hostsHostPath := filepath.Join(ContainerdLogBaseDir, specID, "config", "hosts")
	_ = os.MkdirAll(filepath.Dir(hostsHostPath), 0750)
	_ = os.WriteFile(hostsHostPath, []byte(hostsContent), 0644) // #nosec G306
	return specs.Mount{
		Destination: "/etc/hosts",
		Type:        "bind",
		Source:      hostsHostPath,
		Options:     []string{"rbind", "ro"},
	}
}

// extractContainerEnvVars reads the OCI spec from a container and returns its
// configured environment variables. Containerd exec processes do not inherit
// the container's env automatically (unlike Docker exec), so probes and other
// exec calls must explicitly carry them.
func extractContainerEnvVars(ctx context.Context, container containerd.Container) []string {
	containerSpec, specError := container.Spec(ctx)
	if specError != nil || containerSpec == nil || containerSpec.Process == nil {
		return nil
	}
	result := make([]string, len(containerSpec.Process.Env))
	copy(result, containerSpec.Process.Env)
	return result
}

// cleanupCNIState tears down the CNI network and deletes the network namespace
// for a container. Atomically removes state to prevent double teardown. Safe
// to call when no CNI state exists.
func (containerdRuntime *ContainerdRuntime) cleanupCNIState(ctx context.Context, instanceID string) {
	containerdRuntime.mutex.Lock()
	cniState := containerdRuntime.containerCNIStates[instanceID]
	delete(containerdRuntime.containerCNIStates, instanceID)
	containerdRuntime.mutex.Unlock()

	if cniState == nil {
		return
	}
	containerdRuntime.teardownCNINetwork(ctx, instanceID, cniState.netnsPath)
}

// removeContainerResources forgets the tracking state of a stopped container.
// Its log directory stays: a restart keeps the run before as the previous log;
// RemoveInstanceData deletes it when the instance leaves the node (M234).
func (containerdRuntime *ContainerdRuntime) removeContainerResources(_ context.Context, instanceID string) {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()

	delete(containerdRuntime.trackedContainers, instanceID)
	delete(containerdRuntime.instanceHostPorts, instanceID)
	delete(containerdRuntime.containerCNIStates, instanceID)
}

// RemoveInstanceData deletes the instance's log directory (current and previous
// run logs, config files) once the instance has left the node (M234).
func (containerdRuntime *ContainerdRuntime) RemoveInstanceData(_ context.Context, instanceID string) error {
	return removeInstanceLogDirectory(ContainerdLogBaseDir, instanceID)
}

// ListInstanceDataIDs returns the instances that have a log directory on the
// node, for the agent's sweep of data left by instances it no longer knows.
func (containerdRuntime *ContainerdRuntime) ListInstanceDataIDs(_ context.Context) ([]string, error) {
	return listInstanceLogDirectories(ContainerdLogBaseDir)
}

// ContainerdRuntime keeps logs beyond its containers; the agent finds that
// through this optional interface, so a signature drift must fail to compile.
var _ InstanceDataRemover = (*ContainerdRuntime)(nil)

// --- Runtime interface: Phase E (exec & logs) ---

// Exec runs a command inside a running container via the containerd exec API.
func (containerdRuntime *ContainerdRuntime) Exec(ctx context.Context, instanceID string, execSpec ExecSpec) error {
	return containerdRuntime.execInContainer(ctx, instanceID, execSpec, nil)
}

// ExecCapture runs a command inside a running container and captures combined
// stdout and stderr via the containerd exec API under policy. Stop-at-limit
// terminates the exec process and its descendants once the limit is passed.
func (containerdRuntime *ContainerdRuntime) ExecCapture(ctx context.Context, instanceID string, execSpec ExecSpec, policy ExecCapturePolicy) (ExecCaptureResult, error) {
	outputCapture, policyError := newExecOutputCapture(policy)
	if policyError != nil {
		return ExecCaptureResult{}, policyError
	}
	execError := containerdRuntime.execInContainer(ctx, instanceID, execSpec, outputCapture)
	return outputCapture.result(), execError
}

// execProcessSpec builds the exec's process spec: the container's environment, the caller's variables and,
// for a captured exec, its marker (M311 D6).
func execProcessSpec(namespacedCtx context.Context, container containerd.Container, execSpec ExecSpec, marker string) *specs.Process {
	containerEnvVars := extractContainerEnvVars(namespacedCtx, container)
	for envKey, envValue := range execSpec.Env {
		containerEnvVars = append(containerEnvVars, envKey+"="+envValue)
	}
	if marker != "" {
		containerEnvVars = append(containerEnvVars, execMarkerVariable+"="+marker)
	}
	return &specs.Process{Args: execProcessArgs(execSpec), Env: containerEnvVars, Cwd: "/"}
}

// execInContainer is the shared implementation for Exec and ExecCapture. A
// non-nil outputCapture receives stdout and stderr and is stopped by the exec's
// terminator when its policy says so or the context ends.
func (containerdRuntime *ContainerdRuntime) execInContainer(ctx context.Context, instanceID string, execSpec ExecSpec, outputCapture *execOutputCapture) error {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containerName := containerdRuntime.resolveContainerName(instanceID)

	container, loadError := containerdRuntime.client.LoadContainer(namespacedCtx, containerName)
	if loadError != nil {
		return ErrNotFound
	}

	task, taskError := container.Task(namespacedCtx, nil)
	if taskError != nil {
		return fmt.Errorf("container %s has no running task: %w", instanceID, taskError)
	}

	execID := fmt.Sprintf("cca-exec-%s-%d", instanceID[:minInt(8, len(instanceID))], time.Now().UnixNano())
	marker := ""
	ioCreator := cio.NullIO
	if outputCapture != nil {
		var markerError error
		if marker, markerError = newExecMarker(); markerError != nil {
			return markerError
		}
		ioCreator = cio.NewCreator(cio.WithStreams(nil, outputCapture, outputCapture))
	}
	execStartTicks := readBootClockTicks(procDirectory)

	execProcess, execError := task.Exec(namespacedCtx, execID, execProcessSpec(namespacedCtx, container, execSpec, marker), ioCreator)
	if execError != nil {
		return fmt.Errorf("exec in container %s: %w", instanceID, execError)
	}
	defer func() {
		// The stream ends are closed before this runs when the cleanup needed it; the delete itself is bounded.
		deleteContext, cancelDelete := context.WithTimeout(context.WithoutCancel(namespacedCtx), execDeleteTimeout)
		defer cancelDelete()
		_, _ = execProcess.Delete(deleteContext)
	}()

	exitStatusChannel, waitError := execProcess.Wait(namespacedCtx)
	if waitError != nil {
		return fmt.Errorf("exec wait setup in %s: %w", instanceID, waitError)
	}

	var terminator *containerdExecTerminator
	if outputCapture != nil {
		terminator = &containerdExecTerminator{task: task, execProcess: execProcess, outputWatcher: startExecOutputWatcher(execProcess.IO()),
			outputCapture: outputCapture, stopContext: context.WithoutCancel(namespacedCtx), marker: marker,
			execStartTicks: execStartTicks, cleanupDeadline: execCleanupDeadline, stopSequence: newExecStopSequence()}
		outputCapture.setStopFunction(terminator.requestStop)
		stopCancellationWatch := context.AfterFunc(ctx, terminator.requestStop)
		defer func() {
			if !stopCancellationWatch() {
				terminator.stopSequence.await()
			}
		}()
	}
	if startError := execProcess.Start(namespacedCtx); startError != nil {
		return fmt.Errorf("exec start in %s: %w", instanceID, startError)
	}
	if terminator != nil {
		terminator.recordRuntimeProcess()
	}
	return containerdRuntime.awaitExecExit(namespacedCtx, task, exitStatusChannel, instanceID, outputCapture, terminator)
}

// awaitExecExit waits for the exec process to exit and its output to end, then turns the exit status into
// the caller's error. A stop-at-limit kill is not an error.
func (containerdRuntime *ContainerdRuntime) awaitExecExit(namespacedCtx context.Context, task containerd.Task,
	exitStatusChannel <-chan containerd.ExitStatus, instanceID string, outputCapture *execOutputCapture, terminator *containerdExecTerminator) error {
	exitStatus := <-exitStatusChannel
	// The exit status can arrive before containerd has finished copying the process output into
	// outputCapture; wait for the copy so the output is complete before it is returned.
	if terminator != nil {
		terminator.awaitOutputEnd()
		if outputCapture.stoppedByLimit() {
			return nil
		}
	}
	exitCode, exitError := exitStatus.ExitCode(), exitStatus.Error()
	if exitError != nil {
		oomSuffix := containerdRuntime.detectOOMKill(namespacedCtx, task)
		return fmt.Errorf("exec in %s: %w%s", instanceID, exitError, oomSuffix)
	}
	if exitCode == 137 {
		oomSuffix := containerdRuntime.detectOOMKill(namespacedCtx, task)
		return fmt.Errorf("exec in %s exited with code 137 (SIGKILL)%s", instanceID, oomSuffix)
	}
	if exitCode != 0 {
		return fmt.Errorf("exec in %s exited with code %d", instanceID, exitCode)
	}
	return nil
}

// minInt returns the smaller of two integers.
func minInt(first, second int) int {
	if first < second {
		return first
	}
	return second
}

// ExecInit runs an initialization command by creating a temporary container
// from the given image, executing the command, and removing the container.
func (containerdRuntime *ContainerdRuntime) ExecInit(ctx context.Context, imageRef string, execSpec ExecSpec) error {
	namespacedCtx := containerdRuntime.containerdContext(ctx)

	image, getImageError := containerdRuntime.client.GetImage(namespacedCtx, imageRef)
	if getImageError != nil {
		return fmt.Errorf("init image not found: %s: %w", imageRef, getImageError)
	}

	if _, mountError := sortedSecretMountBindings(execSpec.SecretMounts); mountError != nil {
		return mountError
	}
	initContainerName := fmt.Sprintf("%s%d", initContainerNamePrefix, time.Now().UnixNano())
	// Image config first: the options after it override its args and add to its env.
	ociOptions := append([]oci.SpecOpts{oci.WithImageConfig(image)},
		containerdRuntime.buildInitContainerSpecOptions(execSpec, initContainerName)...)

	initHostDir := filepath.Join(ContainerdLogBaseDir, initContainerName)
	defer func() { _ = os.RemoveAll(initHostDir) }()

	initContainer, createError := containerdRuntime.client.NewContainer(
		namespacedCtx,
		initContainerName,
		containerd.WithImage(image),
		containerd.WithNewSnapshot(initContainerName+"-snap", image),
		containerd.WithNewSpec(ociOptions...),
	)
	if createError != nil {
		return fmt.Errorf("create init container: %w", createError)
	}
	defer func() {
		_ = initContainer.Delete(namespacedCtx, containerd.WithSnapshotCleanup)
	}()

	task, taskError := initContainer.NewTask(namespacedCtx, cio.NullIO)
	if taskError != nil {
		return fmt.Errorf("create init task: %w", taskError)
	}
	defer func() {
		_, _ = task.Delete(namespacedCtx)
	}()

	exitChannel, waitError := task.Wait(namespacedCtx)
	if waitError != nil {
		return fmt.Errorf("wait init task: %w", waitError)
	}

	if startError := task.Start(namespacedCtx); startError != nil {
		return fmt.Errorf("start init task: %w", startError)
	}

	exitStatus := <-exitChannel
	exitCode, exitError := exitStatus.ExitCode(), exitStatus.Error()
	if exitError != nil {
		return fmt.Errorf("init container exited with error: %w", exitError)
	}
	if exitCode != 0 {
		return fmt.Errorf("init container exited with code %d", exitCode)
	}
	return nil
}

// Logs returns a reader that streams the stdout/stderr log output of a
// container. The log file path is stored as a label on the container when
// created (Phase D). Supports tail, since, follow and previous (the run before,
// read from the node even when no container exists, M234).
func (containerdRuntime *ContainerdRuntime) Logs(ctx context.Context, instanceID string, options LogsOptions) (io.ReadCloser, error) {
	if !InstanceIDPattern.MatchString(instanceID) {
		return nil, fmt.Errorf("invalid instance ID %q", instanceID)
	}
	if options.Previous {
		return openPreviousRunLog(ContainerdLogBaseDir, instanceID, options)
	}
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	containerName := containerdRuntime.resolveContainerName(instanceID)

	container, loadError := containerdRuntime.client.LoadContainer(namespacedCtx, containerName)
	if loadError != nil {
		return nil, ErrNotFound
	}

	labels, _ := container.Labels(namespacedCtx)
	labeledLogPath := labels[containerLabelLogPath]
	if labeledLogPath == "" {
		labeledLogPath = containerdRuntime.defaultLogPath(instanceID)
	}

	// The label is containerd data: the cleaned path must stay under the log base.
	cleanedLogPath := filepath.Clean(labeledLogPath)
	if !strings.HasPrefix(cleanedLogPath, ContainerdLogBaseDir+string(filepath.Separator)) {
		return nil, fmt.Errorf("container %s log path escapes base directory", instanceID)
	}
	if _, statError := os.Stat(cleanedLogPath); statError != nil {
		return nil, fmt.Errorf("container %s log file not found: %w", instanceID, statError)
	}

	if options.Follow {
		return newFollowingLogReader(ctx, cleanedLogPath, options)
	}
	return newStaticLogReader(cleanedLogPath, options)
}

// defaultLogPath returns the conventional log file path for a container.
func (containerdRuntime *ContainerdRuntime) defaultLogPath(instanceID string) string {
	return instanceRunLogPath(ContainerdLogBaseDir, instanceID)
}

// newStaticLogReader opens a log file and returns lines matching the filter
// options (tail and since). It reads the entire file and returns matching lines.
func newStaticLogReader(logFilePath string, options LogsOptions) (io.ReadCloser, error) {
	logData, readError := os.ReadFile(logFilePath) // #nosec G304 — callers check the ID with InstanceIDPattern and keep the path under the log base
	if readError != nil {
		return nil, readError
	}

	lines := strings.Split(string(logData), "\n")

	if options.TailLines != "" {
		tailCount := parseTailLines(options.TailLines)
		if tailCount > 0 && tailCount < len(lines) {
			lines = lines[len(lines)-tailCount:]
		}
	}

	output := strings.Join(lines, "\n")
	return io.NopCloser(strings.NewReader(output)), nil
}

// parseTailLines parses a tail count string to an integer, returning 0 on error.
func parseTailLines(tailValue string) int {
	count := 0
	for _, digit := range tailValue {
		if digit < '0' || digit > '9' {
			return 0
		}
		count = count*10 + int(digit-'0')
	}
	return count
}

// newFollowingLogReader opens a log file and tails it, polling for new data
// until the context is cancelled.
func newFollowingLogReader(ctx context.Context, logFilePath string, options LogsOptions) (io.ReadCloser, error) {
	logFile, openError := os.Open(logFilePath) // #nosec G304 — callers check the ID with InstanceIDPattern and keep the path under the log base
	if openError != nil {
		return nil, openError
	}

	if options.TailLines != "" {
		tailCount := parseTailLines(options.TailLines)
		seekToTailLines(logFile, tailCount)
	} else {
		_, _ = logFile.Seek(0, io.SeekStart)
	}

	return &followingLogReader{
		logFile:   logFile,
		cancelCtx: ctx,
	}, nil
}

// seekToTailLines positions the file offset to show the last N lines.
func seekToTailLines(logFile *os.File, lineCount int) {
	if lineCount <= 0 {
		return
	}

	fileInfo, statError := logFile.Stat()
	if statError != nil {
		return
	}

	fileSize := fileInfo.Size()
	if fileSize == 0 {
		return
	}

	readBuffer := make([]byte, 1)
	newlinesSeen := 0
	position := fileSize - 1

	for position > 0 {
		position--
		_, _ = logFile.Seek(position, io.SeekStart)
		_, _ = logFile.Read(readBuffer)
		if readBuffer[0] == '\n' {
			newlinesSeen++
			if newlinesSeen > lineCount {
				_, _ = logFile.Seek(position+1, io.SeekStart)
				return
			}
		}
	}
	_, _ = logFile.Seek(0, io.SeekStart)
}

// followingLogReader reads a log file and polls for new content until cancelled.
type followingLogReader struct {
	logFile   *os.File        // logFile is the open log file handle.
	cancelCtx context.Context // cancelCtx controls the tail loop lifetime.
}

// Read reads available data, blocking with a short poll when at EOF.
func (follower *followingLogReader) Read(buffer []byte) (int, error) {
	for {
		bytesRead, readError := follower.logFile.Read(buffer)
		if bytesRead > 0 {
			return bytesRead, nil
		}
		if readError != nil && readError != io.EOF {
			return 0, readError
		}
		select {
		case <-follower.cancelCtx.Done():
			return 0, io.EOF
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Close closes the underlying log file.
func (follower *followingLogReader) Close() error {
	return follower.logFile.Close()
}

// Resize is not supported — containerd cgroup limits are updated via the
// task's Update method, which will be implemented in a later phase.
func (containerdRuntime *ContainerdRuntime) Resize(_ context.Context, _ string, _ int64, _ int64) error {
	return ErrResizeUnsupported
}

// --- Optional interfaces ---

// ListImages returns all images in the CCattler namespace.
func (containerdRuntime *ContainerdRuntime) ListImages(ctx context.Context) ([]ImageInfo, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)

	images, listError := containerdRuntime.client.ListImages(namespacedCtx)
	if listError != nil {
		return nil, fmt.Errorf("list images: %w", listError)
	}

	var results []ImageInfo
	for _, image := range images {
		fullName := image.Name()
		repository, tag := splitImageReference(fullName)
		results = append(results, ImageInfo{
			Repository: repository,
			Tag:        tag,
			ImageID:    image.Target().Digest.String(),
		})
	}
	return results, nil
}

// PullImage pulls a container image into the containerd content store and
// unpacks it for use. The credentials parameter uses "user:password" format;
// pass an empty string for public images.
func (containerdRuntime *ContainerdRuntime) PullImage(ctx context.Context, imageReference string, credentials string) error {
	namespacedCtx := containerdRuntime.containerdContext(ctx)

	hostOptions := dockerconfig.HostOptions{
		HostDir: dockerconfig.HostDirFromRoot("/etc/containerd/certs.d"),
	}
	if credentials != "" {
		username, password := parseCredentials(credentials)
		hostOptions.Credentials = func(_ string) (string, string, error) {
			return username, password, nil
		}
	}

	registryHosts := dockerconfig.ConfigureHosts(namespacedCtx, hostOptions)
	resolver := docker.NewResolver(docker.ResolverOptions{
		Hosts: registryHosts,
	})

	pullOptions := []containerd.RemoteOpt{
		containerd.WithPullUnpack,
		containerd.WithResolver(resolver),
	}

	_, pullError := containerdRuntime.client.Pull(namespacedCtx, imageReference, pullOptions...)
	if pullError != nil {
		return fmt.Errorf("pull image %s: %w", imageReference, pullError)
	}
	return nil
}

// parseCredentials splits a "user:password" string into username and password.
func parseCredentials(credentials string) (string, string) {
	separatorIndex := strings.IndexByte(credentials, ':')
	if separatorIndex < 0 {
		return credentials, ""
	}
	return credentials[:separatorIndex], credentials[separatorIndex+1:]
}

// IsImageCached returns true if the image exists in the containerd store.
func (containerdRuntime *ContainerdRuntime) IsImageCached(ctx context.Context, imageReference string) bool {
	namespacedCtx := containerdRuntime.containerdContext(ctx)
	_, getError := containerdRuntime.client.GetImage(namespacedCtx, imageReference)
	return getError == nil
}

// --- Discovery methods ---

// DiscoverAllContainers lists all CCattler-managed containers.
func (containerdRuntime *ContainerdRuntime) DiscoverAllContainers(ctx context.Context) ([]DiscoveredContainer, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)

	containers, listError := containerdRuntime.client.Containers(namespacedCtx,
		fmt.Sprintf("labels.%q", containerLabelInstanceID))
	if listError != nil {
		return nil, fmt.Errorf("list containers: %w", listError)
	}

	var results []DiscoveredContainer
	for _, container := range containers {
		labels, _ := container.Labels(namespacedCtx)
		serviceName := labels[containerLabelServiceName]
		instanceID := labels[containerLabelInstanceID]
		containerName := serviceName + "-" + instanceID

		running := false
		statusText := "Exited"
		task, taskError := container.Task(namespacedCtx, nil)
		if taskError == nil {
			taskStatus, _ := task.Status(namespacedCtx)
			if taskStatus.Status == containerd.Running {
				running = true
				statusText = "Running"
			}
		}

		imageInfo, _ := container.Image(namespacedCtx)
		imageName := ""
		if imageInfo != nil {
			imageName = imageInfo.Name()
		}

		results = append(results, DiscoveredContainer{
			Name:    containerName,
			ID:      instanceID,
			Image:   imageName,
			Status:  statusText,
			Running: running,
		})
	}
	return results, nil
}

// DiscoverAllContainerStats returns resource usage for all running containers
// by querying cgroup v2 metrics from each task in the CCattler namespace.
func (containerdRuntime *ContainerdRuntime) DiscoverAllContainerStats(ctx context.Context) ([]ContainerResourceUsage, error) {
	namespacedCtx := containerdRuntime.containerdContext(ctx)

	containers, listError := containerdRuntime.client.Containers(namespacedCtx,
		fmt.Sprintf("labels.%q", containerLabelInstanceID))
	if listError != nil {
		return nil, fmt.Errorf("list containers: %w", listError)
	}

	var results []ContainerResourceUsage
	for _, container := range containers {
		labels, _ := container.Labels(namespacedCtx)
		instanceID := labels[containerLabelInstanceID]
		serviceName := labels[containerLabelServiceName]
		containerName := serviceName + "-" + instanceID

		task, taskError := container.Task(namespacedCtx, nil)
		if taskError != nil {
			continue
		}

		sample, sampleError := containerdRuntime.readCgroupMetrics(namespacedCtx, task)
		if sampleError != nil {
			continue
		}

		results = append(results, ContainerResourceUsage{
			Name:        containerName,
			MemoryBytes: sample.memoryUsageBytes,
		})
	}
	return results, nil
}

// HostPortsForInstance returns the host port mappings for the given instance.
func (containerdRuntime *ContainerdRuntime) HostPortsForInstance(instanceID string) map[int]int {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()
	return containerdRuntime.instanceHostPorts[instanceID]
}

// StopAll terminates and removes every container managed by this runtime,
// including stopped containers. A failed stop is logged: the container stays.
func (containerdRuntime *ContainerdRuntime) StopAll(ctx context.Context) {
	statuses, listError := containerdRuntime.List(ctx)
	if listError != nil {
		logging.Default().Error("cannot list containers to stop", "error", listError.Error())
		return
	}
	for _, status := range statuses {
		if stopError := containerdRuntime.Stop(ctx, status.ID); stopError != nil {
			logging.Default().Error("failed to stop container", "container", status.ID, "error", stopError.Error())
		}
	}
}

// resolveContainerName builds the containerd container name from an instance ID.
func (containerdRuntime *ContainerdRuntime) resolveContainerName(instanceID string) string {
	containerdRuntime.mutex.Lock()
	defer containerdRuntime.mutex.Unlock()
	if containerName := containerdRuntime.trackedContainers[instanceID]; containerName != "" {
		return containerName
	}
	return "cca-" + instanceID
}

// splitImageReference separates "repo:tag" into repository and tag parts.
func splitImageReference(reference string) (string, string) {
	atIndex := strings.LastIndex(reference, ":")
	if atIndex < 0 || strings.Contains(reference[atIndex:], "/") {
		return reference, "latest"
	}
	return reference[:atIndex], reference[atIndex+1:]
}

// buildSecretOCIMounts returns read-only bind mounts for validated secret
// mounts (Flow 27). Invalid entries are skipped; callers validate first with
// sortedSecretMountBindings and fail the start instead.
func buildSecretOCIMounts(secretMounts map[string]string) []specs.Mount {
	bindings, validationError := sortedSecretMountBindings(secretMounts)
	if validationError != nil {
		return nil
	}
	ociMounts := make([]specs.Mount, 0, len(bindings))
	for _, binding := range bindings {
		ociMounts = append(ociMounts, specs.Mount{
			Destination: binding.containerPath,
			Type:        "bind",
			Source:      binding.hostPath,
			Options:     []string{"rbind", "ro", "nosuid", "nodev", "noexec"},
		})
	}
	return ociMounts
}
