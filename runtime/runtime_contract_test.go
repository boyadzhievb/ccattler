// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// contractHostPath is the mounted host path of the contract's container.
const contractHostPath = "/volumes/contract"

// contractSubject is one runtime holding the container "contract-1", with the faults it can be given.
type contractSubject struct {
	runtime Runtime
	exit    func()     // exit ends the container's process without removing it
	silence func(bool) // silence makes the backend answer nothing; nil for a runtime that asks no one
	refuse  func(bool) // refuse makes the removal fail; nil for a runtime that cannot refuse
}

// contractInstanceID is the container every contract case works on.
const contractInstanceID = "contract-1"

// startContract starts the contract container through the runtime itself.
func startContract(t *testing.T, subject Runtime) {
	t.Helper()
	spec := testSpec(contractInstanceID)
	spec.VolumeMounts = map[string]string{contractHostPath: "/data"}
	if startError := subject.Start(context.Background(), spec); startError != nil {
		t.Fatalf("start: %v", startError)
	}
	t.Cleanup(func() { _ = subject.Stop(context.Background(), contractInstanceID) })
}

// simulatorContract returns the simulator with a running container.
func simulatorContract(t *testing.T) contractSubject {
	simulator := NewSimulatorRuntime()
	startContract(t, simulator)
	return contractSubject{runtime: simulator, exit: func() { simulator.KillWorkload(contractInstanceID, 1, "ended") }}
}

// contractSubjects builds a subject per backend; every entry of Backends() needs one.
var contractSubjects = map[Backend]func(t *testing.T) contractSubject{
	BackendProcess: func(t *testing.T) contractSubject {
		processRuntime := NewProcessRuntime()
		startContract(t, processRuntime)
		return contractSubject{runtime: processRuntime, exit: func() {
			process := processRuntime.processes[contractInstanceID]
			_ = process.command.Process.Kill()
			<-process.completionSignal
		}}
	},
	BackendContainer:  nerdctlContract,
	BackendContainerd: containerdContract,
}

// containerdContract returns the containerd runtime over a fake containerd holding the container.
func containerdContract(_ *testing.T) contractSubject {
	fake, subject := newFakeContainerd()
	container := fake.add(contractInstanceID, contractHostPath)
	return contractSubject{runtime: subject,
		exit:    func() { container.task.status = "stopped" },
		silence: func(silent bool) { fake.fail(failList, silent) },
		refuse:  func(refusing bool) { fake.fail(failContainerDelete, refusing) },
	}
}

// contractNerdctlScript keeps one file per container in the state directory named by its own directory.
const contractNerdctlScript = `#!/bin/sh
state="$(dirname "$0")/state"
[ -e "$(dirname "$0")/silent" ] && { echo "cannot connect" >&2; exit 1; }
[ "$1" = --namespace ] && shift 2
case "$1" in
namespace) echo default ;;
ps) for container in $(ls "$state"); do printf '%s\t"contract"\t""\n' "$container"; done ;;
container)
  [ -e "$state/$5" ] || { echo "no such container" >&2; exit 1; }
  process=running; [ "$(cat "$state/$5")" = running ] || process=stopped
  printf '[{"ID":"%s","Spec":{"mounts":[{"source":"/volumes/contract","type":"bind"}]},"Process":{"Status":{"Status":"%s"}}}]\n' "$5" "$process" ;;
inspect)
  [ -e "$state/$4" ] || { echo "no such container" >&2; exit 1; }
  status=$(cat "$state/$4")
  running=false; [ "$status" = running ] && running=true
  case "$3" in
  "{{.State.Running}}") echo "$running" ;;
  *) echo "$running|10.0.0.2|0" ;;
  esac ;;
stop) [ -e "$(dirname "$0")/refuse" ] && { echo "refused" >&2; exit 1; }; echo exited > "$state/$4" ;;
rm) [ -e "$(dirname "$0")/refuse" ] && { echo "refused" >&2; exit 1; }; rm -f "$state/$3" ;;
esac
`

