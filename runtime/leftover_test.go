// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// leftover_test.go tests what a stop during a container start, and a kill of the agent there, leave behind, and
// when it is removed (M374).
package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
)

// webName is the container name of an instance of the service web.
func webName(instanceID string) string { return buildContainerName("web", instanceID) }

// settled is an age above the one a leftover must have before it is judged.
const settled = leftoverMinimumAge + time.Second

// interrupted is a machine on which the start of web-a was interrupted, long enough ago to be judged.
func interrupted(t *testing.T) *fakeMachine {
	t.Helper()
	machine := newFakeMachine(t)
	machine.interrupt(networkTestSpec("web-a"))
	machine.advance(settled)
	if machine.leftoverOf(webName("web-a")) == nil {
		t.Fatal("the interrupted start left no leftover")
	}
	return machine
}

// assertWaits fails unless the start waits: no failure of the instance, nothing removed, the leftover kept.
func assertWaits(t *testing.T, machine *fakeMachine, containerdRuntime *ContainerdRuntime) {
	t.Helper()
	startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
	var waiting *StartError
	if !errors.As(startError, &waiting) || waiting.PreviousContainer == "" || waiting.ProcessFailed {
		t.Fatalf("start: %v; want one that waits", startError)
	}
	if machine.removalCount() != 0 {
		t.Fatalf("runc delete was asked %d times", machine.removalCount())
	}
}

// TestStartRemovesStateOfDeadLeftover: the process of the leftover has ended and runc's state is left: the state
// is removed first and the start succeeds.
func TestStartRemovesStateOfDeadLeftover(t *testing.T) {
	machine := interrupted(t)
	machine.change(func() {
		left := machine.left[webName("web-a")]
		left.alive, left.record.status, left.record.pid = false, runtimeStopped, 0
	})
	mustStart(t, machine.newRuntime(), "web-a")
	if machine.removalCount() != 1 || machine.leftoverOf(webName("web-a")) != nil {
		t.Errorf("removals %d", machine.removalCount())
	}
	assertHolds(t, machine, "web-a", runningHoldings...)
}

// TestFailedLeftoverRemovalWaits: a leftover that cannot be removed keeps its instance waiting, others start,
// and the removal is tried again after the usual pause.
func TestFailedLeftoverRemovalWaits(t *testing.T) {
	machine := interrupted(t)
	machine.change(func() { machine.removeFails = true })
	containerdRuntime := machine.newRuntime()
	var waiting *StartError
	for range 3 {
		startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a"))
		if !errors.As(startError, &waiting) || waiting.PreviousContainer == "" {
			t.Fatalf("start: %v; want one that waits", startError)
		}
	}
	if machine.removalCount() != 1 {
		t.Errorf("runc delete was asked %d times within one pause", machine.removalCount())
	}
	mustStart(t, containerdRuntime, "web-b")
	machine.change(func() { machine.removeFails = false })
	machine.advance(time.Hour)
	mustStart(t, containerdRuntime, "web-a")
}

// TestMarkIsGoneBeforeWorkloadStarts: the mark is there with the container's number until the start of the
// workload is asked for; an agent killed from then on keeps or adopts the container and ends no process.
func TestMarkIsGoneBeforeWorkloadStarts(t *testing.T) {
	for _, point := range []string{"task-start-asked", "task-start"} {
		t.Run(point, func(t *testing.T) {
			machine := newFakeMachine(t)
			var atCreation startMark
			var annotation string
			var markedAtStart bool
			machine.onStep = func(step string) {
				switch step {
				case "task":
					content, _ := os.ReadFile(machine.markPath("web-a"))
					_ = json.Unmarshal(content, &atCreation)
					annotation = machine.store.containers[webName("web-a")].attempt
				case point:
					markedAtStart = machine.marked("web-a")
				}
			}
			machine.dies = point
			killedStart(t, machine, "web-a")
			machine.onStep = nil
			if atCreation.Attempt == "" || atCreation.Attempt != annotation || atCreation.ContainerName != webName("web-a") {
				t.Errorf("mark at the creation %+v, the container's number %q", atCreation, annotation)
			}
			if markedAtStart || machine.marked("web-a") {
				t.Error("the mark is still there when the workload may have started")
			}
			if point == "task-start-asked" { // as after containerd gave up: the process, and no container
				machine.leaveBehind(machine.store.containers[webName("web-a")])
				machine.forget(webName("web-a"))
				machine.advance(settled)
				assertWaits(t, machine, machine.newRuntime())
				if !machine.Alive(webName("web-a")) {
					t.Error("the process was ended without a mark")
				}
				return
			}
			next := machine.newRuntime()
			if _, listError := next.List(context.Background()); listError != nil {
				t.Fatal(listError)
			}
			mustStart(t, next, "web-a")
			if machine.removalCount() != 0 {
				t.Error("a running container was judged as a leftover")
			}
		})
	}
}

