// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// nodeStateNames are the constants a comparison of a node's state names.
var nodeStateNames = []string{"NodeAlive", "NodeUnreachable", "NodeAdministrativeDisabled", "NodeAdministrativeDraining"}

// listedNodeStateComparisons are the places that may compare a node's state themselves, each with
// what it asks (M370 D4). Whether a node may get instances is asked of NodeAvailability only.
var listedNodeStateComparisons = map[string]string{
	"types/node_availability.go:MayGetInstances":        "the one rule",
	"types/node_availability.go:ParseNodeAvailability":  "records that a decision is there",
	"types/stateful_wait.go":                            "unreachable only: a stateful instance waits (M356)",
	"controllers/nodefailure.go":                        "liveness transitions",
	"controllers/cloud_node_lifecycle.go:Reconcile":     "a terminated machine's alive node",
	"controllers/cloud_routes.go":                       "alive only: a disabled node keeps its route",
	"controllers/clusterscale.go:checkLaunchingRequest": "alive: a launched node is ready",
	"controllers/drain.go:parseDrainNodeSets":           "which nodes are drained",
	"controllers/per_node.go:countedNodes":              "disabled nodes that keep a per-node instance",
	"types/node_state_conversion.go":                    "the old values of the observed state",
	"controllers/storage.go":                            "unreachable only: moving and releasing claims",
	"api/node_commands.go:enableNote":                   "the note on enabling an unreachable node",
	"security/secret_delivery.go:checkDeliveryNode":     "the decision and the old `disabled` refuse delivery (D8, D12)",
	"security/node_reports.go:NodesNotReporting":        "disabled nodes are not waited for",
	"cmd/cca/command_demo_storage_observe.go":           "the demo waits for the node it killed",
}

// TestReaderCheckSeesEveryForm: a comparison, a state passed to a function, the old texts and a direct
// read of whether a decision is recorded are all found; writing a state is not.
func TestReaderCheckSeesEveryForm(t *testing.T) {
	for body, found := range map[string]bool{
		`if state == types.NodeAlive {}`:                                true,
		`slices.Contains(states, types.NodeUnreachable)`:                true,
		`isIn(string(state), string(types.NodeAdministrativeDisabled))`: true,
		`if value == "disabled" {}`:                                     true,
		`strings.EqualFold(value, "draining")`:                          true,
		`if availability.HasAdministrativeState {}`:                     true,
		`factStore.Put(ctx, key, []byte(types.NodeAlive))`:              false,
		`bytes.Equal(value, []byte("disabled"))`:                        true,
		`put(Change{Value: []byte(string(types.NodeAlive))})`:           false,
		`if availability.MayGetInstances() {}`:                          false,
	} {
		parsed, parseError := parser.ParseFile(token.NewFileSet(), "x.go", "package x\nfunc check() {"+body+"}", 0)
		if parseError != nil {
			t.Fatal(parseError)
		}
		if got := readsNodeState(parsed.Decls[0].(*ast.FuncDecl)); got != found {
			t.Errorf("%s: found=%v, want %v", body, got, found)
		}
	}
}

// TestNodeStateIsComparedOnlyInListedPlaces: spec node-administration, "Every reader uses the same rule".
func TestNodeStateIsComparedOnlyInListedPlaces(t *testing.T) {
	used := make(map[string]bool)
	walkError := filepath.WalkDir("..", func(path string, entry fs.DirEntry, walkError error) error {
		if walkError != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return walkError
		}
		fileSet := token.NewFileSet()
		parsed, parseError := parser.ParseFile(fileSet, path, nil, 0)
		if parseError != nil {
			return parseError
		}
		file := filepath.ToSlash(strings.TrimPrefix(path, ".."+string(filepath.Separator)))
		for _, declaration := range parsed.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || !readsNodeState(function) {
				continue
			}
			if _, listed := listedNodeStateComparisons[file]; listed {
				used[file] = true
				continue
			}
			used[file+":"+function.Name.Name] = true
			if _, listed := listedNodeStateComparisons[file+":"+function.Name.Name]; !listed {
				t.Errorf("%s: %s compares a node's state itself; use types.NodeAvailability or list it here with its reason", file, function.Name.Name)
			}
		}
		return nil
	})
	if walkError != nil {
		t.Fatal(walkError)
	}
	for place := range listedNodeStateComparisons {
		if !used[place] {
			t.Errorf("%s is listed but compares no node state", place)
		}
	}
}

// readsNodeState reports whether the function compares a node state, passes one to a function, or
// reads whether a decision is recorded.
func readsNodeState(function *ast.FuncDecl) bool {
	reads := false
	ast.Inspect(function, func(node ast.Node) bool {
		var operands []ast.Expr
		switch typed := node.(type) {
		case *ast.BinaryExpr:
			if typed.Op == token.EQL || typed.Op == token.NEQ {
				operands = []ast.Expr{typed.X, typed.Y}
			}
		case *ast.CaseClause:
			operands = typed.List
		case *ast.CallExpr:
			if !isStateConversion(typed) && !isStoreWrite(typed) {
				operands = typed.Args
			}
		case *ast.SelectorExpr:
			reads = reads || typed.Sel.Name == "HasAdministrativeState"
		}
		for _, operand := range operands {
			reads = reads || namesNodeState(operand)
		}
		return true
	})
	return reads
}

// isStoreWrite reports whether the call writes a fact: passing a state to it reads none.
func isStoreWrite(call *ast.CallExpr) bool {
	method, isMethod := call.Fun.(*ast.SelectorExpr)
	return isMethod && (method.Sel.Name == "Put" || method.Sel.Name == "PutWithLease")
}

// isStateConversion reports whether the call only changes a value's type: []byte, string or a state type.
func isStateConversion(call *ast.CallExpr) bool {
	switch called := call.Fun.(type) {
	case *ast.ArrayType:
		return true
	case *ast.Ident:
		return called.Name == "string" || called.Name == "NodeState" || called.Name == "NodeAdministrativeState"
	case *ast.SelectorExpr:
		return called.Sel.Name == "NodeState" || called.Sel.Name == "NodeAdministrativeState"
	}
	return false
}

// namesNodeState reports whether the expression is a node state constant or its text, converted or not.
func namesNodeState(expression ast.Expr) bool {
	switch typed := expression.(type) {
	case *ast.Ident:
		return slices.Contains(nodeStateNames, typed.Name)
	case *ast.SelectorExpr:
		return slices.Contains(nodeStateNames, typed.Sel.Name)
	case *ast.BasicLit:
		return slices.Contains([]string{`"alive"`, `"unreachable"`, `"draining"`, `"disabled"`}, typed.Value)
	case *ast.ParenExpr:
		return namesNodeState(typed.X)
	case *ast.CallExpr:
		return isStateConversion(typed) && len(typed.Args) == 1 && namesNodeState(typed.Args[0])
	}
	return false
}