// nerdctlContract returns the nerdctl runtime over a shell script that keeps the containers as files.
func nerdctlContract(t *testing.T) contractSubject {
	directory := t.TempDir()
	containerID := strings.Repeat("c", 64)
	scriptPath := filepath.Join(directory, "nerdctl")
	stateFile := filepath.Join(directory, "state", containerID)
	if setupError := errors.Join(os.Mkdir(filepath.Join(directory, "state"), 0o700),
		os.WriteFile(scriptPath, []byte(contractNerdctlScript), 0o700), //nolint:gosec // the test's own script
		os.WriteFile(stateFile, []byte("running"), 0o600)); setupError != nil {
		t.Fatal(setupError)
	}
	subject := NewContainerRuntime()
	subject.containerCommand = scriptPath
	subject.containerIDs[contractInstanceID] = containerID

	toggle := func(name string) func(bool) {
		return func(present bool) {
			var toggleError error
			if present {
				toggleError = os.WriteFile(filepath.Join(directory, name), nil, 0o600)
			} else {
				toggleError = os.Remove(filepath.Join(directory, name))
			}
			if toggleError != nil {
				t.Fatal(toggleError)
			}
		}
	}
	return contractSubject{runtime: subject, silence: toggle("silent"), refuse: toggle("refuse"),
		exit: func() {
			if writeError := os.WriteFile(stateFile, []byte("exited"), 0o600); writeError != nil {
				t.Fatal(writeError)
			}
		}}
}

// mountReport returns the contract container's mount report, failing when the runtime cannot answer.
func mountReport(t *testing.T, subject Runtime) (ContainerMounts, bool) {
	t.Helper()
	reports, reportError := subject.ContainerMounts(context.Background())
	if reportError != nil {
		t.Fatalf("mounts: %v", reportError)
	}
	index := slices.IndexFunc(reports, func(report ContainerMounts) bool { return slices.Contains(report.HostPaths, contractHostPath) })
	if index < 0 {
		return ContainerMounts{}, false
	}
	return reports[index], true
}

// assertStillThere fails unless the runtime reports the container with its mount.
func assertStillThere(t *testing.T, subject Runtime) {
	t.Helper()
	if _, found := mountReport(t, subject); !found {
		t.Error("the container is no longer reported")
	}
	if _, statusError := subject.Status(context.Background(), contractInstanceID); statusError != nil {
		t.Errorf("status: %v", statusError)
	}
}

// runtimeContract checks what a volume's safety depends on: mounts, exit and confirmed stop (M358).
func runtimeContract(t *testing.T, build func(t *testing.T) contractSubject) {
	testContext := context.Background()
	t.Run("running_container_reports_its_mount", func(t *testing.T) {
		subject := build(t)
		if report, found := mountReport(t, subject.runtime); !found || report.ProcessGone {
			t.Errorf("report %+v found=%v, want the mount of a running container", report, found)
		}
	})
	t.Run("exited_container_stays_reported_as_exited", func(t *testing.T) {
		subject := build(t)
		subject.exit()
		if report, found := mountReport(t, subject.runtime); !found || !report.ProcessGone {
			t.Errorf("report %+v found=%v, want an exited container", report, found)
		}
	})
	t.Run("stopped_container_is_gone", func(t *testing.T) {
		subject := build(t)
		for attempt := range 2 {
			if stopError := subject.runtime.Stop(testContext, contractInstanceID); stopError != nil {
				t.Fatalf("stop %d: %v", attempt, stopError)
			}
		}
		if _, found := mountReport(t, subject.runtime); found {
			t.Error("the stopped container is still reported")
		}
		if _, statusError := subject.runtime.Status(testContext, contractInstanceID); !errors.Is(statusError, ErrNotFound) {
			t.Errorf("status error %v, want ErrNotFound", statusError)
		}
	})
	t.Run("unanswered_is_never_gone", func(t *testing.T) {
		subject := build(t)
		if subject.silence == nil {
			t.Skip("this runtime holds its workloads itself and asks no one")
		}
		subject.silence(true)
		if stopError := subject.runtime.Stop(testContext, contractInstanceID); stopError == nil {
			t.Error("stop succeeded without an answer")
		}
		if _, statusError := subject.runtime.Status(testContext, contractInstanceID); statusError == nil || errors.Is(statusError, ErrNotFound) {
			t.Errorf("status error %v, want one that is not ErrNotFound", statusError)
		}
		if reports, reportError := subject.runtime.ContainerMounts(testContext); reportError == nil {
			t.Errorf("mounts %v without an error", reports)
		}
		subject.silence(false)
		assertStillThere(t, subject.runtime)
	})
	t.Run("refused_removal_is_a_failed_stop", func(t *testing.T) {
		subject := build(t)
		if subject.refuse == nil {
			t.Skip("this runtime cannot refuse a removal")
		}
		subject.refuse(true)
		if stopError := subject.runtime.Stop(testContext, contractInstanceID); stopError == nil {
			t.Error("stop succeeded although the container stays")
		}
		assertStillThere(t, subject.runtime)
		subject.refuse(false)
		if stopError := subject.runtime.Stop(testContext, contractInstanceID); stopError != nil {
			t.Errorf("stop after the refusal ended: %v", stopError)
		}
	})
}