// TestStartNeedsMarkWithdrawn: with a mark that cannot be removed the workload is not started.
func TestStartNeedsMarkWithdrawn(t *testing.T) {
	machine := newFakeMachine(t)
	asked := false
	machine.onStep = func(step string) {
		switch step {
		case "task":
			_ = os.Remove(machine.markPath("web-a"))
			if makeError := os.MkdirAll(filepath.Join(machine.markPath("web-a"), "held"), 0o700); makeError != nil {
				t.Error(makeError)
			}
		case "task-start-asked":
			asked = true
		}
	}
	startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-a"))
	var waiting *StartError
	if asked || !errors.As(startError, &waiting) || waiting.PreviousContainer == "" {
		t.Errorf("workload asked for %v, start error %v; want a start that waits", asked, startError)
	}
}

// unproven is one thing that is not proven about a leftover, and how it goes away.
type unproven struct {
	arrange func(t *testing.T, machine *fakeMachine) // arrange breaks the proof.
	undo    func(t *testing.T, machine *fakeMachine) // undo restores it.
}

// markContent makes the mark's content what the change says, and restores it.
func markContent(change func(*startMark)) unproven {
	var original []byte
	return unproven{
		arrange: func(t *testing.T, machine *fakeMachine) {
			original, _ = os.ReadFile(machine.markPath("web-a"))
			var mark startMark
			if decodeError := json.Unmarshal(original, &mark); decodeError != nil {
				t.Fatal(decodeError)
			}
			change(&mark)
			content, _ := json.Marshal(mark)
			mustWrite(t, machine.markPath("web-a"), string(content))
		},
		undo: func(t *testing.T, machine *fakeMachine) { mustWrite(t, machine.markPath("web-a"), string(original)) },
	}
}

// leftoverChange changes what runc and the kernel say of the leftover, and restores it.
func leftoverChange(change func(*fakeLeftover)) unproven {
	var original fakeLeftover
	return unproven{
		arrange: func(_ *testing.T, machine *fakeMachine) {
			machine.change(func() {
				original = *machine.left[webName("web-a")]
				change(machine.left[webName("web-a")])
			})
		},
		undo: func(_ *testing.T, machine *fakeMachine) {
			machine.change(func() { *machine.left[webName("web-a")] = original })
		},
	}
}

// unreadableReading makes one reading fail.
func unreadableReading(reading string) unproven {
	return unproven{
		arrange: func(_ *testing.T, machine *fakeMachine) {
			machine.change(func() { machine.unreadable[reading] = true })
		},
		undo: func(_ *testing.T, machine *fakeMachine) {
			machine.change(func() { machine.unreadable[reading] = false })
		},
	}
}

// bystander puts another containerd namespace's container into the leftover's network namespace.
var bystander = unproven{
	arrange: func(_ *testing.T, machine *fakeMachine) {
		machine.store.PutIn("k8s.io", "bystander", nil)
		machine.store.containers["k8s.io/bystander"].netnsPath = machine.namespace("web-a")
	},
	undo: func(_ *testing.T, machine *fakeMachine) { machine.store.RemoveIn("k8s.io", "bystander") },
}

// ownContainerWithTask has containerd know the instance's container with a task that is created, not started.
var ownContainerWithTask = unproven{
	arrange: func(_ *testing.T, machine *fakeMachine) {
		container := machine.store.add("web-a")
		delete(machine.store.containers, container.name)
		container.name = webName("web-a")
		container.labels = map[string]string{containerLabelInstanceID: "web-a", containerLabelServiceName: "web"}
		container.task = &fakeTask{container: container, status: containerd.Created, exit: make(chan containerd.ExitStatus, 1)}
		machine.store.containers[container.name] = container
	},
	undo: func(_ *testing.T, machine *fakeMachine) { machine.forget(webName("web-a")) },
}

// runningTaskOfTheStart has containerd say that the marked start's own container runs, while runc's state still
// says created: the readings contradict each other.
var runningTaskOfTheStart = unproven{
	arrange: func(t *testing.T, machine *fakeMachine) {
		ownContainerWithTask.arrange(t, machine)
		container := machine.store.containers[webName("web-a")]
		container.attempt = machine.leftoverOf(webName("web-a")).record.attempt
		container.task.status = containerd.Running
	},
	undo: ownContainerWithTask.undo,
}

// noRecord damages the instance's network record.
var noRecord = func() unproven {
	var original []byte
	path := func(machine *fakeMachine) string { return filepath.Join(machine.root, "records", "web-a.json") }
	return unproven{
		arrange: func(t *testing.T, machine *fakeMachine) {
			original, _ = os.ReadFile(path(machine))
			if removeError := os.Remove(path(machine)); removeError != nil {
				t.Fatal(removeError)
			}
		},
		undo: func(t *testing.T, machine *fakeMachine) { mustWrite(t, path(machine), string(original)) },
	}
}()

