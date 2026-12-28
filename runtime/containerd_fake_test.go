// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/containers"
	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/pkg/cio"
	"github.com/containerd/containerd/v2/pkg/filters"
	"github.com/containerd/containerd/v2/pkg/namespaces"
	"github.com/containerd/containerd/v2/pkg/oci"
	"github.com/containerd/errdefs"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	specs "github.com/opencontainers/runtime-spec/specs-go"
)

// errFakeContainerd is the error of a containerd that does not answer or refuses.
var errFakeContainerd = errors.New("containerd says no")

// The steps of fakeContainerd that can be made to fail.
const (
	failList            = "list"
	failTaskLookup      = "task"
	failKill            = "kill"
	failTaskDelete      = "taskDelete"
	failContainerDelete = "containerDelete"
	failStatus          = "status"
	failWait            = "wait"
	failNamespaceList   = "namespaces"
)

// fakeContainerd is a containerd holding containers in memory; only what stop, status and mounts use.
type fakeContainerd struct {
	mutex      sync.Mutex
	containers map[string]*fakeContainer // containers by name
	failures   map[string]bool           // failures names the steps that return an error
	hanging    map[string]bool           // hanging names the steps that block until the call's context ends
	emptied    []string                  // emptied are namespaces listed without containers
	writes     []string                  // writes records the namespace of every write outside the own one
}

// newFakeContainerd returns an empty fake and a runtime that talks to it.
func newFakeContainerd() (*fakeContainerd, *ContainerdRuntime) {
	fake := &fakeContainerd{containers: make(map[string]*fakeContainer), failures: make(map[string]bool),
		hanging: make(map[string]bool)}
	return fake, &ContainerdRuntime{containerStore: fake, killWaitTimeout: 20 * time.Millisecond,
		callTimeout: 100 * time.Millisecond, releaseTimeout: time.Second, releaseBudget: time.Second, logDirectory: ContainerdLogBaseDir,
		trackedContainers: make(map[string]string), instanceHostPorts: make(map[string]map[int]int),
		containerAddresses: map[string]string{}, host: networkHost{now: time.Now, lockStart: noStartLock,
			writeMark: writeFileDurably, syncDirectory: syncPath,
			leftovers: noLeftovers()}}
}

// noStartLock is the lock of a fake without a lock directory.
func noStartLock(context.Context, string, string, bool) (func(), error) { return func() {}, nil }

// add puts a running container of an instance with the host paths mounted.
func (fake *fakeContainerd) add(instanceID string, hostPaths ...string) *fakeContainer {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	container := &fakeContainer{owner: fake, name: "cca-" + instanceID, instanceID: instanceID, hostPaths: hostPaths,
		namespace: containerdNamespace}
	container.task = &fakeTask{container: container, status: containerd.Running, exit: make(chan containerd.ExitStatus, 1)}
	fake.containers[container.name] = container
	return container
}

// fail makes a step fail, or work again.
func (fake *fakeContainerd) fail(step string, failing bool) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.failures[step] = failing
}

// failure returns the step's error, if it is to fail.
func (fake *fakeContainerd) failure(step string) error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	if fake.failures[step] {
		return errFakeContainerd
	}
	return nil
}

// Containers lists the matching containers in name order, with containerd's own filter parser.
func (fake *fakeContainerd) Containers(ctx context.Context, expressions ...string) ([]containerd.Container, error) {
	if hangError := fake.hangOn(ctx, failList); hangError != nil {
		return nil, hangError
	}
	if listError := fake.failure(failList); listError != nil {
		return nil, listError
	}
	namespace, named := namespaces.Namespace(ctx)
	if !named {
		return nil, errors.New("namespace is required")
	}
	if listError := fake.failure(failList + ":" + namespace); listError != nil {
		return nil, listError
	}
	filter, parseError := filters.ParseAll(expressions...)
	if parseError != nil {
		return nil, parseError
	}
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	names := make([]string, 0, len(fake.containers))
	for name := range fake.containers {
		names = append(names, name)
	}
	slices.Sort(names)
	containers := make([]containerd.Container, 0, len(names))
	for _, name := range names {
		container := fake.containers[name]
		matches := filter.Match(filters.AdapterFunc(func(fieldpath []string) (string, bool) {
			isLabel := len(fieldpath) > 1 && fieldpath[0] == "labels" &&
				strings.Join(fieldpath[1:], ".") == containerLabelInstanceID
			return container.instanceID, isLabel
		}))
		if container.namespace == namespace && (len(expressions) == 0 || matches) {
			containers = append(containers, container)
		}
	}
	return containers, nil
}

