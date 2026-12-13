// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"sort"
	"syscall"
	"testing"
)

// execProcessSignalRecord is one signal the termination routine asked the signaller to send.
type execProcessSignalRecord struct {
	processID  int            // processID is the process the signal was addressed to
	startTicks uint64         // startTicks is the start time the routine expected that process to have
	signal     syscall.Signal // signal is the signal requested
}

// recordingExecSignaller is the fake signaller: it records every request and signals nothing.
type recordingExecSignaller struct {
	records []execProcessSignalRecord // records lists the requests in order
}

// signalProcess records the request.
func (recordingSignaller *recordingExecSignaller) signalProcess(processID int, expectedStartTicks uint64, signal syscall.Signal) error {
	recordingSignaller.records = append(recordingSignaller.records,
		execProcessSignalRecord{processID: processID, startTicks: expectedStartTicks, signal: signal})
	return nil
}

// Markers of the exec identities in testdata/proc_exec_termination (see build_proc_exec_termination.sh).
const (
	// guardMarkerMain is the marker of the exec whose first process is 300.
	guardMarkerMain = "11111111111111111111111111111111"
	// guardMarkerOlderPipeWriter is the marker of the exec whose first process is 800.
	guardMarkerOlderPipeWriter = "33333333333333333333333333333333"
	// guardMarkerContainerInit is the marker of the exec whose first process is 900.
	guardMarkerContainerInit = "55555555555555555555555555555555"
	// guardMarkerReusedPID is the marker of the exec whose recorded first process 400 was reused; process 600 is its live one.
	guardMarkerReusedPID = "66666666666666666666666666666666"
	// guardMarkerUnanchoredSession is the marker of the exec whose first process 700 is gone; process 610 is its live one.
	guardMarkerUnanchoredSession = "77777777777777777777777777777777"
	// guardProcFixtureRoot is the recorded /proc tree.
	guardProcFixtureRoot = "testdata/proc_exec_termination"
)

// TestExecTerminationSetGuards: spec exec-output-capture, "Attribution survives PID reuse". The termination
// routine reads a recorded /proc tree and signals through a fake. A reused PID, a process in another PID
// namespace, an unanchored session and a pipe also written by an older process add nothing to the set; the
// container's init is never signalled and, when it holds the exec's pipe, cleanup is incomplete. Each case
// also names the exec's live process that must be killed (600 and 610 in the two PID and session cases), so a
// routine that signals nothing fails every case.
func TestExecTerminationSetGuards(t *testing.T) {
	testCases := []struct {
		name             string
		identity         execTerminationIdentity
		wantKilled       map[int]uint64 // wantKilled maps each process that must receive SIGKILL to its start ticks
		wantNeverTouched []int          // wantNeverTouched lists processes that must receive no signal at all
		wantIncomplete   bool           // wantIncomplete is the expected CleanupIncomplete of the outcome
	}{
		{
			name: "reused pid",
			identity: execTerminationIdentity{
				Marker: guardMarkerReusedPID, RuntimeProcessID: 400, RuntimeProcessStartTicks: 7000, ExecStartTicks: 6400,
				ContainerInitProcessID: 200, ShimProcessID: 100,
			},
			wantKilled:       map[int]uint64{600: 6500},
			wantNeverTouched: []int{400, 401, 100, 200, 310},
		},
		{
			name: "other namespace",
			identity: execTerminationIdentity{
				Marker: guardMarkerMain, RuntimeProcessID: 300, RuntimeProcessStartTicks: 5000, ExecStartTicks: 4900,
				ContainerInitProcessID: 200, ShimProcessID: 100,
			},
			wantKilled:       map[int]uint64{300: 5000, 301: 5001, 302: 5002, 303: 5003, 304: 5004},
			wantNeverTouched: []int{500, 310, 100, 200},
		},
		{
			name: "unanchored session",
			identity: execTerminationIdentity{
				Marker: guardMarkerUnanchoredSession, RuntimeProcessID: 700, RuntimeProcessStartTicks: 5000, ExecStartTicks: 4900,
				ContainerInitProcessID: 200, ShimProcessID: 100,
			},
			wantKilled:       map[int]uint64{610: 5100},
			wantNeverTouched: []int{710, 720, 100, 200},
		},
		{
			name: "older pipe writer",
			identity: execTerminationIdentity{
				Marker: guardMarkerOlderPipeWriter, RuntimeProcessID: 800, RuntimeProcessStartTicks: 6000, ExecStartTicks: 5950,
				ContainerInitProcessID: 200, ShimProcessID: 100,
			},
			wantKilled:       map[int]uint64{800: 6000, 830: 6001},
			wantNeverTouched: []int{810, 820, 100, 200},
		},
		{
			name: "container init",
			identity: execTerminationIdentity{
				Marker: guardMarkerContainerInit, RuntimeProcessID: 900, RuntimeProcessStartTicks: 7000, ExecStartTicks: 6950,
				ContainerInitProcessID: 200, ShimProcessID: 100,
			},
			wantKilled:       map[int]uint64{900: 7000},
			wantNeverTouched: []int{200, 100},
			wantIncomplete:   true,
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			recordingSignaller := &recordingExecSignaller{}
			outcome, terminateError := terminateExecProcessSet(buildGuardProcFixture(t), testCase.identity, recordingSignaller)
			if terminateError != nil {
				t.Fatalf("terminateExecProcessSet: %v", terminateError)
			}
			killed := map[int]uint64{}
			for _, record := range recordingSignaller.records {
				if record.signal == syscall.SIGKILL {
					killed[record.processID] = record.startTicks
				}
				if wantTicks, expected := testCase.wantKilled[record.processID]; !expected || record.startTicks != wantTicks {
					t.Errorf("signal %d to process %d with start ticks %d, want only the processes %v with their start ticks",
						record.signal, record.processID, record.startTicks, sortedKeys(testCase.wantKilled))
				}
			}
			for processID, wantTicks := range testCase.wantKilled {
				if killed[processID] != wantTicks {
					t.Errorf("process %d was not killed with start ticks %d (killed: %v)", processID, wantTicks, sortedKeys(killed))
				}
			}
			for _, processID := range testCase.wantNeverTouched {
				for _, record := range recordingSignaller.records {
					if record.processID == processID {
						t.Errorf("process %d must not be signalled, got signal %d", processID, record.signal)
					}
				}
			}
			if outcome.CleanupIncomplete != testCase.wantIncomplete {
				t.Errorf("CleanupIncomplete=%v, want %v", outcome.CleanupIncomplete, testCase.wantIncomplete)
			}
		})
	}
}

// sortedKeys returns the keys of processes in ascending order, for stable messages.
func sortedKeys(processes map[int]uint64) []int {
	processIDs := make([]int, 0, len(processes))
	for processID := range processes {
		processIDs = append(processIDs, processID)
	}
	sort.Ints(processIDs)
	return processIDs
}