// unprovenCases are every single thing that can be missing from the proof.
func unprovenCases() map[string]unproven {
	noMark := markContent(func(*startMark) {})
	arrangeKeep := noMark.arrange
	noMark.arrange = func(t *testing.T, machine *fakeMachine) {
		arrangeKeep(t, machine)
		_ = os.Remove(machine.markPath("web-a"))
	}
	damaged := markContent(func(*startMark) {})
	keep := damaged.arrange
	damaged.arrange = func(t *testing.T, machine *fakeMachine) {
		keep(t, machine)
		mustWrite(t, machine.markPath("web-a"), "{")
	}
	stoppedNoMark := leftoverChange(func(left *fakeLeftover) { left.alive, left.record.status = false, runtimeStopped })
	stoppedArrange, stoppedUndo := stoppedNoMark.arrange, stoppedNoMark.undo
	stoppedNoMark.arrange = func(t *testing.T, machine *fakeMachine) { stoppedArrange(t, machine); noMark.arrange(t, machine) }
	stoppedNoMark.undo = func(t *testing.T, machine *fakeMachine) { noMark.undo(t, machine); stoppedUndo(t, machine) }
	unreadableMark := markContent(func(*startMark) {})
	unreadableKeep := unreadableMark.arrange
	unreadableMark.arrange = func(t *testing.T, machine *fakeMachine) {
		unreadableKeep(t, machine)
		_ = os.Remove(machine.markPath("web-a"))
		if makeError := os.MkdirAll(machine.markPath("web-a"), 0o700); makeError != nil {
			t.Fatal(makeError)
		}
	}
	unreadableUndo := unreadableMark.undo
	unreadableMark.undo = func(t *testing.T, machine *fakeMachine) {
		_ = os.Remove(machine.markPath("web-a"))
		unreadableUndo(t, machine)
	}
	return map[string]unproven{
		"no mark":                         noMark,
		"damaged mark":                    damaged,
		"mark for another container":      markContent(func(mark *startMark) { mark.ContainerName = "web-web-web-a" }),
		"mark of another instance":        markContent(func(mark *startMark) { mark.InstanceID = "web-b" }),
		"container of another start":      leftoverChange(func(left *fakeLeftover) { left.record.attempt = strings.Repeat("0", 32) }),
		"no runtime state":                leftoverChange(func(left *fakeLeftover) { left.stated = false }),
		"runtime state says running":      leftoverChange(func(left *fakeLeftover) { left.record.status = runtimeRunning }),
		"stopped with a live process":     leftoverChange(func(left *fakeLeftover) { left.record.status = runtimeStopped }),
		"stopped without a mark":          stoppedNoMark,
		"another process ID":              leftoverChange(func(left *fakeLeftover) { left.record.pid++ }),
		"not the runtime's init":          leftoverChange(func(left *fakeLeftover) { left.notInit = true }),
		"process outside the cgroup":      leftoverChange(func(left *fakeLeftover) { left.cgroup = false }),
		"a second process":                {arrange: stray(true), undo: stray(false)},
		"another container in namespace":  bystander,
		"own container with a task":       ownContainerWithTask,
		"task runs, runtime says created": runningTaskOfTheStart,
		"no network record":               noRecord,
		"unreadable mark":                 unreadableMark,
		"unreadable containers":           {arrange: listFails(true), undo: listFails(false)},
		"unreadable processes":            unreadableReading(unreadableProcesses),
		"unreadable cgroup":               unreadableReading(unreadableCgroup),
		"unreadable init":                 unreadableReading(unreadableInit),
		"unreadable state":                unreadableReading(unreadableRecord),
	}
}

// stray puts a process of no container into the leftover's namespace, or takes it away.
func stray(present bool) func(*testing.T, *fakeMachine) {
	return func(_ *testing.T, machine *fakeMachine) {
		machine.change(func() { machine.processes[machine.namespace("web-a")] = present })
	}
}

// listFails makes the list of containers fail, or work again.
func listFails(failing bool) func(*testing.T, *fakeMachine) {
	return func(_ *testing.T, machine *fakeMachine) { machine.store.fail(failList, failing) }
}

// TestUnprovenLeftoverIsKept: with any part of the proof missing no process is ended and nothing removed; the
// instance waits, and starts once the cause is gone.
func TestUnprovenLeftoverIsKept(t *testing.T) {
	for name, missing := range unprovenCases() {
		t.Run(name, func(t *testing.T) {
			machine := interrupted(t)
			missing.arrange(t, machine)
			containerdRuntime := machine.newRuntime()
			task, _ := machine.taskOf("web-a")
			assertWaits(t, machine, containerdRuntime)
			if after, signals := machine.taskOf("web-a"); after != task || signals != 0 {
				t.Fatal("the task of containerd's container was ended")
			}
			if machine.leftoverOf(webName("web-a")) == nil {
				t.Fatal("the leftover is gone")
			}
			missing.undo(t, machine)
			machine.advance(time.Hour)
			mustStart(t, containerdRuntime, "web-a")
			if machine.removalCount() != 1 {
				t.Errorf("removals %d", machine.removalCount())
			}
		})
	}
}

