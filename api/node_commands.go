// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// node_commands.go serves drain, disable-node and enable-node. They write what
// the administrator decided about a node, never what the node reports (M370).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

const (
	// nodeCommandAttempts is how often a node command is tried when another one changes the node
	// between its read and its write (M370 D6).
	nodeCommandAttempts = 3

	// nodeDrainInitiatorCommandLine is recorded as the principal that asked for a drain.
	nodeDrainInitiatorCommandLine = "user:cli"

	// nodeDrainAuditAction, nodeDisableAuditAction and nodeEnableAuditAction are the commands in the audit log.
	nodeDrainAuditAction   = "node-drain"
	nodeDisableAuditAction = "node-disable"
	nodeEnableAuditAction  = "node-enable"

	// enableUnreachableNodeMessage is the answer's note when the enabled node does not report.
	enableUnreachableNodeMessage = "node is unreachable; it gets instances once it reports"
)

// errOlderServerRuns refuses node commands while a server of an earlier version runs (M370 D12).
var errOlderServerRuns = errors.New("node commands wait until every server is upgraded; older servers")

// errNodeCommandConflict is returned when every attempt of a node command lost against another writer.
var errNodeCommandConflict = errors.New("the node was changed by another command each time; nothing was written")

// nodeCommandPlan returns the writes of a node command, given the administrative state read; a nil
// fact means none is recorded. No writes means there is nothing to change.
type nodeCommandPlan func(administrativeState *store.Fact) []store.Op

// nodeDrainRequest is the JSON body for POST /api/node/drain.
type nodeDrainRequest struct {
	// NodeID is the identifier of the node to drain.
	NodeID string `json:"node_id"`
	// GracePeriod is the drain grace period in seconds (0 uses default).
	GracePeriod int `json:"grace_period"`
}

// nodeDisableEnableRequest is the JSON body for POST /api/node/disable and /api/node/enable.
type nodeDisableEnableRequest struct {
	// NodeID is the identifier of the node to disable or enable.
	NodeID string `json:"node_id"`
}

// handleNodeDrain serves POST /api/node/drain: the node's instances are evicted
// and it gets no new ones.
func (apiServer *Server) handleNodeDrain(responseWriter http.ResponseWriter, request *http.Request) {
	var body nodeDrainRequest
	if !apiServer.decodeNodeCommand(responseWriter, request, nodeDrainAuditAction, &body, &body.NodeID) {
		return
	}
	commandError := apiServer.commitNodeCommand(request.Context(), body.NodeID, drainNodePlan(body.NodeID, time.Now()))
	apiServer.answerNodeCommand(responseWriter, request, nodeDrainAuditAction, body.NodeID, commandError, "")
}

// handleNodeDisable serves POST /api/node/disable: the node keeps its instances
// and gets no new ones.
func (apiServer *Server) handleNodeDisable(responseWriter http.ResponseWriter, request *http.Request) {
	var body nodeDisableEnableRequest
	if !apiServer.decodeNodeCommand(responseWriter, request, nodeDisableAuditAction, &body, &body.NodeID) {
		return
	}
	commandError := apiServer.commitNodeCommand(request.Context(), body.NodeID, disableNodePlan(body.NodeID))
	apiServer.answerNodeCommand(responseWriter, request, nodeDisableAuditAction, body.NodeID, commandError, "")
}

// handleNodeEnable serves POST /api/node/enable, the only way a drained or
// disabled node becomes available again. It does not make the node alive.
func (apiServer *Server) handleNodeEnable(responseWriter http.ResponseWriter, request *http.Request) {
	var body nodeDisableEnableRequest
	if !apiServer.decodeNodeCommand(responseWriter, request, nodeEnableAuditAction, &body, &body.NodeID) {
		return
	}
	commandError := apiServer.commitNodeCommand(request.Context(), body.NodeID, enableNodePlan(body.NodeID))
	apiServer.answerNodeCommand(responseWriter, request, nodeEnableAuditAction, body.NodeID, commandError, apiServer.enableNote(request.Context(), body.NodeID))
}

