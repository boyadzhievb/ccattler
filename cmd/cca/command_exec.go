// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/types"
)

// execOutputTruncatedNotes is the stderr note of an exec whose output passed the agent's capture limit, by
// how its cleanup ended; its argument is the limit in MiB. A state the CLI does not know prints the complete note.
var execOutputTruncatedNotes = map[types.ExecCleanupState]string{
	types.ExecCleanupComplete: "exec output truncated at %d MiB: the command was stopped\n",
	types.ExecCleanupIncomplete: "exec output truncated at %d MiB: the command was stopped, but cleanup incomplete: " +
		"processes of the command may still run in the container\n",
	types.ExecCleanupUnsupported: "exec output truncated at %d MiB: the command was stopped, but cleanup unsupported on this host: " +
		"its processes were not checked\n",
}

// execOutputTruncatedNote returns the stderr note for a truncated exec whose cleanup ended in state.
func execOutputTruncatedNote(state types.ExecCleanupState) string {
	if note, known := execOutputTruncatedNotes[state]; known {
		return note
	}
	return execOutputTruncatedNotes[types.ExecCleanupComplete]
}

// executeExecCommand runs a command inside a container instance by discovering
// which node hosts the instance, then sending the exec request through the API
// server's agent debug proxy. The arguments after "--" are executed as given,
// without a shell; use `-- sh -c '...'` for shell syntax.
func executeExecCommand(instanceID string, commandParts []string) {
	if len(commandParts) == 0 || commandParts[0] == "" {
		fmt.Fprintln(os.Stderr, "error: no command specified after --")
		os.Exit(1)
	}

	placementNodeID := discoverInstancePlacement(instanceID)

	execRequest := types.DebugExecRequest{
		InstanceID: instanceID,
		Args:       commandParts,
	}
	requestBody, marshalError := json.Marshal(execRequest)
	if marshalError != nil {
		fmt.Fprintf(os.Stderr, "error encoding request: %v\n", marshalError)
		os.Exit(1)
	}

	httpResponse, requestError := postNodeDebugEndpoint(placementNodeID, "exec", requestBody)
	if requestError != nil {
		fmt.Fprintln(os.Stderr, "cannot connect to ccattler — is 'server' running?")
		os.Exit(1)
	}
	defer func() { _ = httpResponse.Body.Close() }()
	checkAPIResponseStatus(httpResponse)

	var execResponse types.DebugExecResponse
	if decodeError := json.NewDecoder(httpResponse.Body).Decode(&execResponse); decodeError != nil {
		fmt.Fprintf(os.Stderr, "error decoding response: %v\n", decodeError)
		os.Exit(1)
	}

	if execResponse.Output != "" {
		fmt.Print(execResponse.Output)
	}

	if execResponse.Truncated {
		fmt.Fprintf(os.Stderr, execOutputTruncatedNote(execResponse.Cleanup), runtime.MaxDebugExecOutputBytes>>20)
		os.Exit(1)
	}

	if execResponse.Error != "" {
		fmt.Fprintf(os.Stderr, "exec error: %s\n", execResponse.Error)
		os.Exit(execResponse.ExitCode)
	}
}

// discoverInstancePlacement reads the placement fact for the given instance
// from the control plane API and returns the node ID where it is placed.
func discoverInstancePlacement(instanceID string) string {
	factKey := "placement/instance/" + instanceID
	apiURL := statusAPIBaseURL() + "/api/state?prefix=" + factKey
	httpResponse, requestError := buildAuthenticatedHTTPClient().Get(apiURL) //nolint:gosec // CLI connects to user-configured API server
	if requestError != nil {
		fmt.Fprintln(os.Stderr, "cannot connect to ccattler — is 'server' running?")
		os.Exit(1)
	}
	defer func() { _ = httpResponse.Body.Close() }()
	checkAPIResponseStatus(httpResponse)

	var facts []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if decodeError := json.NewDecoder(httpResponse.Body).Decode(&facts); decodeError != nil {
		fmt.Fprintf(os.Stderr, "decode response: %v\n", decodeError)
		os.Exit(1)
	}

	for _, factEntry := range facts {
		if factEntry.Key == factKey && factEntry.Value != "" {
			return factEntry.Value
		}
	}

	fmt.Fprintf(os.Stderr, "instance %q has no placement — is it scheduled?\n", instanceID)
	os.Exit(1)
	return ""
}

// parseExecArgs splits arguments into instanceID and command parts,
// separated by "--". Accepts both bare instance IDs and container names
// in <service>-<instanceID> format. Returns the instance ID and everything
// after "--".
func parseExecArgs(args []string) (string, []string) {
	if len(args) == 0 {
		return "", nil
	}
	instanceID := args[0]
	if _, parsedID, isContainerName := parseContainerName(instanceID); isContainerName {
		instanceID = parsedID
	}
	for index, argument := range args[1:] {
		if argument == "--" {
			return instanceID, args[index+2:]
		}
	}
	return instanceID, nil
}