// TestYoungLeftoverIsNotTouched: a leftover younger than 15 s waits, so that containerd's late cleanup by ID
// never meets the new container.
func TestYoungLeftoverIsNotTouched(t *testing.T) {
	machine := newFakeMachine(t)
	machine.interrupt(networkTestSpec("web-a"))
	containerdRuntime := machine.newRuntime()
	for _, age := range []time.Duration{0, 14 * time.Second, 999 * time.Millisecond} {
		machine.advance(age)
		assertWaits(t, machine, containerdRuntime)
	}
	machine.advance(time.Millisecond)
	mustStart(t, containerdRuntime, "web-a")
}

// --- TestCleanupNeverActsOnStaleMark: a second process holds a real start open ---

// The environment of the helper process.
const (
	helperRootVariable = "CCATTLER_TEST_START_ROOT" // helperRootVariable is the fake machine's root.
	helperStepVariable = "CCATTLER_TEST_START_STEP" // helperStepVariable is where the start is held.
)

// TestStartHelperProcess is not a test of its own: it starts web-a and is held at a step until told to go on.
func TestStartHelperProcess(t *testing.T) {
	root, heldAt := os.Getenv(helperRootVariable), os.Getenv(helperStepVariable)
	if root == "" {
		t.Skip("only run as the helper process")
	}
	machine := newFakeMachine(t)
	machine.root = root
	input := bufio.NewReader(os.Stdin)
	held := false
	machine.onStep = func(step string) {
		if step != heldAt || held {
			return
		}
		held = true
		fmt.Printf("held %s\n", machine.store.containers[webName("web-a")].attempt)
		_, _ = input.ReadString('\n')
	}
	mustStart(t, machine.newRuntime(), "web-a")
}

// heldStart is another process that holds a start of web-a open.
type heldStart struct {
	command *exec.Cmd      // command is the process.
	input   io.WriteCloser // input lets it go on.
	attempt string         // attempt is the number its container carries.
}

// holdStart runs the helper process on the machine's directories until it is held at the step.
func holdStart(t *testing.T, machine *fakeMachine, step string) *heldStart {
	t.Helper()
	command := exec.Command(os.Args[0], "-test.run=^TestStartHelperProcess$", "-test.v") // #nosec G204 G702 — the test binary
	command.Env = append(os.Environ(), helperRootVariable+"="+machine.root, helperStepVariable+"="+step)
	input, inputError := command.StdinPipe()
	output, outputError := command.StdoutPipe()
	if joined := errors.Join(inputError, outputError); joined != nil {
		t.Fatal(joined)
	}
	if startError := command.Start(); startError != nil {
		t.Fatal(startError)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		if attempt, held := strings.CutPrefix(lines.Text(), "held "); held {
			go func() { _, _ = io.Copy(io.Discard, output) }()
			return &heldStart{command: command, input: input, attempt: attempt}
		}
	}
	t.Fatal("the helper process ended without being held")
	return nil
}

// seeLeftover puts on the machine what a cleanup would see of the other process's container: runc's waiting
// process with that start's number, old enough to be judged.
func (machine *fakeMachine) seeLeftover(attempt string) {
	machine.leaveBehind(&fakeContainer{name: webName("web-a"), attempt: attempt, netnsPath: machine.namespace("web-a")})
	machine.advance(settled)
}

// TestCleanupNeverActsOnStaleMark: while another process's start is between its mark and its end nothing is
// judged; the mark is read only after the lock is held; a dead process holds nothing.
func TestCleanupNeverActsOnStaleMark(t *testing.T) {
	for name, step := range map[string]string{"before withdrawal": "task", "after withdrawal": "task-start-asked",
		"workload starting": "task-start"} {
		t.Run(name, func(t *testing.T) {
			machine := newFakeMachine(t)
			other := holdStart(t, machine, step)
			machine.seeLeftover(other.attempt)
			cleaner := machine.newRuntime()
			assertWaits(t, machine, cleaner)
			if stopError := cleaner.Stop(context.Background(), "web-a"); stopError == nil || machine.removalCount() != 0 {
				t.Fatalf("stop: %v, removals %d", stopError, machine.removalCount())
			}
			_, _ = io.WriteString(other.input, "go\n")
			if waitError := other.command.Wait(); waitError != nil {
				t.Fatalf("the held start: %v", waitError)
			}
			machine.change(func() { machine.left[webName("web-a")].record.status = runtimeRunning })
			assertWaits(t, machine, cleaner)
			if !machine.Alive(webName("web-a")) {
				t.Error("a started workload was ended")
			}
		})
	}
	t.Run("killed_holder", func(t *testing.T) {
		machine := newFakeMachine(t)
		other := holdStart(t, machine, "task")
		if killError := other.command.Process.Kill(); killError != nil {
			t.Fatal(killError)
		}
		_ = other.command.Wait()
		machine.seeLeftover(other.attempt)
		mustStart(t, machine.newRuntime(), "web-a")
		if machine.removalCount() != 1 {
			t.Errorf("removals %d", machine.removalCount())
		}
	})
	t.Run("read_after_lock", func(t *testing.T) {
		machine := interrupted(t)
		cleaner := machine.newRuntime()
		lock := cleaner.host.lockStart
		cleaner.host.lockStart = func(ctx context.Context, directory string, name string, exclusive bool) (func(), error) {
			if exclusive { // another start withdraws its mark and ends between the question and the lock
				_ = os.Remove(machine.markPath("web-a"))
			}
			return lock(ctx, directory, name, exclusive)
		}
		assertWaits(t, machine, cleaner)
	})
}

