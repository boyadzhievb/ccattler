// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// largeProbeOutputBytes is more than the 4 MiB debug exec limit, written by
// the probe commands of the large-output tests.
const largeProbeOutputBytes = 5 << 20

// policyRecordingRuntime embeds the simulator and answers ExecCapture the way
// a real runtime does under the policy it is given: it "writes" fakeOutput and
// keeps what the policy keeps. It records the policy of every call.
type policyRecordingRuntime struct {
	*runtime.SimulatorRuntime
	fakeOutput   []byte                      // fakeOutput is what the command writes.
	truncated    bool                        // truncated is returned as ExecCaptureResult.Truncated for a stop-at-limit call.
	cleanup      types.ExecCleanupState      // cleanup is returned as ExecCaptureResult.Cleanup for a stop-at-limit call.
	commandError error                       // commandError is the command's exit error.
	policiesSeen []runtime.ExecCapturePolicy // policiesSeen lists the policy of each ExecCapture call.
}

// ExecCapture records the policy and returns what that policy keeps of fakeOutput.
func (fakeRuntime *policyRecordingRuntime) ExecCapture(_ context.Context, _ string, _ runtime.ExecSpec,
	policy runtime.ExecCapturePolicy) (runtime.ExecCaptureResult, error) {
	fakeRuntime.policiesSeen = append(fakeRuntime.policiesSeen, policy)
	if policy.Mode == runtime.ExecCaptureKeepTail && len(fakeRuntime.fakeOutput) > policy.LimitBytes {
		return runtime.ExecCaptureResult{Output: fakeRuntime.fakeOutput[len(fakeRuntime.fakeOutput)-policy.LimitBytes:], Truncated: true},
			fakeRuntime.commandError
	}
	return runtime.ExecCaptureResult{Output: fakeRuntime.fakeOutput, Truncated: fakeRuntime.truncated, Cleanup: fakeRuntime.cleanup},
		fakeRuntime.commandError
}

// TestDebugExecReportsTruncatedOutput: spec exec-output-capture, "The
// truncation and the cleanup reach the client". The agent asks for the
// stop-at-limit policy with the 4 MiB limit and puts the runtime's flag and
// cleanup state in types.DebugExecResponse, with exit code 1; output that was
// not truncated keeps exit code 0 and carries no cleanup state.
func TestDebugExecReportsTruncatedOutput(t *testing.T) {
	testCases := []struct {
		name        string
		truncated   bool
		cleanup     types.ExecCleanupState
		wantCleanup types.ExecCleanupState
	}{
		{"truncated, cleanup complete", true, types.ExecCleanupComplete, types.ExecCleanupComplete},
		{"truncated, cleanup incomplete", true, types.ExecCleanupIncomplete, types.ExecCleanupIncomplete},
		{"truncated, cleanup unsupported", true, types.ExecCleanupUnsupported, types.ExecCleanupUnsupported},
		{"not truncated", false, "", ""},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			fakeRuntime := &policyRecordingRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime(),
				fakeOutput: []byte("kept output"), truncated: testCase.truncated, cleanup: testCase.cleanup}
			baseURL, cancel := startTestDebugServer(t, fakeRuntime)
			defer cancel()
			requestBody, _ := json.Marshal(types.DebugExecRequest{InstanceID: "exec-trunc", Args: []string{"yes"}})
			httpResponse, requestError := http.Post(baseURL+"/debug/exec", "application/json", bytes.NewReader(requestBody))
			if requestError != nil {
				t.Fatalf("exec request: %v", requestError)
			}
			defer httpResponse.Body.Close()
			var execResponse types.DebugExecResponse
			if decodeError := json.NewDecoder(httpResponse.Body).Decode(&execResponse); decodeError != nil {
				t.Fatalf("decode: %v", decodeError)
			}
			wantExitCode := 0
			if testCase.truncated {
				wantExitCode = 1
			}
			if execResponse.Truncated != testCase.truncated || execResponse.ExitCode != wantExitCode ||
				execResponse.Output != "kept output" || execResponse.Cleanup != testCase.wantCleanup {
				t.Errorf("response %+v, want truncated=%v exit_code=%d cleanup=%q and the kept output",
					execResponse, testCase.truncated, wantExitCode, testCase.wantCleanup)
			}
			wantPolicy := runtime.StopAtLimitPolicy(runtime.MaxDebugExecOutputBytes)
			if len(fakeRuntime.policiesSeen) != 1 || fakeRuntime.policiesSeen[0] != wantPolicy {
				t.Errorf("policies %+v, want one %+v", fakeRuntime.policiesSeen, wantPolicy)
			}
		})
	}
}

// TestExecProbeWithLargeOutputFollowsExitStatus: spec exec-output-capture,
// "The agent's probe result and its logged tail". A probe writing more than
// 4 MiB passes on exit 0; on exit 1 it fails and its warning log holds the
// output's last bytes. The probe asks for the keep-tail policy.
func TestExecProbeWithLargeOutputFollowsExitStatus(t *testing.T) {
	largeOutput := append(bytes.Repeat([]byte("x"), largeProbeOutputBytes), []byte("\nFINAL LINE\n")...)
	cases := []struct {
		name         string
		commandError error
		wantPassed   bool
	}{
		{"exit 0 passes", nil, true},
		{"exit 1 fails with the tail logged", errors.New("exec in abc exited with code 1"), false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var logBuffer bytes.Buffer
			previousLogger := logging.Default()
			logging.SetDefault(logging.New(&logBuffer, logging.LevelDebug, logging.FormatHuman))
			defer logging.SetDefault(previousLogger)

			fakeRuntime := &policyRecordingRuntime{SimulatorRuntime: runtime.NewSimulatorRuntime(),
				fakeOutput: largeOutput, commandError: testCase.commandError}
			probeScheduler := NewProbeScheduler("node-1", store.NewMemoryStore(), fakeRuntime, time.Second)
			execProbeConfig := &probeConfig{method: "exec", path: "check", timeout: time.Second}

			passed, _ := probeScheduler.runExecProbe(context.Background(), "abc", execProbeConfig)
			if passed != testCase.wantPassed {
				t.Fatalf("passed=%v, want %v", passed, testCase.wantPassed)
			}
			wantPolicy := runtime.KeepTailPolicy(maxProbeOutputLogBytes)
			if len(fakeRuntime.policiesSeen) != 1 || fakeRuntime.policiesSeen[0] != wantPolicy {
				t.Errorf("policies %+v, want one %+v", fakeRuntime.policiesSeen, wantPolicy)
			}
			if !testCase.wantPassed && !strings.Contains(logBuffer.String(), "FINAL LINE") {
				t.Errorf("warning log lacks the output's last bytes: %q", logBuffer.String())
			}
		})
	}
}
