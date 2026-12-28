// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_reading_test.go: one report or call asks which directories are exclusive volumes' once and reads the
// mount tables once, however many containers it judges, and judges each from that reading (M374 D4).
package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// readingCounts counts what one runtime asks of the store and of the mount tables.
type readingCounts struct {
	filtered    int  // filtered counts the questions which directories are exclusive volumes'.
	mounts      int  // mounts counts the readings of the mount tables.
	filterFails bool // filterFails has the question fail.
}

// countingRuntime returns a runtime whose questions are counted; directories under /shared are not exclusive.
func countingRuntime(machine *fakeMachine) (*ContainerdRuntime, *readingCounts) {
	containerdRuntime, counts := machine.newRuntime(), &readingCounts{}
	containerdRuntime.SetExclusivePathFilter(func(_ context.Context, hostPaths []string) ([]string, error) {
		counts.filtered++
		if counts.filterFails {
			return nil, errors.New("the volume records cannot be read")
		}
		return slices.DeleteFunc(slices.Clone(hostPaths), func(path string) bool {
			return strings.HasPrefix(path, "/shared/")
		}), nil
	})
	read := containerdRuntime.host.leftovers.mountedElsewhere
	containerdRuntime.host.leftovers.mountedElsewhere = func(ctx context.Context, hostPaths []string) ([]string, error) {
		counts.mounts++
		return read(ctx, hostPaths)
	}
	return containerdRuntime, counts
}

// addTaskless gives containerd a container of the instance that has no task.
func addTaskless(machine *fakeMachine, instanceID string, hostPaths ...string) {
	machine.store.add(instanceID, hostPaths...).task = nil
}

// forgetMarked leaves a mark with a volume and no container, as a killed start does.
func forgetMarked(t *testing.T, containerdRuntime *ContainerdRuntime, instanceID string, hostPath string) {
	t.Helper()
	mark, markError := newStartMark(Spec{ID: instanceID, ServiceName: "web"})
	if markError != nil {
		t.Fatal(markError)
	}
	mark.HostPaths = []string{hostPath}
	if writeError := containerdRuntime.writeStartMark(mark); writeError != nil {
		t.Fatal(writeError)
	}
}

// stillInUse names the instances whose report does not say that the process is gone.
func stillInUse(t *testing.T, containerdRuntime *ContainerdRuntime) []string {
	t.Helper()
	reports, reportError := containerdRuntime.ContainerMounts(context.Background())
	if reportError != nil {
		t.Fatal(reportError)
	}
	var inUse []string
	for _, report := range reports {
		if !report.ProcessGone {
			inUse = append(inUse, report.ContainerName)
		}
	}
	slices.Sort(inUse)
	return inUse
}

// TestMountReportReadsOnce: many containers without a task and several forgotten ones cost one question and one
// reading, and a mounted directory keeps only its own container.
func TestMountReportReadsOnce(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime, counts := countingRuntime(machine)
	for number := range 200 {
		addTaskless(machine, fmt.Sprintf("web-%d", number), fmt.Sprintf("/volumes/%d", number))
	}
	forgetMarked(t, containerdRuntime, "web-901", "/volumes/901")
	forgetMarked(t, containerdRuntime, "web-902", "/volumes/902")
	machine.Mount("/volumes/7", true)
	machine.Mount("/volumes/902", true)
	want := []string{"cca-web-7", "web-web-902"}
	for call := 1; call <= 2; call++ {
		if inUse := stillInUse(t, containerdRuntime); !slices.Equal(inUse, want) {
			t.Fatalf("in use: %v, want %v", inUse, want)
		}
		if counts.filtered != call || counts.mounts != call {
			t.Fatalf("after report %d: %d questions, %d readings", call, counts.filtered, counts.mounts)
		}
	}
}

// TestListReadsOnce: several forgotten containers cost List one question and one reading.
func TestListReadsOnce(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime, counts := countingRuntime(machine)
	for number := range 5 {
		forgetMarked(t, containerdRuntime, fmt.Sprintf("web-%d", number), fmt.Sprintf("/volumes/%d", number))
	}
	machine.Mount("/volumes/1", true)
	machine.Mount("/volumes/3", true)
	statuses, listError := containerdRuntime.List(context.Background())
	if listError != nil {
		t.Fatal(listError)
	}
	var listed []string
	for _, status := range statuses {
		listed = append(listed, status.ID)
	}
	slices.Sort(listed)
	if !slices.Equal(listed, []string{"web-1", "web-3"}) || counts.filtered != 1 || counts.mounts != 1 {
		t.Errorf("listed %v, %d questions, %d readings", listed, counts.filtered, counts.mounts)
	}
}

// TestFailedReadingKeepsTheDependent: what a failed reading leaves unknown is in use; a container without an
// exclusive volume does not depend on the mount tables, one without directories on neither.
func TestFailedReadingKeepsTheDependent(t *testing.T) {
	cases := map[string]struct {
		arrange func(machine *fakeMachine, counts *readingCounts) // arrange makes one reading fail.
		want    []string                                          // want are the containers in use.
	}{
		"the mount tables": {func(machine *fakeMachine, _ *readingCounts) { machine.Unreadable(unreadableMounts, true) },
			[]string{"cca-web-1", "cca-web-2"}},
		"the volume records": {func(_ *fakeMachine, counts *readingCounts) { counts.filterFails = true },
			[]string{"cca-web-1", "cca-web-2", "cca-web-3"}},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			containerdRuntime, counts := countingRuntime(machine)
			addTaskless(machine, "web-1", "/volumes/1")
			addTaskless(machine, "web-2", "/volumes/2", "/shared/2")
			addTaskless(machine, "web-3", "/shared/3")
			addTaskless(machine, "web-4")
			testCase.arrange(machine, counts)
			if inUse := stillInUse(t, containerdRuntime); !slices.Equal(inUse, testCase.want) {
				t.Errorf("in use: %v, want %v", inUse, testCase.want)
			}
			if counts.filtered > 1 || counts.mounts > 1 {
				t.Errorf("%d questions, %d readings", counts.filtered, counts.mounts)
			}
		})
	}
}