// --- the agent's stop during a start ---

// TestStopDuringStartLeavesNothing: asked to stop at any step before the workload starts, the start removes what
// it created, the workload never runs and the address stays reserved.
func TestStopDuringStartLeavesNothing(t *testing.T) {
	for _, step := range []string{"namespace", beforeContainer, "container", "setup", "task", "task-created"} {
		t.Run(step, func(t *testing.T) {
			machine := newFakeMachine(t)
			ctx, stopAgent := context.WithCancel(context.Background())
			defer stopAgent()
			asked := false
			machine.onStep = func(current string) {
				asked = asked || current == "task-start-asked"
				if current == step {
					stopAgent()
				}
			}
			containerdRuntime := machine.newRuntime()
			if startError := containerdRuntime.Start(ctx, networkTestSpec("web-a")); startError == nil {
				t.Fatal("the start succeeded after the agent was asked to stop")
			}
			if asked || len(machine.store.containers) != 0 || len(machine.snapshotLeftovers()) != 0 || machine.marked("web-a") {
				t.Errorf("workload asked for %v, containers %d, leftovers %d, marked %v", asked, len(machine.store.containers),
					len(machine.snapshotLeftovers()), machine.marked("web-a"))
			}
			if held := machine.holds("web-a"); slices.Contains(held, "namespace") || slices.Contains(held, "rules") {
				t.Errorf("web-a holds %v", held)
			}
			if step != "namespace" && step != beforeContainer && step != "container" {
				assertHolds(t, machine, "web-a", keptAddress...)
			}
		})
	}
}

// TestStopDoesNotRaceAnUnsettledStart: a step that does not end within the limit leaves everything, also for the
// final stop, and the next agent deals with it.
func TestStopDoesNotRaceAnUnsettledStart(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.startSettleLimit = 100 * time.Millisecond
	mustStart(t, containerdRuntime, "web-b")
	ctx, stopAgent := context.WithCancel(context.Background())
	defer stopAgent()
	machine.stuck = "task"
	machine.onStep = func(step string) {
		if step == "task" {
			stopAgent()
		}
	}
	asked := time.Now()
	startError := containerdRuntime.Start(ctx, networkTestSpec("web-a"))
	if waited := time.Since(asked); startError == nil || waited < 100*time.Millisecond || waited > 3*time.Second {
		t.Fatalf("start: %v after %s", startError, waited)
	}
	assertUntouched := func(when string) {
		t.Helper()
		if machine.store.containers[webName("web-a")] == nil || !machine.marked("web-a") || machine.removalCount() != 0 ||
			!machine.Alive(webName("web-a")) || !slices.Contains(machine.holds("web-a"), "namespace") {
			t.Fatalf("%s: something of the unsettled start was removed; holds %v", when, machine.holds("web-a"))
		}
	}
	assertUntouched("after the start")
	for _, stop := range []func() error{
		func() error { return containerdRuntime.Stop(context.Background(), "web-a") },
		func() error {
			return containerdRuntime.StopWithGracePeriod(context.Background(), "web-a", time.Second)
		},
	} {
		if stopError := stop(); stopError == nil {
			t.Fatal("the stop of an unsettled start succeeded")
		}
		assertUntouched("after a stop")
	}
	machine.onStep, machine.stuck = nil, ""
	if startError := containerdRuntime.Start(context.Background(), networkTestSpec("web-a")); startError == nil {
		t.Error("a second start over an unsettled one")
	}
	assertUntouched("after a second start")
	if stopError := containerdRuntime.Stop(context.Background(), "web-b"); stopError != nil {
		t.Errorf("the other container: %v", stopError)
	}
}

// TestSlowStartIsNotCutOff: without a stop a creation that takes longer than the limit goes on.
func TestSlowStartIsNotCutOff(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.startSettleLimit = 10 * time.Millisecond
	machine.onStep = func(step string) {
		if step == "task" {
			<-time.After(100 * time.Millisecond)
		}
	}
	mustStart(t, containerdRuntime, "web-a")
	assertHolds(t, machine, "web-a", runningHoldings...)
}

// --- the mark's end, the mount report, the sweep and a container without a network ---