// decodeNodeCommand checks method, capability, body and that the node exists.
// It answers the request itself and returns false when the command may not run.
func (apiServer *Server) decodeNodeCommand(responseWriter http.ResponseWriter, request *http.Request, action string, body any, nodeID *string) bool {
	if request.Method != http.MethodPost {
		writeJSONError(responseWriter, "POST only", http.StatusMethodNotAllowed)
		return false
	}
	if !apiServer.requireCapability(responseWriter, request, security.CapabilityNodeManage, security.ScopeCluster) {
		return false
	}
	request.Body = http.MaxBytesReader(responseWriter, request.Body, maxSmallRequestBodyBytes)
	if decodeError := json.NewDecoder(request.Body).Decode(body); decodeError != nil {
		apiServer.failNodeCommand(responseWriter, request, action, *nodeID, "invalid JSON", http.StatusBadRequest)
		return false
	}
	if *nodeID == "" {
		apiServer.failNodeCommand(responseWriter, request, action, "", "node_id required", http.StatusBadRequest)
		return false
	}
	if !apiServer.nodeExists(request.Context(), *nodeID) {
		apiServer.failNodeCommand(responseWriter, request, action, *nodeID, "node not found", http.StatusNotFound)
		return false
	}
	return true
}

// nodeExists checks if a node's observed state key exists in the fact store.
// Returns true if the node is registered, false otherwise.
func (apiServer *Server) nodeExists(requestContext context.Context, nodeID string) bool {
	nodeStateFact, getError := apiServer.factStore.Get(requestContext, types.KeyObservedNodeState(nodeID))
	return getError == nil && nodeStateFact.Value != nil
}

// drainNodePlan records the draining decision with the drain's start and initiator, and removes the
// completion mark of an earlier drain.
func drainNodePlan(nodeID string, startedAt time.Time) nodeCommandPlan {
	return func(*store.Fact) []store.Op {
		return []store.Op{
			{Type: store.OpPut, Key: types.KeyDesiredNodeAdministrativeState(nodeID), Value: []byte(types.NodeAdministrativeDraining)},
			{Type: store.OpPut, Key: types.KeyDerivedNodeDrainStarted(nodeID), Value: []byte(strconv.FormatInt(startedAt.UnixMilli(), 10))},
			{Type: store.OpPut, Key: types.KeyDerivedNodeDrainInitiator(nodeID), Value: []byte(nodeDrainInitiatorCommandLine)},
			{Type: store.OpDelete, Key: types.KeyDerivedNodeDrainComplete(nodeID)},
		}
	}
}

// disableNodePlan records the disabled decision. On a draining node it ends the evictions.
func disableNodePlan(nodeID string) nodeCommandPlan {
	return func(*store.Fact) []store.Op {
		return []store.Op{{Type: store.OpPut, Key: types.KeyDesiredNodeAdministrativeState(nodeID), Value: []byte(types.NodeAdministrativeDisabled)}}
	}
}

// enableNodePlan deletes the recorded decision and writes nothing else. Without
// one there is nothing to change.
func enableNodePlan(nodeID string) nodeCommandPlan {
	return func(administrativeState *store.Fact) []store.Op {
		if administrativeState == nil {
			return nil
		}
		return []store.Op{{Type: store.OpDelete, Key: types.KeyDesiredNodeAdministrativeState(nodeID)}}
	}
}

// refuseBesideOlderServers is errOlderServerRuns naming the older servers, or the read's error.
func (apiServer *Server) refuseBesideOlderServers(requestContext context.Context) error {
	olderServerIDs, readError := security.OlderServers(requestContext, apiServer.factStore, apiServer.serverNodeID)
	if readError != nil {
		return readError
	}
	if len(olderServerIDs) > 0 {
		return fmt.Errorf("%w: %s", errOlderServerRuns, strings.Join(olderServerIDs, ", "))
	}
	return nil
}