// NamespaceService returns the fake's namespace list.
func (fake *fakeContainerd) NamespaceService() namespaces.Store { return fakeNamespaces{fake: fake} }

// fakeNamespaces lists the fake's namespaces; no other method is used.
type fakeNamespaces struct {
	namespaces.Store
	fake *fakeContainerd // fake holds the containers
}

// List returns the namespaces that hold containers, and the emptied ones.
func (store fakeNamespaces) List(context.Context) ([]string, error) {
	if listError := store.fake.failure(failNamespaceList); listError != nil {
		return nil, listError
	}
	store.fake.mutex.Lock()
	defer store.fake.mutex.Unlock()
	names := slices.Clone(store.fake.emptied)
	for _, container := range store.fake.containers {
		names = append(names, container.namespace)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// noteWrite records a write whose context does not carry the own namespace.
func (fake *fakeContainerd) noteWrite(ctx context.Context) {
	if namespace, _ := namespaces.Namespace(ctx); namespace != containerdNamespace {
		fake.mutex.Lock()
		defer fake.mutex.Unlock()
		fake.writes = append(fake.writes, namespace)
	}
}

// fakeContainer is one container; methods it does not override panic.
type fakeContainer struct {
	containerd.Container
	owner      *fakeContainerd   // owner is the fake containerd holding it
	name       string            // name is the container ID
	instanceID string            // instanceID is the CCattler label
	hostPaths  []string          // hostPaths are the bind mount sources
	labels     map[string]string // labels replaces the instance label alone when set
	namespace  string            // namespace is the containerd namespace holding it
	noSpec     bool              // noSpec makes its specification unreadable
	netnsPath  string            // netnsPath is the network namespace its specification names
	machine    *fakeMachine      // machine is set for a container that a start created on a fake machine
	attempt    string            // attempt is the start's attempt number, from the container's annotations
	task       *fakeTask         // task is nil when the container has none
	stopSignal string            // stopSignal is the image's stop signal
	lingers    bool              // lingers makes a delete report success and keep the container
	frozen     bool              // frozen makes every call that asks the shim block, as with a stopped shim
	// snapshotKey is the key of the container's snapshot.
	snapshotKey string
	noInfo      bool // noInfo has the container's record not be read.
}

// ID returns the container's name.
func (container *fakeContainer) ID() string { return container.name }

// Labels returns the container's labels, the instance label alone without them.
func (container *fakeContainer) Labels(context.Context) (map[string]string, error) {
	if container.labels != nil {
		return container.labels, nil
	}
	return map[string]string{containerLabelInstanceID: container.instanceID}, nil
}

// Info returns the container's record, as far as the runtime reads it.
func (container *fakeContainer) Info(context.Context, ...containerd.InfoOpts) (containers.Container, error) {
	if container.noInfo {
		return containers.Container{}, errFakeContainerd
	}
	return containers.Container{ID: container.name, SnapshotKey: container.snapshotKey}, nil
}

// Task returns the task, or not found.
func (container *fakeContainer) Task(ctx context.Context, _ cio.Attach) (containerd.Task, error) {
	if hangError := container.shimCall(ctx, failTaskLookup); hangError != nil {
		return nil, hangError
	}
	if lookupError := container.owner.failure(failTaskLookup); lookupError != nil {
		return nil, lookupError
	}
	container.owner.mutex.Lock()
	defer container.owner.mutex.Unlock()
	if container.task == nil {
		return nil, errdefs.ErrNotFound
	}
	return container.task, nil
}

// Delete removes the container.
func (container *fakeContainer) Delete(ctx context.Context, _ ...containerd.DeleteOpts) error {
	container.owner.noteWrite(ctx)
	if contextError := ctx.Err(); contextError != nil {
		return contextError
	}
	if hangError := container.owner.hangOn(ctx, failContainerDelete); hangError != nil {
		return hangError
	}
	if deleteError := container.owner.failure(failContainerDelete); deleteError != nil {
		return deleteError
	}
	if container.machine != nil && !container.lingers {
		defer container.machine.dropSnapshot(container.snapshotKey) // as WithSnapshotCleanup does
	}
	container.owner.mutex.Lock()
	defer container.owner.mutex.Unlock()
	if container.task != nil && container.task.status == containerd.Created {
		return errors.New("cannot delete running task: failed precondition")
	}
	if container.lingers {
		return nil
	}
	delete(container.owner.containers, containerKey(container.namespace, container.name))
	return nil
}

// Spec returns the specification with the bind mounts.
func (container *fakeContainer) Spec(context.Context) (*oci.Spec, error) {
	if container.noSpec {
		return nil, errFakeContainerd
	}
	containerSpec := &oci.Spec{Mounts: []specs.Mount{{Type: "proc", Source: "proc", Destination: "/proc"}},
		Annotations: map[string]string{startAttemptAnnotation: container.attempt}}
	if container.netnsPath != "" {
		containerSpec.Linux = &specs.Linux{Namespaces: []specs.LinuxNamespace{
			{Type: specs.NetworkNamespace, Path: container.netnsPath}}}
	}
	for _, hostPath := range container.hostPaths {
		containerSpec.Mounts = append(containerSpec.Mounts,
			specs.Mount{Type: "bind", Source: hostPath, Destination: "/data", Options: []string{"rbind", "rw"}})
	}
	return containerSpec, nil
}

// Image returns an image whose config names the stop signal.
func (container *fakeContainer) Image(context.Context) (containerd.Image, error) {
	config, encodeError := json.Marshal(ocispec.Image{Config: ocispec.ImageConfig{StopSignal: container.stopSignal}})
	if encodeError != nil {
		return nil, encodeError
	}
	return fakeImage{descriptor: ocispec.Descriptor{MediaType: ocispec.MediaTypeImageConfig,
		Digest: digest.FromBytes(config), Size: int64(len(config)), Data: config}}, nil
}

// fakeImage is an image with an inline config.
type fakeImage struct {
	containerd.Image
	descriptor ocispec.Descriptor // descriptor carries the config inline
}

// Config returns the config descriptor.
func (image fakeImage) Config(context.Context) (ocispec.Descriptor, error) {
	return image.descriptor, nil
}

// ContentStore is not read for an inline config.
func (image fakeImage) ContentStore() content.Store { return nil }

// fakeTask is a container's process.
type fakeTask struct {
	containerd.Task
	container    *fakeContainer             // container owns the task
	status       containerd.ProcessStatus   // status is what containerd reports
	exit         chan containerd.ExitStatus // exit receives the end of the process
	ignores      map[syscall.Signal]bool    // ignores names signals that do not end the process
	signals      []syscall.Signal           // signals records what was sent
	refuses      map[syscall.Signal]bool    // refuses names signals containerd rejects
	hangsOn      map[syscall.Signal]bool    // hangsOn names signals whose sending never returns
	failingWaits int                        // failingWaits is how many of the next waits are refused
}

// Pid returns a fixed process ID.
func (task *fakeTask) Pid() uint32 { return 1 }

// currentStatus reads the status under the owner's lock: a start in another goroutine writes it.
func (task *fakeTask) currentStatus() containerd.ProcessStatus {
	task.container.owner.mutex.Lock()
	defer task.container.owner.mutex.Unlock()
	return task.status
}

// Status returns the task's status.
func (task *fakeTask) Status(ctx context.Context) (containerd.Status, error) {
	if hangError := task.container.shimCall(ctx, failStatus); hangError != nil {
		return containerd.Status{}, hangError
	}
	return containerd.Status{Status: task.currentStatus()}, nil
}

// Wait returns the exit channel.
func (task *fakeTask) Wait(ctx context.Context) (<-chan containerd.ExitStatus, error) {
	if task.failingWaits > 0 {
		task.failingWaits--
		return nil, errFakeContainerd
	}
	if hangError := task.container.shimCall(ctx, failWait); hangError != nil {
		return nil, hangError
	}
	if task.currentStatus() == containerd.Stopped {
		ended := make(chan containerd.ExitStatus, 1)
		ended <- containerd.ExitStatus{}
		return ended, nil
	}
	return task.exit, nil
}

// Kill records the signal and ends the process unless it ignores it.
func (task *fakeTask) Kill(ctx context.Context, sent syscall.Signal, _ ...containerd.KillOpts) error {
	task.container.owner.noteWrite(ctx)
	if task.hangsOn[sent] {
		<-ctx.Done()
		return ctx.Err()
	}
	if task.refuses[sent] {
		return errFakeContainerd
	}
	if hangError := task.container.shimCall(ctx, failKill); hangError != nil {
		return hangError
	}
	if killError := task.container.owner.failure(failKill); killError != nil {
		return killError
	}
	task.container.owner.mutex.Lock()
	defer task.container.owner.mutex.Unlock()
	if task.status == containerd.Stopped {
		return errdefs.ErrNotFound
	}
	task.signals = append(task.signals, sent)
	if !task.ignores[sent] {
		task.status = containerd.Stopped
		task.exit <- containerd.ExitStatus{}
	}
	return nil
}

// Delete removes the task of an ended process, after running the options as containerd does.
func (task *fakeTask) Delete(ctx context.Context, options ...containerd.ProcessDeleteOpts) (*containerd.ExitStatus, error) {
	task.container.owner.noteWrite(ctx)
	if machine := task.container.machine; machine != nil && machine.stall(ctx, "task-delete") {
		return nil, context.DeadlineExceeded
	}
	for _, option := range options {
		if optionError := option(ctx, task); optionError != nil {
			return nil, optionError
		}
	}
	if hangError := task.container.shimCall(ctx, failTaskDelete); hangError != nil {
		return nil, hangError
	}
	if deleteError := task.container.owner.failure(failTaskDelete); deleteError != nil {
		return nil, deleteError
	}
	task.container.owner.mutex.Lock()
	defer task.container.owner.mutex.Unlock()
	if task.status != containerd.Stopped {
		return nil, errors.New("task must be stopped before deletion")
	}
	task.container.task = nil
	return &containerd.ExitStatus{}, nil
}

// hang makes a step block until the call's context ends, or answer again.
func (fake *fakeContainerd) hang(step string, hanging bool) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.hanging[step] = hanging
}

// hangOn blocks like a call that never returns, when the step is to hang.
func (fake *fakeContainerd) hangOn(ctx context.Context, step string) error {
	fake.mutex.Lock()
	hanging := fake.hanging[step]
	fake.mutex.Unlock()
	if !hanging {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

// shimCall blocks when the step hangs or the container's shim is frozen.
func (container *fakeContainer) shimCall(ctx context.Context, step string) error {
	if container.frozen {
		<-ctx.Done()
		return ctx.Err()
	}
	return container.owner.hangOn(ctx, step)
}

// containerKey is the fake's map key: the name in the own namespace, else namespace and name.
func containerKey(namespace string, name string) string {
	if namespace == containerdNamespace {
		return name
	}
	return namespace + "/" + name
}