// TestFailedStartRemovesMark: a start that fails and cleans up leaves no mark; one whose container cannot be
// deleted keeps it.
func TestFailedStartRemovesMark(t *testing.T) {
	for _, step := range []string{"namespace", "container", "setup", "task", "task-start"} {
		t.Run(step, func(t *testing.T) {
			machine := newFakeMachine(t)
			machine.refuses[step] = true
			if startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-a")); startError == nil {
				t.Fatal("the start did not fail")
			}
			if machine.marked("web-a") {
				t.Error("the mark of a cleaned up start is left")
			}
		})
	}
	t.Run("container remains", func(t *testing.T) {
		machine := newFakeMachine(t)
		machine.refuses["task"] = true
		machine.store.fail(failContainerDelete, true)
		_ = machine.newRuntime().Start(context.Background(), networkTestSpec("web-a"))
		if !machine.marked("web-a") {
			t.Error("the mark is gone while the container it speaks for exists")
		}
	})
}

// TestMountReportKeepsLeftoverUse: a container without a task counts as using its volumes while its process
// lives or they are mounted elsewhere.
func TestMountReportKeepsLeftoverUse(t *testing.T) {
	machine := newFakeMachine(t)
	machine.keepsContainer = true
	spec := networkTestSpec("web-a")
	spec.VolumeMounts = map[string]string{"/volumes/data": "/data"}
	machine.interrupt(spec)
	machine.advance(settled)
	containerdRuntime := machine.newRuntime()
	assertGone := func(when string, want bool) {
		t.Helper()
		reports, readError := containerdRuntime.ContainerMounts(context.Background())
		if readError != nil || len(reports) != 1 || reports[0].ProcessGone != want {
			t.Fatalf("%s: reports %+v, error %v; want one with process gone %v", when, reports, readError, want)
		}
	}
	assertGone("with the process", false)
	machine.EndLeftover(webName("web-a"))
	assertGone("after it ended", true)
	machine.Mount("/volumes/data", true)
	assertGone("still mounted", false)
}

// TestStartWaitsForMountedVolume: the same instance starts only after the leftover's volume is mounted nowhere.
func TestStartWaitsForMountedVolume(t *testing.T) {
	machine := newFakeMachine(t)
	spec := networkTestSpec("web-a")
	spec.VolumeMounts = map[string]string{"/volumes/data": "/data"}
	machine.interrupt(spec)
	machine.advance(settled)
	machine.Mount("/volumes/data", true)
	containerdRuntime := machine.newRuntime()
	startError := containerdRuntime.Start(context.Background(), spec)
	var waiting *StartError
	if !errors.As(startError, &waiting) || !strings.Contains(waiting.Reason, "still mounted") || !machine.marked("web-a") {
		t.Fatalf("start: %v, marked %v", startError, machine.marked("web-a"))
	}
	machine.Mount("/volumes/data", false)
	if startError := containerdRuntime.Start(context.Background(), spec); startError != nil {
		t.Fatal(startError)
	}
}

// TestSweepKeepsRecordOfMarkedLeftover: the network record, which the proof needs, stays while runc has a state
// of the marked container, also for an instance that is not placed here any more.
func TestSweepKeepsRecordOfMarkedLeftover(t *testing.T) {
	machine := interrupted(t)
	machine.change(func() {
		left := machine.left[webName("web-a")]
		left.alive, left.record.status = false, runtimeStopped
	})
	machine.sweep(machine.newRuntime())
	if !slices.Contains(machine.holds("web-a"), "record") {
		t.Errorf("web-a holds %v: the proof of its leftover is gone", machine.holds("web-a"))
	}
}

// TestLeftoverWithoutNetworkIsKept: a container without a network of its own has no record that proves it, so
// it is kept and the start waits.
func TestLeftoverWithoutNetworkIsKept(t *testing.T) {
	machine := newFakeMachine(t)
	starter := machine.newRuntime()
	starter.networkCIDR = ""
	machine.dies = taskKilled
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = starter.Start(context.Background(), networkTestSpec("web-a"))
	}()
	<-ended
	machine.advance(settled)
	next := machine.newRuntime()
	next.networkCIDR = ""
	startError := next.Start(context.Background(), networkTestSpec("web-a"))
	var waiting *StartError
	if !errors.As(startError, &waiting) || waiting.PreviousContainer != StartMustWait || machine.removalCount() != 0 {
		t.Fatalf("start: %v, removals %d", startError, machine.removalCount())
	}
}