// TestRuntimeStopAndMountContract runs the contract against every runtime production can select.
func TestRuntimeStopAndMountContract(t *testing.T) {
	t.Run("simulator", func(t *testing.T) { runtimeContract(t, simulatorContract) })
	for _, backend := range Backends() {
		t.Run(string(backend), func(t *testing.T) {
			build, covered := contractSubjects[backend]
			if !covered {
				t.Fatalf("backend %q has no contract subject", backend)
			}
			runtimeContract(t, build)
		})
	}
}

// TestEveryRuntimeConstructorIsUnderContract fails when a runtime is added without a contract entry.
func TestEveryRuntimeConstructorIsUnderContract(t *testing.T) {
	sourceFiles, globError := filepath.Glob("*.go")
	if globError != nil {
		t.Fatal(globError)
	}
	constructorPattern := regexp.MustCompile(`(?m)^func (New\w*Runtime)\(`)
	var constructors []string
	for _, sourceFile := range sourceFiles {
		source, readError := os.ReadFile(sourceFile) //nolint:gosec // the package's own sources
		if readError != nil {
			t.Fatal(readError)
		}
		for _, match := range constructorPattern.FindAllStringSubmatch(string(source), -1) {
			constructors = append(constructors, match[1])
		}
	}
	slices.Sort(constructors)
	covered := []string{"NewContainerRuntime", "NewContainerdRuntime", "NewProcessRuntime", "NewSimulatorRuntime"}
	if !slices.Equal(constructors, covered) {
		t.Errorf("runtime constructors %v, the contract covers %v", constructors, covered)
	}
}

// TestNerdctlMountReportNeedsMounts: an inspection that does not tell its mounts is unreadable; "no mounts" is
// not, and only a stopped process is gone.
func TestNerdctlMountReportNeedsMounts(t *testing.T) {
	for _, testCase := range []struct {
		output      string // output is the native inspection of one container.
		unreadable  bool   // unreadable means the report must say it cannot tell.
		processGone bool   // processGone is what the report must say about the process.
	}{
		{output: `{"Spec":{"mounts":[]}}`},
		{output: `{"Spec":{"mounts":[]},"Process":{"Status":{"Status":"paused"}}}`},
		{output: `{"Spec":{"mounts":[]},"Process":{"Status":{"Status":"stopped"}}}`, processGone: true},
		{output: `{"Spec":{}}`, unreadable: true},
		{output: `{}`, unreadable: true},
	} {
		var inspected nativeContainer
		if decodeError := json.Unmarshal([]byte(testCase.output), &inspected); decodeError != nil {
			t.Fatal(decodeError)
		}
		report, readError := mountsOfInspection(inspected, nil)
		if report.Unreadable != testCase.unreadable || (readError != nil) != testCase.unreadable || report.ProcessGone != testCase.processGone {
			t.Errorf("%s: report %+v, error %v", testCase.output, report, readError)
		}
	}
}
