// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

//go:build linux

// leftover_linux_test.go judges leftovers made with the real runc (M374). It needs root, runc and cgroups, and a
// static test binary, which serves as the workload: CGO_ENABLED=0 go test -c ./runtime. The check of the durable
// writes at the end needs none of that.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"
)

// workloadVariable tells the test binary to be a container's workload: "wait" or "exit".
const workloadVariable = "CCATTLER_TEST_WORKLOAD"

// TestRuncWorkloadProcess is not a test of its own: it is the workload of the containers below.
func TestRuncWorkloadProcess(t *testing.T) {
	switch os.Getenv(workloadVariable) {
	case "wait":
		<-time.After(time.Minute)
	case "":
		t.Skip("only run as a container's workload")
	}
}

// realLeftover is one container made with runc, and a runtime that judges it with the real readings.
type realLeftover struct {
	runtime *ContainerdRuntime // runtime has a fake containerd that knows no container.
	spec    Spec               // spec is the instance's.
	name    string             // name is the container's.
	volume  string             // volume is the directory it mounts.
	mark    startMark          // mark is the one written for it.
}

// runc runs runc on the state directory containerd uses; its output is not waited on.
func (container *realLeftover) runc(t *testing.T, arguments ...string) {
	t.Helper()
	command := exec.Command("runc", append([]string{"--root", runcStateDirectory}, arguments...)...) // #nosec G204
	if runError := command.Run(); runError != nil {
		t.Fatalf("runc %v: %v", arguments, runError)
	}
}

// writeBundle writes a bundle whose workload is this test binary.
func writeBundle(t *testing.T, container *realLeftover, netnsPath string, mode string, attempt string) string {
	t.Helper()
	bundle := t.TempDir()
	rootfs := filepath.Join(bundle, "rootfs")
	binary, readError := os.ReadFile("/proc/self/exe")
	if joined := errors.Join(readError, os.MkdirAll(rootfs, 0o750)); joined != nil {
		t.Fatal(joined)
	}
	if writeError := os.WriteFile(filepath.Join(rootfs, "workload"), binary, 0o755); writeError != nil { // #nosec G306 G703 — a test directory
		t.Fatal(writeError)
	}
	specCommand := exec.Command("runc", "spec", "--bundle", bundle) // #nosec G204
	if specError := specCommand.Run(); specError != nil {
		t.Fatalf("runc spec: %v", specError)
	}
	configPath := filepath.Join(bundle, "config.json")
	content, _ := os.ReadFile(configPath) // #nosec G304
	var config map[string]any
	if decodeError := json.Unmarshal(content, &config); decodeError != nil {
		t.Fatal(decodeError)
	}
	process := config["process"].(map[string]any)
	process["terminal"], process["args"] = false, []string{"/workload", "-test.run=^TestRuncWorkloadProcess$"}
	process["env"] = []string{workloadVariable + "=" + mode}
	config["annotations"] = map[string]string{startAttemptAnnotation: attempt}
	config["mounts"] = append(config["mounts"].([]any), map[string]any{"destination": "/data", "type": "bind",
		"source": container.volume, "options": []string{"rbind", "rw"}})
	linux := config["linux"].(map[string]any)
	linux["cgroupsPath"] = "/" + containerdNamespace + "/" + container.name
	namespaces := slices.DeleteFunc(linux["namespaces"].([]any), func(namespace any) bool {
		return namespace.(map[string]any)["type"] == "network"
	})
	linux["namespaces"] = append(namespaces, map[string]any{"type": "network", "path": netnsPath})
	content, _ = json.Marshal(config)
	if writeError := os.WriteFile(configPath, content, 0o600); writeError != nil {
		t.Fatal(writeError)
	}
	return bundle
}

// newRealLeftover creates, and with a mode other than "" starts, a container of an instance with its network
// namespace, record and mark. annotated is the number the container carries, "" the mark's.
func newRealLeftover(t *testing.T, instanceID string, mode string, annotated string) *realLeftover {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	if _, lookError := exec.LookPath("runc"); lookError != nil {
		t.Skip("needs runc")
	}
	directory := t.TempDir()
	_, containerdRuntime := newFakeContainerd()
	containerdRuntime.creator = newFakeMachine(t) // has no snapshot: containerd is not part of this test
	containerdRuntime.networkName, containerdRuntime.networkCIDR = fakeNetworkName, fakeSubnet
	containerdRuntime.host = newMachineNetworkHost()
	containerdRuntime.host.recordDirectory = filepath.Join(directory, "records")
	containerdRuntime.host.lockDirectory = filepath.Join(directory, "lock")
	containerdRuntime.host.startDirectory = filepath.Join(directory, "starts")
	containerdRuntime.host.namespaceDirectory = filepath.Join(directory, "netns")
	containerdRuntime.host.reservationDirectory = filepath.Join(directory, "networks")
	containerdRuntime.host.attachmentDirectory = filepath.Join(directory, "results")
	containerdRuntime.host.now = func() time.Time { return time.Now().Add(leftoverMinimumAge + time.Second) }
	container := &realLeftover{runtime: containerdRuntime, spec: Spec{ID: instanceID, ServiceName: "m374test"},
		volume: filepath.Join(directory, "volume")}
	container.name = buildContainerName(container.spec.ServiceName, instanceID)
	container.spec.VolumeMounts = map[string]string{container.volume: "/data"}
	netnsPath := containerdRuntime.namespacePath(instanceID)
	mark, markError := newStartMark(container.spec)
	container.mark = mark
	if joined := errors.Join(markError, os.MkdirAll(container.volume, 0o700), createNetworkNamespace(netnsPath),
		containerdRuntime.writeNetworkRecord(instanceID, recordedAddress{}), containerdRuntime.writeStartMark(mark)); joined != nil {
		t.Fatal(joined)
	}
	t.Cleanup(func() {
		_ = exec.Command("runc", "--root", runcStateDirectory, "delete", "--force", container.name).Run() // #nosec G204
		_ = deleteNetworkNamespace(netnsPath)
	})
	attempt := mark.Attempt
	if annotated != "" {
		attempt = annotated
	}
	container.runc(t, "create", "--bundle", writeBundle(t, container, netnsPath, mode, attempt), container.name)
	if mode != "" {
		container.runc(t, "start", container.name)
	}
	return container
}