// TestMountTables: a directory counts as mounted by another namespace also under another path, and not through
// that namespace's copy of the machine's own mount.
func TestMountTables(t *testing.T) {
	own := parseMountInfo("20 1 8:1 / / rw shared:1 - ext4 /dev/sda1 rw\n" +
		"30 20 0:50 / /var/lib/volumes/net rw shared:7 - nfs server:/x rw\n")
	cases := map[string]struct {
		directory string // directory is the volume's.
		other     string // other is another namespace's table.
		mounted   bool   // mounted is the answer.
	}{
		"bind mount in a container": {"/var/lib/volumes/data", "90 80 8:1 /var/lib/volumes/data /data rw - ext4 /dev/sda1 rw", true},
		"a directory inside it":     {"/var/lib/volumes/data", "90 80 8:1 /var/lib/volumes/data/sub /s rw - ext4 /dev/sda1 rw", true},
		"the whole root":            {"/var/lib/volumes/data", "90 80 8:1 / / rw master:1 - ext4 /dev/sda1 rw", false},
		"a similar name":            {"/var/lib/volumes/data", "90 80 8:1 /var/lib/volumes/data2 /data rw - ext4 /dev/sda1 rw", false},
		"another device":            {"/var/lib/volumes/data", "90 80 8:2 /var/lib/volumes/data /data rw - ext4 /dev/sdb1 rw", false},
		"copy of the machine's own": {"/var/lib/volumes/net", "91 80 0:50 / /var/lib/volumes/net rw master:7 - nfs server:/x rw", false},
		"private mount of a volume": {"/var/lib/volumes/net", "91 80 0:50 / /var/lib/volumes/net rw - nfs server:/x rw", true},
		"escaped path": {"/var/lib/volumes/a b",
			`90 80 8:1 /var/lib/volumes/a\040b /data rw - ext4 /dev/sda1 rw`, true},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			device, root, known := directoryInFileSystem(own, testCase.directory)
			if !known || mountsDirectory(own, parseMountInfo(testCase.other), device, root) != testCase.mounted {
				t.Errorf("known %v, device %s, root %s; want mounted %v", known, device, root, testCase.mounted)
			}
		})
	}
}

// TestFailedCreationLeavesNoMark: a start that made no container leaves no mark, also when runc has a state
// under the name by then, which is another's.
func TestFailedCreationLeavesNoMark(t *testing.T) {
	machine := newFakeMachine(t)
	machine.refuses["container"] = true
	machine.onStep = func(step string) {
		if step == "container" {
			machine.leaveBehind(&fakeContainer{name: webName("web-a")})
		}
	}
	if startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-a")); startError == nil {
		t.Fatal("the creation did not fail")
	}
	if machine.leftoverOf(webName("web-a")) == nil || machine.marked("web-a") {
		t.Errorf("a mark speaks for a container this start did not make: marked %v", machine.marked("web-a"))
	}
}

// TestListedContainersAreNotExamined: the search for forgotten containers asks runc nothing about those that
// containerd has.
func TestListedContainersAreNotExamined(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	mustStart(t, containerdRuntime, "web-a")
	listRecords, readRecord := containerdRuntime.host.leftovers.listRuntimeRecords, containerdRuntime.host.leftovers.readRuntimeRecord
	var read []string
	containerdRuntime.host.leftovers.listRuntimeRecords = func() ([]string, error) {
		names, listError := listRecords()
		return append(names, webName("web-a")), listError
	}
	containerdRuntime.host.leftovers.readRuntimeRecord = func(ctx context.Context, name string) (runtimeRecord, bool, error) {
		read = append(read, name)
		return readRecord(ctx, name)
	}
	mustStart(t, containerdRuntime, "web-b")
	if _, statusError := containerdRuntime.Status(context.Background(), "web-c"); !errors.Is(statusError, ErrNotFound) {
		t.Fatal(statusError)
	}
	if slices.Contains(read, webName("web-a")) {
		t.Errorf("runc was asked about a container containerd has: %v", read)
	}
}

// TestSharedPathsDoNotKeepALeftover: a directory that is no exclusive volume's keeps nothing claimed, though
// another container has it mounted.
func TestSharedPathsDoNotKeepALeftover(t *testing.T) {
	machine := newFakeMachine(t)
	spec := networkTestSpec("web-a")
	spec.VolumeMounts = map[string]string{"/volumes/shared": "/data"}
	machine.interrupt(spec)
	machine.forget(webName("web-a"))
	machine.EndLeftover(webName("web-a"))
	machine.change(func() { delete(machine.left, webName("web-a")) })
	machine.Mount("/volumes/shared", true)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.SetExclusivePathFilter(func(context.Context, []string) ([]string, error) { return nil, nil })
	if _, statusError := containerdRuntime.Status(context.Background(), "web-a"); !errors.Is(statusError, ErrNotFound) {
		t.Errorf("status error %v, want not found", statusError)
	}
}

// TestUnmarkedTasklessContainerKeepsMountedVolume: without a mark too, a container without a task counts as
// using a volume that is mounted elsewhere.
func TestUnmarkedTasklessContainerKeepsMountedVolume(t *testing.T) {
	machine := newFakeMachine(t)
	machine.keepsContainer = true
	spec := networkTestSpec("web-a")
	spec.VolumeMounts = map[string]string{"/volumes/data": "/data"}
	machine.interrupt(spec)
	machine.change(func() { delete(machine.left, webName("web-a")) })
	machine.ForgetMark("web-a")
	machine.Mount("/volumes/data", true)
	reports, readError := machine.newRuntime().ContainerMounts(context.Background())
	if readError != nil || len(reports) != 1 || reports[0].ProcessGone {
		t.Fatalf("reports %+v, error %v; want one in use", reports, readError)
	}
}