// commitNodeCommand converts an old node first, then writes the plan in one transaction that
// compares the administrative state it read; it tries again when the node changed in between (D6, D9).
func (apiServer *Server) commitNodeCommand(requestContext context.Context, nodeID string, plan nodeCommandPlan) error {
	if refusal := apiServer.refuseBesideOlderServers(requestContext); refusal != nil {
		return refusal
	}
	stateKey := types.KeyDesiredNodeAdministrativeState(nodeID)
	for range nodeCommandAttempts {
		conversionError := apiServer.convertOldNode(requestContext, nodeID)
		if errors.Is(conversionError, types.ErrNodeChangedDuringConversion) {
			continue
		}
		if conversionError != nil {
			return fmt.Errorf("convert the node's old state: %w", conversionError)
		}
		administrativeState, getError := apiServer.factStore.Get(requestContext, stateKey)
		comparison := store.Compare{Key: stateKey}
		switch {
		case errors.Is(getError, store.ErrKeyNotFound):
			administrativeState = nil
		case getError != nil:
			return fmt.Errorf("read the node's administrative state: %w", getError)
		default:
			comparison.Revision = administrativeState.Revision
		}
		operations := plan(administrativeState)
		if len(operations) == 0 {
			return nil
		}
		committed, transactionError := apiServer.factStore.Transaction(requestContext, []store.Compare{comparison}, operations, nil)
		if transactionError != nil {
			return fmt.Errorf("write the node's administrative state: %w", transactionError)
		}
		if committed {
			return nil
		}
	}
	return errNodeCommandConflict
}

// convertOldNode converts a node the startup conversion has not reached yet, so that nothing old is
// left which it could write back over the command's result (M370 D9).
func (apiServer *Server) convertOldNode(requestContext context.Context, nodeID string) error {
	observedState, getError := apiServer.factStore.Get(requestContext, types.KeyObservedNodeState(nodeID))
	if getError != nil {
		return getError
	}
	_, conversionError := types.ConvertOldNodeState(requestContext, apiServer.factStore, *observedState)
	return conversionError
}

// enableNote says that an enabled node does not report yet, or "" when it does.
// A read error gives no note: the command itself has been carried out.
func (apiServer *Server) enableNote(requestContext context.Context, nodeID string) string {
	nodeStateFact, getError := apiServer.factStore.Get(requestContext, types.KeyObservedNodeState(nodeID))
	if getError != nil || types.NodeState(nodeStateFact.Value) != types.NodeUnreachable {
		return ""
	}
	return enableUnreachableNodeMessage
}

// failNodeCommand answers an error and audits the command as denied, with the HTTP status.
func (apiServer *Server) failNodeCommand(responseWriter http.ResponseWriter, request *http.Request, action string, nodeID string, message string, statusCode int) {
	apiServer.recordOperationAudit(request, action, nodeID, security.AuditDecisionDeny, fmt.Sprintf("http_%d", statusCode))
	writeJSONError(responseWriter, message, statusCode)
}

// answerNodeCommand audits the command and answers ok, with the note if there is one, or the reason
// nothing was written.
func (apiServer *Server) answerNodeCommand(responseWriter http.ResponseWriter, request *http.Request, action string, nodeID string, commandError error, note string) {
	switch {
	case errors.Is(commandError, errNodeCommandConflict), errors.Is(commandError, errOlderServerRuns):
		apiServer.failNodeCommand(responseWriter, request, action, nodeID, commandError.Error(), http.StatusConflict)
	case commandError != nil:
		logging.Default().Error("node command failed", "node", nodeID, "error", commandError.Error())
		apiServer.failNodeCommand(responseWriter, request, action, nodeID, commandError.Error(), http.StatusInternalServerError)
	default:
		apiServer.recordOperationAudit(request, action, nodeID, security.AuditDecisionAllow, "")
		answer := map[string]any{"ok": true}
		if note != "" {
			answer["message"] = note
		}
		responseWriter.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(responseWriter).Encode(answer)
	}
}