// TestRealRuncLeftover: a container created and not started is recognised and removed; a running one, one that
// ran and ended, and one of another attempt are kept.
func TestRealRuncLeftover(t *testing.T) {
	cases := map[string]struct {
		mode      string // mode is the workload's, "" for a container that is not started.
		annotated string // annotated is another attempt number than the mark's, "" for the mark's.
		withdrawn bool   // withdrawn removes the mark, as a start does before the workload.
		removed   bool   // removed is whether the leftover is removed.
	}{
		"created":         {removed: true},
		"running":         {mode: "wait"},
		"ran and ended":   {mode: "exit", withdrawn: true},
		"another attempt": {annotated: "00000000000000000000000000000000"},
	}
	index := 0
	for name, testCase := range cases {
		index++
		t.Run(name, func(t *testing.T) {
			container := newRealLeftover(t, fmt.Sprintf("m374real%d", index), testCase.mode, testCase.annotated)
			if testCase.mode == "exit" {
				<-time.After(2 * time.Second) // the workload ends on its own
			}
			if testCase.withdrawn {
				if withdrawError := container.runtime.withdrawStartMark(container.spec.ID); withdrawError != nil {
					t.Fatal(withdrawError)
				}
			}
			assertRealReadings(t, container, testCase.mode)
			startError := container.runtime.clearBeforeStart(context.Background(), container.spec)
			state, stateError := container.runtime.readLeftoverState(context.Background(), container.name)
			t.Logf("start: %v; state afterwards: %+v", startError, state)
			if stateError != nil || (startError == nil) != testCase.removed || state.gone() != testCase.removed {
				t.Errorf("start %v, gone %v, error %v; want removed %v", startError, state.gone(), stateError, testCase.removed)
			}
		})
	}
}

// assertRealReadings fails unless runc and the kernel say of the container what the judgement relies on.
func assertRealReadings(t *testing.T, container *realLeftover, mode string) {
	t.Helper()
	state, stateError := container.runtime.readLeftoverState(context.Background(), container.name)
	if stateError != nil || !state.recorded {
		t.Fatalf("state %+v, error %v", state, stateError)
	}
	t.Logf("runc: %+v; cgroup processes %v", state.record, state.processes)
	if state.record.netnsPath != container.runtime.namespacePath(container.spec.ID) || state.record.attempt == "" ||
		!slices.Equal(state.record.hostPaths, []string{container.volume}) {
		t.Errorf("record %+v", state.record)
	}
	if mode == "exit" {
		return
	}
	isInit, initError := container.runtime.host.leftovers.isRuntimeInit(state.record.pid)
	mounted, mountError := container.runtime.host.leftovers.mountedElsewhere(context.Background(), []string{container.volume})
	if initError != nil || isInit != (mode == "") || mountError != nil || len(mounted) != 1 {
		t.Errorf("runc init %v (%v), mounted %v (%v)", isInit, initError, mounted, mountError)
	}
}

// TestMachineWritesMarksDurably: production writes a mark with the function that syncs it and syncs its removal,
// and that sync asks the kernel: Linux refuses it for /dev/null, which a sync left out would not notice.
func TestMachineWritesMarksDurably(t *testing.T) {
	host := newMachineNetworkHost()
	if reflect.ValueOf(host.writeMark).Pointer() != reflect.ValueOf(writeFileDurably).Pointer() {
		t.Error("marks are not written with writeFileDurably")
	}
	if syncError := host.syncDirectory(os.DevNull); !errors.Is(syncError, syscall.EINVAL) {
		t.Errorf("sync of %s: %v; want the kernel's refusal", os.DevNull, syncError)
	}
	if syncError := host.syncDirectory(t.TempDir()); syncError != nil {
		t.Errorf("sync of a directory: %v", syncError)
	}
}