// TestContainersOfContainerdAreNoLeftovers: the state runc has of every container with a task makes it no
// leftover: an exited one is reported as gone and its instance starts, stops and is listed as before.
func TestContainersOfContainerdAreNoLeftovers(t *testing.T) {
	machine := newFakeMachine(t)
	spec := networkTestSpec("web-a")
	spec.VolumeMounts = map[string]string{"/volumes/data": "/data"}
	mustStart(t, machine.newRuntime(), "web-a")
	machine.exit("web-a")
	next := machine.newRuntime()
	reports, readError := next.ContainerMounts(context.Background())
	if readError != nil || len(reports) != 1 || !reports[0].ProcessGone {
		t.Fatalf("reports %+v, error %v; want the process gone", reports, readError)
	}
	statuses, listError := next.List(context.Background())
	if listError != nil || len(statuses) != 1 || statuses[0].Leftover {
		t.Fatalf("list %+v, error %v; want no leftover", statuses, listError)
	}
	startError := machine.newRuntime().Start(context.Background(), spec) // one that has not listed it
	var waiting *StartError
	if errors.As(startError, &waiting) && strings.Contains(waiting.Reason, errLeftoverKept.Error()) {
		t.Fatalf("an exited container was judged as a leftover: %v", startError)
	}
	if stopError := next.Stop(context.Background(), "web-a"); stopError != nil {
		t.Fatal(stopError)
	}
}

// TestStopLeavesAHungWorkloadStart: a workload start that does not end after the stop may run: the final stop
// does not touch its task.
func TestStopLeavesAHungWorkloadStart(t *testing.T) {
	machine := newFakeMachine(t)
	containerdRuntime := machine.newRuntime()
	containerdRuntime.startSettleLimit = 100 * time.Millisecond
	ctx, stopAgent := context.WithCancel(context.Background())
	defer stopAgent()
	machine.stuck = "task-start"
	machine.onStep = func(step string) {
		if step == "task-start-asked" {
			stopAgent()
		}
	}
	if startError := containerdRuntime.Start(ctx, networkTestSpec("web-a")); startError == nil {
		t.Fatal("the start did not fail")
	}
	containerdRuntime.stopStartWait = time.Minute
	began := time.Now()
	stopError := containerdRuntime.Stop(context.Background(), "web-a")
	if !errors.Is(stopError, ErrStartNotSettled) || time.Since(began) > time.Second {
		t.Errorf("stop: %v", stopError)
	}
	if container := machine.store.containers[webName("web-a")]; container == nil || container.task == nil {
		t.Error("the task of the unsettled start was removed")
	}
}

// TestContainerCarriesTheAttemptNumber: the specification of a container carries the number of its start's mark.
func TestContainerCarriesTheAttemptNumber(t *testing.T) {
	spec := Spec{ID: "web-a", startAttempt: "0123456789abcdef0123456789abcdef"}
	generated := generateTestContainerSpec(t, (&ContainerdRuntime{}).buildOCISpecOptions(spec, ""))
	if generated.Annotations[startAttemptAnnotation] != spec.startAttempt {
		t.Errorf("annotations %v", generated.Annotations)
	}
}

// TestRemovalThatLeavesSomethingWaits: a removal that reports success is read back; while something is left the
// instance waits.
func TestRemovalThatLeavesSomethingWaits(t *testing.T) {
	machine := interrupted(t)
	machine.change(func() { machine.removalLeaves = true })
	startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-a"))
	var waiting *StartError
	if !errors.As(startError, &waiting) || !strings.Contains(waiting.Reason, "left after its removal") || !machine.marked("web-a") {
		t.Fatalf("start: %v, marked %v", startError, machine.marked("web-a"))
	}
}

// TestDamagedMarkIsRetained: a mark that cannot be understood is never overwritten, also with nothing left of a
// container: the instance waits with the reason.
func TestDamagedMarkIsRetained(t *testing.T) {
	machine := newFakeMachine(t)
	mustWrite(t, machine.markPath("web-a"), "{")
	startError := machine.newRuntime().Start(context.Background(), networkTestSpec("web-a"))
	var waiting *StartError
	if !errors.As(startError, &waiting) || !strings.Contains(waiting.Reason, "cannot be understood") || !machine.marked("web-a") {
		t.Fatalf("start: %v, marked %v", startError, machine.marked("web-a"))
	}
}

// TestStopConfirmsTheContainersRemoval: a removal of the leftover's container that reports success and leaves it
// is a failed stop, and the mark stays.
func TestStopConfirmsTheContainersRemoval(t *testing.T) {
	machine := newFakeMachine(t)
	machine.keepsContainer = true
	machine.interrupt(networkTestSpec("web-a"))
	machine.advance(settled)
	machine.store.containers[webName("web-a")].lingers = true
	if stopError := machine.newRuntime().Stop(context.Background(), "web-a"); stopError == nil || !machine.marked("web-a") {
		t.Fatalf("stop: %v, marked %v", stopError, machine.marked("web-a"))
	}
}
