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
	"security/secret_delivery.go:checkDeliveryNode":     "the administrative state decides delivery (D8)",
	"security/node_reports.go:NodesNotReporting":        "disabled nodes are not waited for",
	"cmd/cca/command_demo_storage_observe.go":           "the demo waits for the node it killed",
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
			if !isFunction || !comparesNodeState(function) {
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

// comparesNodeState reports whether the function has an ==, != or case with a node state.
func comparesNodeState(function *ast.FuncDecl) bool {
	compares := false
	ast.Inspect(function, func(node ast.Node) bool {
		var operands []ast.Expr
		switch typed := node.(type) {
		case *ast.BinaryExpr:
			if typed.Op == token.EQL || typed.Op == token.NEQ {
				operands = []ast.Expr{typed.X, typed.Y}
			}
		case *ast.CaseClause:
			operands = typed.List
		}
		for _, operand := range operands {
			compares = compares || namesNodeState(operand)
		}
		return true
	})
	return compares
}

// namesNodeState reports whether the expression names a node state constant or its text.
func namesNodeState(expression ast.Expr) bool {
	named := false
	ast.Inspect(expression, func(node ast.Node) bool {
		switch typed := node.(type) {
		case *ast.Ident:
			named = named || slices.Contains(nodeStateNames, typed.Name)
		case *ast.BasicLit:
			named = named || typed.Value == `"alive"` || typed.Value == `"unreachable"` || typed.Value == `"draining"`
		}
		return true
	})
	return named
}
