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
	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/pkg/cio"
	"github.com/containerd/containerd/v2/pkg/filters"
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
)

// fakeContainerd is a containerd holding containers in memory; only what stop, status and mounts use.
type fakeContainerd struct {
	mutex      sync.Mutex
	containers map[string]*fakeContainer // containers by name
	failures   map[string]bool           // failures names the steps that return an error
}

// newFakeContainerd returns an empty fake and a runtime that talks to it.
func newFakeContainerd() (*fakeContainerd, *ContainerdRuntime) {
	fake := &fakeContainerd{containers: make(map[string]*fakeContainer), failures: make(map[string]bool)}
	return fake, &ContainerdRuntime{containerStore: fake, killWaitTimeout: 20 * time.Millisecond,
		trackedContainers: make(map[string]string), instanceHostPorts: make(map[string]map[int]int),
		containerCNIStates: make(map[string]*containerNetworkState)}
}

// add puts a running container of an instance with the host paths mounted.
func (fake *fakeContainerd) add(instanceID string, hostPaths ...string) *fakeContainer {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	container := &fakeContainer{owner: fake, name: "cca-" + instanceID, instanceID: instanceID, hostPaths: hostPaths}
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
func (fake *fakeContainerd) Containers(_ context.Context, expressions ...string) ([]containerd.Container, error) {
	if listError := fake.failure(failList); listError != nil {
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
		if len(expressions) == 0 || matches {
			containers = append(containers, container)
		}
	}
	return containers, nil
}

// fakeContainer is one container; methods it does not override panic.
type fakeContainer struct {
	containerd.Container
	owner      *fakeContainerd // owner is the fake containerd holding it
	name       string          // name is the container ID
	instanceID string          // instanceID is the CCattler label
	hostPaths  []string        // hostPaths are the bind mount sources
	task       *fakeTask       // task is nil when the container has none
	stopSignal string          // stopSignal is the image's stop signal
	lingers    bool            // lingers makes a delete report success and keep the container
}

// ID returns the container's name.
func (container *fakeContainer) ID() string { return container.name }

// Labels returns the instance label.
func (container *fakeContainer) Labels(context.Context) (map[string]string, error) {
	return map[string]string{containerLabelInstanceID: container.instanceID}, nil
}

// Task returns the task, or not found.
func (container *fakeContainer) Task(context.Context, cio.Attach) (containerd.Task, error) {
	if lookupError := container.owner.failure(failTaskLookup); lookupError != nil {
		return nil, lookupError
	}
	if container.task == nil {
		return nil, errdefs.ErrNotFound
	}
	return container.task, nil
}

// Delete removes the container.
func (container *fakeContainer) Delete(context.Context, ...containerd.DeleteOpts) error {
	if deleteError := container.owner.failure(failContainerDelete); deleteError != nil {
		return deleteError
	}
	if container.lingers {
		return nil
	}
	container.owner.mutex.Lock()
	defer container.owner.mutex.Unlock()
	delete(container.owner.containers, container.name)
	return nil
}

// Spec returns the specification with the bind mounts.
func (container *fakeContainer) Spec(context.Context) (*oci.Spec, error) {
	containerSpec := &oci.Spec{Mounts: []specs.Mount{{Type: "proc", Source: "proc", Destination: "/proc"}}}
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
	container *fakeContainer             // container owns the task
	status    containerd.ProcessStatus   // status is what containerd reports
	exit      chan containerd.ExitStatus // exit receives the end of the process
	ignores   map[syscall.Signal]bool    // ignores names signals that do not end the process
	signals   []syscall.Signal           // signals records what was sent
}

// Pid returns a fixed process ID.
func (task *fakeTask) Pid() uint32 { return 1 }

// Status returns the task's status.
func (task *fakeTask) Status(context.Context) (containerd.Status, error) {
	return containerd.Status{Status: task.status}, nil
}

// Wait returns the exit channel.
func (task *fakeTask) Wait(context.Context) (<-chan containerd.ExitStatus, error) {
	if task.status == containerd.Stopped {
		ended := make(chan containerd.ExitStatus, 1)
		ended <- containerd.ExitStatus{}
		return ended, nil
	}
	return task.exit, nil
}

// Kill records the signal and ends the process unless it ignores it.
func (task *fakeTask) Kill(_ context.Context, sent syscall.Signal, _ ...containerd.KillOpts) error {
	if killError := task.container.owner.failure(failKill); killError != nil {
		return killError
	}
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

// Delete removes the task of an ended process.
func (task *fakeTask) Delete(context.Context, ...containerd.ProcessDeleteOpts) (*containerd.ExitStatus, error) {
	if deleteError := task.container.owner.failure(failTaskDelete); deleteError != nil {
		return nil, deleteError
	}
	if task.status != containerd.Stopped {
		return nil, errors.New("task must be stopped before deletion")
	}
	task.container.task = nil
	return &containerd.ExitStatus{}, nil
}
