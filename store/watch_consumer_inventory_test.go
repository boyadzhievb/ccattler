// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package store

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Every production watch consumer is classified and tested (M305 D6, spec
// fact-store-watches). The scan finds each point that acquires a store
// watch, directly or through a helper that hands out a watch channel, and
// fails on one the inventory does not list. A direct watch is a three-argument
// .Watch( call whose third argument is a WatchOption literal or a name holding
// one: a parameter or variable of that type, or a name assigned a literal
// (user decision 2026-12-11; the event projector passes a variable).

// watchConsumerKind classifies a watch acquisition point.
type watchConsumerKind string

const (
	// watchConsumerIncremental applies event contents to state it holds; on a
	// marker it drops the stream and resyncs (M298).
	watchConsumerIncremental watchConsumerKind = "incremental"
	// watchConsumerTriggerOnly uses events only as wake-ups and reads the full
	// state in every cycle; on a marker it runs a full cycle (M305 D5).
	watchConsumerTriggerOnly watchConsumerKind = "trigger-only"
	// watchConsumerAPIStream forwards events to an API client.
	watchConsumerAPIStream watchConsumerKind = "API stream"
	// watchPassThrough is a helper or store implementation that hands the
	// watch on; the consumers behind it carry the classification.
	watchPassThrough watchConsumerKind = "pass-through"
)

// watchConsumerKey names an acquisition point by file and function; entries
// match by these, not by line, so edits elsewhere in a file do not break them.
type watchConsumerKey struct {
	file     string // file is the source path relative to the module root
	function string // function is "Receiver.name" or "name"
}

// describe renders the key as file function.
func (consumerKey watchConsumerKey) describe() string {
	return consumerKey.file + " " + consumerKey.function
}

// watchConsumerEntry is one inventory entry.
type watchConsumerEntry struct {
	key              watchConsumerKey  // key is the acquisition point
	kind             watchConsumerKind // kind is its classification
	owner            string            // owner is the owning milestone(s); empty for pass-through
	behaviouralTests []string          // behaviouralTests are "package-directory/TestName"; none for pass-through
}

// watchConsumerInventory lists every production watch acquisition point. It
// is the authority for the "Watch consumers" table in
// design/graphs/CALL_GRAPH.md, which the graph sub-case checks against it.
var watchConsumerInventory = []watchConsumerEntry{
	{key: watchConsumerKey{"agent/agent.go", "Agent.runWatchLoop"}, kind: watchConsumerTriggerOnly, owner: "M305",
		behaviouralTests: []string{"agent/TestAgentRunsFullCycleOnEveryOverflowMarker"}},
	{key: watchConsumerKey{"agent/gate_key_syncer.go", "GateKeySyncer.watchGateTLSFacts"}, kind: watchConsumerTriggerOnly, owner: "M305",
		behaviouralTests: []string{"agent/TestGateKeySyncerSyncsOnOverflowMarker"}},
	{key: watchConsumerKey{"controllers/runner.go", "Runner.setupControllerWatches"}, kind: watchConsumerTriggerOnly, owner: "M305",
		behaviouralTests: []string{"controllers/TestRunnerRunsFullCycleOnEveryOverflowMarker"}},
	{key: watchConsumerKey{"security/envelope_codec.go", "KeyringEnvelopeCodec.RunKeyringWatch"}, kind: watchConsumerTriggerOnly, owner: "M305",
		behaviouralTests: []string{"security/TestKeyringWatchRefreshesOnOverflowMarker"}},
	{key: watchConsumerKey{"controllers/event_projector.go", "EventProjector.watchPrefixWithReconnect"}, kind: watchConsumerIncremental, owner: "M298",
		behaviouralTests: []string{"controllers/TestEventProjectorResyncsWhenReplayOverflows"}},
	// The team watch is classified where it opens its store watch (user decision 2026-12-11).
	{key: watchConsumerKey{"tenant/team_fact_stream.go", "OpenTeamFactStream"}, kind: watchConsumerIncremental, owner: "M296/M298",
		behaviouralTests: []string{"api/TestTeamWatchEndsWhenEventsAreMissed", "api/TestTeamWatchEndsWhenReplayOverflows",
			"api/TestTeamWatchEndsOnIdleStoreAfterMissedEvents"}},
	{key: watchConsumerKey{"api/server.go", "Server.handleAuditFollow"}, kind: watchConsumerAPIStream, owner: "M310",
		behaviouralTests: []string{"api/TestAuditFollowEndsOnIdleStoreAfterMissedEvents"}},
	{key: watchConsumerKey{"api/server.go", "Server.handleEventStream"}, kind: watchConsumerAPIStream, owner: "M310",
		behaviouralTests: []string{"api/TestEventStreamEndsOnIdleStoreAfterMissedEvents"}},
	// handleWatch serves the cluster-scope /api/watch; its team watch is OpenTeamFactStream's entry.
	{key: watchConsumerKey{"api/server.go", "Server.handleWatch"}, kind: watchConsumerAPIStream, owner: "M310",
		behaviouralTests: []string{"api/TestClusterWatchEndsOnIdleStoreAfterMissedEvents"}},
	{key: watchConsumerKey{"api/watch_multiplexer.go", "WatchMultiplexer.createSharedWatcher"}, kind: watchConsumerAPIStream, owner: "M310",
		behaviouralTests: []string{"api/TestClusterWatchLaggingReaderDoesNotAffectOthers", "api/TestClusterWatchesRecoverWhenTheSharedWatchEnds"}},
	{key: watchConsumerKey{"api/server.go", "Server.openWatchStream"}, kind: watchPassThrough},
	{key: watchConsumerKey{"api/watch_multiplexer.go", "WatchMultiplexer.Subscribe"}, kind: watchPassThrough},
	{key: watchConsumerKey{"security/envelope_codec.go", "KeyringEnvelopeCodec.subscribeKeyringWatch"}, kind: watchPassThrough},
	{key: watchConsumerKey{"security/authorized_store.go", "AuthorizedStore.Watch"}, kind: watchPassThrough},
	{key: watchConsumerKey{"chaos/partitioned_store.go", "PartitionedStore.Watch"}, kind: watchPassThrough},
	{key: watchConsumerKey{"store/memory.go", "MemoryStore.Watch"}, kind: watchPassThrough},
	{key: watchConsumerKey{"store/etcd.go", "EtcdStore.Watch"}, kind: watchPassThrough},
}

// storeWatchMethodName is the StateStore method that opens a watch; calls to
// it are found by the direct rule, never as helper calls.
const storeWatchMethodName = "Watch"

// storeWatchArgumentCount is the number of arguments of StateStore.Watch.
const storeWatchArgumentCount = 3

// watchConsumerGraphPath is the call graph holding the "Watch consumers" table.
const watchConsumerGraphPath = "design/graphs/CALL_GRAPH.md"

// watchConsumerGraphHeading is the heading text of the table's section.
const watchConsumerGraphHeading = "Watch consumers"

// watchConsumerGraphColumns is the number of columns of a table row.
const watchConsumerGraphColumns = 5

// parsedGoFile is one parsed production source file.
type parsedGoFile struct {
	relativePath     string    // relativePath is the path relative to the module root, with forward slashes
	packageDirectory string    // packageDirectory is the file's directory relative to the module root
	syntax           *ast.File // syntax is the parsed file
}

// watchHelper is a production function that returns a watch channel.
type watchHelper struct {
	key              watchConsumerKey // key is where the helper is declared
	packageDirectory string           // packageDirectory is the helper's package directory
	packageName      string           // packageName is the helper's declared package name
	name             string           // name is the function or method name
	isMethod         bool             // isMethod is true for a method helper
}

// watchAcquisition is one call that acquires a watch.
type watchAcquisition struct {
	key  watchConsumerKey // key is the enclosing file and function
	line int              // line is the call's line
	via  string           // via names the direct Watch or the helper called
}

// watchScanContext is what the scan needs to resolve names across packages.
type watchScanContext struct {
	fileSet    *token.FileSet // fileSet positions every parsed file
	modulePath string         // modulePath is the module's import path
}

// storePackageQualifier returns how file refers to package store: "" inside
// package store, else its import name ("store" by default).
func (scanContext watchScanContext) storePackageQualifier(sourceFile parsedGoFile) string {
	if sourceFile.packageDirectory == "store" {
		return ""
	}
	return scanContext.importNameFor(sourceFile, "store", "store")
}

// importNameFor returns the name sourceFile gives the package in
// packageDirectory: its alias, or defaultName when imported without one; ""
// when the file does not import it.
func (scanContext watchScanContext) importNameFor(sourceFile parsedGoFile, packageDirectory string, defaultName string) string {
	wantedPath := scanContext.modulePath + "/" + packageDirectory
	for _, importSpec := range sourceFile.syntax.Imports {
		importPath, unquoteError := strconv.Unquote(importSpec.Path.Value)
		if unquoteError != nil || importPath != wantedPath {
			continue
		}
		if importSpec.Name != nil {
			return importSpec.Name.Name
		}
		return defaultName
	}
	return ""
}

// isStoreTypeExpression reports whether expression names store.<typeName>
// (or <typeName> inside package store).
func isStoreTypeExpression(expression ast.Expr, storeQualifier string, typeName string) bool {
	if storeQualifier == "" {
		typeIdent, isIdent := expression.(*ast.Ident)
		return isIdent && typeIdent.Name == typeName
	}
	selector, isSelector := expression.(*ast.SelectorExpr)
	if !isSelector || selector.Sel.Name != typeName {
		return false
	}
	packageIdent, isIdent := selector.X.(*ast.Ident)
	return isIdent && packageIdent.Name == storeQualifier
}

// returnsWatchChannel reports whether function returns a <-chan store.Event.
func returnsWatchChannel(function *ast.FuncDecl, storeQualifier string) bool {
	if function.Type.Results == nil {
		return false
	}
	for _, result := range function.Type.Results.List {
		channelType, isChannel := result.Type.(*ast.ChanType)
		if isChannel && channelType.Dir == ast.RECV && isStoreTypeExpression(channelType.Value, storeQualifier, "Event") {
			return true
		}
	}
	return false
}

// watchFunctionKey returns "Receiver.name" for a method (pointer and type
// parameters stripped) and "name" for a function.
func watchFunctionKey(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return function.Name.Name
	}
	receiverType := function.Recv.List[0].Type
	if starExpr, isPointer := receiverType.(*ast.StarExpr); isPointer {
		receiverType = starExpr.X
	}
	switch genericType := receiverType.(type) {
	case *ast.IndexExpr:
		receiverType = genericType.X
	case *ast.IndexListExpr:
		receiverType = genericType.X
	}
	if receiverIdent, isIdent := receiverType.(*ast.Ident); isIdent {
		return receiverIdent.Name + "." + function.Name.Name
	}
	return function.Name.Name
}

// findWatchHelpers returns every production function returning a watch channel.
func findWatchHelpers(scanContext watchScanContext, sourceFiles []parsedGoFile) []watchHelper {
	var helpers []watchHelper
	for _, sourceFile := range sourceFiles {
		storeQualifier := scanContext.storePackageQualifier(sourceFile)
		for _, declaration := range sourceFile.syntax.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || !returnsWatchChannel(function, storeQualifier) {
				continue
			}
			helpers = append(helpers, watchHelper{
				key:              watchConsumerKey{file: sourceFile.relativePath, function: watchFunctionKey(function)},
				packageDirectory: sourceFile.packageDirectory,
				packageName:      sourceFile.syntax.Name.Name,
				name:             function.Name.Name,
				isMethod:         function.Recv != nil,
			})
		}
	}
	return helpers
}

// watchOptionNames returns the identifiers that hold a store.WatchOption in
// node: parameters and variables of that type, and names assigned a
// WatchOption literal (the event projector builds its options this way).
func watchOptionNames(node ast.Node, storeQualifier string) map[string]bool {
	optionNames := make(map[string]bool)
	isOptionLiteral := func(expression ast.Expr) bool {
		literal, isLiteral := expression.(*ast.CompositeLit)
		return isLiteral && isStoreTypeExpression(literal.Type, storeQualifier, "WatchOption")
	}
	ast.Inspect(node, func(inner ast.Node) bool {
		switch declaration := inner.(type) {
		case *ast.Field:
			if isStoreTypeExpression(declaration.Type, storeQualifier, "WatchOption") {
				for _, fieldName := range declaration.Names {
					optionNames[fieldName.Name] = true
				}
			}
		case *ast.ValueSpec:
			for valueIndex, valueName := range declaration.Names {
				typed := declaration.Type != nil && isStoreTypeExpression(declaration.Type, storeQualifier, "WatchOption")
				if typed || (valueIndex < len(declaration.Values) && isOptionLiteral(declaration.Values[valueIndex])) {
					optionNames[valueName.Name] = true
				}
			}
		case *ast.AssignStmt:
			for assignedIndex, assigned := range declaration.Lhs {
				assignedIdent, isIdent := assigned.(*ast.Ident)
				if isIdent && assignedIndex < len(declaration.Rhs) && isOptionLiteral(declaration.Rhs[assignedIndex]) {
					optionNames[assignedIdent.Name] = true
				}
			}
		}
		return true
	})
	return optionNames
}

// isDirectStoreWatch reports whether call is X.Watch(ctx, key, option) with a
// WatchOption literal or a name holding one as its third argument; that
// leaves out Controller.Watch() and the etcd client's own Watch.
func isDirectStoreWatch(call *ast.CallExpr, storeQualifier string, optionNames map[string]bool) bool {
	selector, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector || selector.Sel.Name != storeWatchMethodName || len(call.Args) != storeWatchArgumentCount || call.Ellipsis.IsValid() {
		return false
	}
	switch optionArgument := call.Args[storeWatchArgumentCount-1].(type) {
	case *ast.CompositeLit:
		return isStoreTypeExpression(optionArgument.Type, storeQualifier, "WatchOption")
	case *ast.Ident:
		return optionNames[optionArgument.Name]
	default:
		return false
	}
}

// indexWatchHelpersByName maps each helper name to its helpers; store Watch
// implementations are left out, since the direct rule finds their calls.
func indexWatchHelpersByName(helpers []watchHelper) map[string][]watchHelper {
	helpersByName := make(map[string][]watchHelper, len(helpers))
	for _, helper := range helpers {
		if helper.name != storeWatchMethodName {
			helpersByName[helper.name] = append(helpersByName[helper.name], helper)
		}
	}
	return helpersByName
}

// calledWatchHelper returns the helper call calls, if any: a method helper by
// name on any receiver, a function helper by its package's import name, or
// unqualified inside its own package.
func calledWatchHelper(scanContext watchScanContext, sourceFile parsedGoFile, call *ast.CallExpr, helpersByName map[string][]watchHelper) (watchHelper, bool) {
	switch callee := call.Fun.(type) {
	case *ast.Ident:
		for _, helper := range helpersByName[callee.Name] {
			if !helper.isMethod && sourceFile.packageDirectory == helper.packageDirectory {
				return helper, true
			}
		}
	case *ast.SelectorExpr:
		for _, helper := range helpersByName[callee.Sel.Name] {
			if helper.isMethod {
				return helper, true
			}
			packageIdent, isIdent := callee.X.(*ast.Ident)
			importName := scanContext.importNameFor(sourceFile, helper.packageDirectory, helper.packageName)
			if isIdent && importName != "" && packageIdent.Name == importName {
				return helper, true
			}
		}
	}
	return watchHelper{}, false
}

// findWatchAcquisitions returns every direct store watch and every helper
// call in the parsed files, by enclosing function.
func findWatchAcquisitions(scanContext watchScanContext, sourceFiles []parsedGoFile, helpers []watchHelper) []watchAcquisition {
	var acquisitions []watchAcquisition
	helpersByName := indexWatchHelpersByName(helpers)
	for _, sourceFile := range sourceFiles {
		storeQualifier := scanContext.storePackageQualifier(sourceFile)
		for _, declaration := range sourceFile.syntax.Decls {
			enclosingFunction := "<package level>"
			if function, isFunction := declaration.(*ast.FuncDecl); isFunction {
				enclosingFunction = watchFunctionKey(function)
			}
			enclosingKey := watchConsumerKey{file: sourceFile.relativePath, function: enclosingFunction}
			optionNames := watchOptionNames(declaration, storeQualifier)
			ast.Inspect(declaration, func(inner ast.Node) bool {
				call, isCall := inner.(*ast.CallExpr)
				if !isCall {
					return true
				}
				line := scanContext.fileSet.Position(call.Pos()).Line
				if isDirectStoreWatch(call, storeQualifier, optionNames) {
					acquisitions = append(acquisitions, watchAcquisition{key: enclosingKey, line: line, via: "direct store Watch"})
				} else if helper, isHelperCall := calledWatchHelper(scanContext, sourceFile, call, helpersByName); isHelperCall {
					acquisitions = append(acquisitions, watchAcquisition{key: enclosingKey, line: line, via: "helper " + helper.key.function})
				}
				return true
			})
		}
	}
	return acquisitions
}

// behaviouralTestExists reports whether "directory/TestName" names a test
// function declared in a _test.go file of that directory under moduleRoot.
func behaviouralTestExists(moduleRoot string, behaviouralTest string) (bool, error) {
	testDirectory, testName := path.Split(behaviouralTest)
	testFiles, globError := filepath.Glob(filepath.Join(moduleRoot, filepath.FromSlash(testDirectory), "*_test.go"))
	if globError != nil {
		return false, globError
	}
	fileSet := token.NewFileSet()
	for _, testFile := range testFiles {
		parsedTestFile, parseError := parser.ParseFile(fileSet, testFile, nil, parser.SkipObjectResolution)
		if parseError != nil {
			return false, parseError
		}
		for _, declaration := range parsedTestFile.Decls {
			if function, isFunction := declaration.(*ast.FuncDecl); isFunction && function.Recv == nil && function.Name.Name == testName {
				return true, nil
			}
		}
	}
	return false, nil
}

// validateWatchConsumerEntry returns what is wrong with one entry's fields:
// a pass-through has no owner or test; a classified entry has an owner and
// tests that exist; no kind may be listed without a test (M310 D6).
func validateWatchConsumerEntry(moduleRoot string, entry watchConsumerEntry) []string {
	entryName := entry.key.describe()
	switch entry.kind {
	case watchPassThrough:
		if entry.owner != "" || len(entry.behaviouralTests) > 0 {
			return []string{"pass-through entry " + entryName + " names an owner or a test; the consumers behind it carry them"}
		}
		return nil
	case watchConsumerIncremental, watchConsumerTriggerOnly, watchConsumerAPIStream:
	default:
		return []string{fmt.Sprintf("entry %s has unknown kind %q", entryName, entry.kind)}
	}
	if entry.owner == "" {
		return []string{"entry " + entryName + " names no owning milestone"}
	}
	if len(entry.behaviouralTests) == 0 {
		return []string{"entry " + entryName + " names no behavioural test"}
	}
	var problems []string
	for _, behaviouralTest := range entry.behaviouralTests {
		testExists, lookupError := behaviouralTestExists(moduleRoot, behaviouralTest)
		switch {
		case lookupError != nil:
			problems = append(problems, "entry "+entryName+": "+lookupError.Error())
		case !testExists:
			problems = append(problems, "entry "+entryName+" names behavioural test "+behaviouralTest+", which does not exist")
		}
	}
	return problems
}

// checkWatchConsumerInventory scans the parsed files and returns every
// unlisted acquisition point (file, function, line), every entry that
// matches no code, and every entry whose fields are wrong.
func checkWatchConsumerInventory(scanContext watchScanContext, moduleRoot string, sourceFiles []parsedGoFile, inventory []watchConsumerEntry) []string {
	helpers := findWatchHelpers(scanContext, sourceFiles)
	foundPoints := make(map[watchConsumerKey]bool)
	for _, helper := range helpers {
		foundPoints[helper.key] = true
	}
	listed := make(map[watchConsumerKey]bool, len(inventory))
	for _, entry := range inventory {
		listed[entry.key] = true
	}
	var violations []string
	for _, acquisition := range findWatchAcquisitions(scanContext, sourceFiles, helpers) {
		foundPoints[acquisition.key] = true
		if !listed[acquisition.key] {
			violations = append(violations, fmt.Sprintf("unlisted watch acquisition point %s:%d %s (%s)",
				acquisition.key.file, acquisition.line, acquisition.key.function, acquisition.via))
		}
	}
	for _, helper := range helpers {
		if !listed[helper.key] {
			violations = append(violations, "unlisted watch helper "+helper.key.describe()+": list it as pass-through")
		}
	}
	for _, entry := range inventory {
		if !foundPoints[entry.key] {
			violations = append(violations, "inventory entry "+entry.key.describe()+" matches no watch acquisition point: remove it")
		}
		violations = append(violations, validateWatchConsumerEntry(moduleRoot, entry)...)
	}
	slices.Sort(violations)
	return slices.Compact(violations)
}

// readModulePath returns the module path declared in moduleRoot/go.mod.
func readModulePath(moduleRoot string) (string, error) {
	goModContent, readError := os.ReadFile(filepath.Join(moduleRoot, "go.mod")) // #nosec G304 -- the repository's own go.mod
	if readError != nil {
		return "", readError
	}
	for _, goModLine := range strings.Split(string(goModContent), "\n") {
		if modulePath, isModuleLine := strings.CutPrefix(strings.TrimSpace(goModLine), "module "); isModuleLine {
			return strings.TrimSpace(modulePath), nil
		}
	}
	return "", fmt.Errorf("%s/go.mod declares no module", moduleRoot)
}

// isSkippedSourceDirectory reports whether the walk skips a directory: hidden
// directories, testdata, vendor and node_modules hold no production code.
func isSkippedSourceDirectory(directoryName string) bool {
	return strings.HasPrefix(directoryName, ".") || directoryName == "testdata" || directoryName == "vendor" || directoryName == "node_modules"
}

// parseProductionSources parses every non-test Go file under moduleRoot.
func parseProductionSources(fileSet *token.FileSet, moduleRoot string) ([]parsedGoFile, error) {
	var sourceFiles []parsedGoFile
	walkError := filepath.WalkDir(moduleRoot, func(walkedPath string, entry fs.DirEntry, entryError error) error {
		if entryError != nil {
			return entryError
		}
		if entry.IsDir() {
			if walkedPath != moduleRoot && isSkippedSourceDirectory(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(walkedPath, ".go") || strings.HasSuffix(walkedPath, "_test.go") {
			return nil
		}
		relativePath, relativeError := filepath.Rel(moduleRoot, walkedPath)
		if relativeError != nil {
			return relativeError
		}
		syntax, parseError := parser.ParseFile(fileSet, walkedPath, nil, parser.SkipObjectResolution)
		if parseError != nil {
			return parseError
		}
		slashPath := filepath.ToSlash(relativePath)
		sourceFiles = append(sourceFiles, parsedGoFile{relativePath: slashPath, packageDirectory: path.Dir(slashPath), syntax: syntax})
		return nil
	})
	return sourceFiles, walkError
}

// parseSyntheticSources parses in-memory sources keyed by module-relative path.
func parseSyntheticSources(t *testing.T, fileSet *token.FileSet, sourcesByPath map[string]string) []parsedGoFile {
	t.Helper()
	sourcePaths := make([]string, 0, len(sourcesByPath))
	for sourcePath := range sourcesByPath {
		sourcePaths = append(sourcePaths, sourcePath)
	}
	slices.Sort(sourcePaths)
	sourceFiles := make([]parsedGoFile, 0, len(sourcePaths))
	for _, sourcePath := range sourcePaths {
		syntax, parseError := parser.ParseFile(fileSet, sourcePath, sourcesByPath[sourcePath], parser.SkipObjectResolution)
		if parseError != nil {
			t.Fatalf("%s: %v", sourcePath, parseError)
		}
		sourceFiles = append(sourceFiles, parsedGoFile{relativePath: sourcePath, packageDirectory: path.Dir(sourcePath), syntax: syntax})
	}
	return sourceFiles
}

// watchConsumerGraphRow is one row of the graph's "Watch consumers" table.
type watchConsumerGraphRow struct {
	key              watchConsumerKey  // key is the row's file and function (the line is not compared)
	kind             watchConsumerKind // kind is the row's classification
	behaviouralTests []string          // behaviouralTests are the row's tests, comma-separated in the cell; none for a dash
	owner            string            // owner is the row's owning milestone(s), "" for none
}

// normalizeGraphCell trims a table cell and its backticks; a dash means none.
func normalizeGraphCell(cell string) string {
	trimmedCell := strings.Trim(strings.TrimSpace(cell), "`")
	if trimmedCell == "—" || trimmedCell == "-" || trimmedCell == "none" {
		return ""
	}
	return trimmedCell
}

// splitGraphTestCell returns the tests of a comma-separated test cell, each
// trimmed of spaces and backticks; nil for an empty cell or a dash.
func splitGraphTestCell(cell string) []string {
	var behaviouralTests []string
	for _, testCell := range strings.Split(cell, ",") {
		if behaviouralTest := normalizeGraphCell(testCell); behaviouralTest != "" {
			behaviouralTests = append(behaviouralTests, behaviouralTest)
		}
	}
	return behaviouralTests
}

// parseWatchConsumerGraphTable returns the rows of the first table after the
// "Watch consumers" heading in graphPath, or an error when there is none.
func parseWatchConsumerGraphTable(graphPath string) ([]watchConsumerGraphRow, error) {
	graphFile, openError := os.Open(graphPath) // #nosec G304 -- the repository's call graph
	if openError != nil {
		return nil, openError
	}
	defer func() { _ = graphFile.Close() }()
	var rows []watchConsumerGraphRow
	inSection, inTable := false, false
	lineScanner := bufio.NewScanner(graphFile)
	for lineScanner.Scan() {
		graphLine := strings.TrimSpace(lineScanner.Text())
		if strings.HasPrefix(graphLine, "#") {
			if inTable {
				break
			}
			inSection = strings.TrimSpace(strings.TrimLeft(graphLine, "#")) == watchConsumerGraphHeading
			continue
		}
		if !inSection || !strings.HasPrefix(graphLine, "|") {
			if inTable {
				break
			}
			continue
		}
		cells := strings.Split(strings.Trim(graphLine, "|"), "|")
		if !inTable || strings.HasPrefix(strings.TrimSpace(cells[0]), "---") {
			inTable = true // the header row, then the separator row
			continue
		}
		if len(cells) != watchConsumerGraphColumns {
			return nil, fmt.Errorf("%s: row %q has %d cells, want %d", graphPath, graphLine, len(cells), watchConsumerGraphColumns)
		}
		pointParts := strings.Split(normalizeGraphCell(cells[0]), ":")
		if len(pointParts) < 2 {
			return nil, fmt.Errorf("%s: acquisition point %q is not file:function:line", graphPath, cells[0])
		}
		rows = append(rows, watchConsumerGraphRow{
			key:              watchConsumerKey{file: pointParts[0], function: pointParts[1]},
			kind:             watchConsumerKind(normalizeGraphCell(cells[1])),
			behaviouralTests: splitGraphTestCell(cells[3]),
			owner:            normalizeGraphCell(cells[4]),
		})
	}
	if scanError := lineScanner.Err(); scanError != nil {
		return nil, scanError
	}
	if !inTable {
		return nil, fmt.Errorf("%s has no %q table", graphPath, watchConsumerGraphHeading)
	}
	return rows, nil
}

// compareGraphWithInventory returns every graph row missing, extra, or
// differing from the inventory in classification, test or owner.
func compareGraphWithInventory(rows []watchConsumerGraphRow, inventory []watchConsumerEntry) []string {
	rowsByKey := make(map[watchConsumerKey]watchConsumerGraphRow, len(rows))
	var differences []string
	for _, row := range rows {
		if _, duplicate := rowsByKey[row.key]; duplicate {
			differences = append(differences, "graph index lists "+row.key.describe()+" twice")
		}
		rowsByKey[row.key] = row
	}
	for _, entry := range inventory {
		row, present := rowsByKey[entry.key]
		delete(rowsByKey, entry.key)
		switch {
		case !present:
			differences = append(differences, "graph index has no row for "+entry.key.describe())
		case row.kind != entry.kind || !slices.Equal(row.behaviouralTests, entry.behaviouralTests) || row.owner != entry.owner:
			differences = append(differences, fmt.Sprintf("graph row %s: %q, %q, %q; inventory: %q, %q, %q", entry.key.describe(),
				row.kind, row.behaviouralTests, row.owner, entry.kind, entry.behaviouralTests, entry.owner))
		}
	}
	for extraKey := range rowsByKey {
		differences = append(differences, "graph row "+extraKey.describe()+" matches no inventory entry")
	}
	slices.Sort(differences)
	return differences
}

// syntheticModulePrefix is the import path prefix of the synthetic sources.
const syntheticModulePrefix = "github.com/boyadzhievb/ccattler"

// syntheticDirectWatchSource is a consumer that watches the store directly.
const syntheticDirectWatchSource = `package sample
import (
	"context"
	"github.com/boyadzhievb/ccattler/store"
)
func consumeDirectly(ctx context.Context, factStore store.StateStore) {
	_, _ = factStore.Watch(ctx, "desired/", store.WatchOption{Prefix: true})
}
`

// syntheticHelperSource hands out a watch channel from another package.
const syntheticHelperSource = `package helpers
import (
	"context"
	"github.com/boyadzhievb/ccattler/store"
)
func OpenSampleStream(ctx context.Context, factStore store.StateStore) <-chan store.Event {
	eventChannel, _ := factStore.Watch(ctx, "desired/", store.WatchOption{Prefix: true})
	return eventChannel
}
`

// syntheticHelperCallerSource takes a watch through the helper package.
const syntheticHelperCallerSource = `package consumer
import (
	"context"
	samplehelpers "github.com/boyadzhievb/ccattler/sample/helpers"
	"github.com/boyadzhievb/ccattler/store"
)
func consumeThroughHelper(ctx context.Context, factStore store.StateStore) {
	for range samplehelpers.OpenSampleStream(ctx, factStore) {
	}
}
`

// TestEveryProductionWatchConsumerIsClassified: spec fact-store-watches,
// "Every production watch consumer is classified and tested" (M305 D6).
// Watch acquisitions match the inventory, unlisted watches and helper calls
// and missing behavioural tests fail, and the call graph's index matches.
func TestEveryProductionWatchConsumerIsClassified(t *testing.T) {
	moduleRoot, rootError := filepath.Abs("..")
	if rootError != nil {
		t.Fatal(rootError)
	}
	modulePath, modulePathError := readModulePath(moduleRoot)
	if modulePathError != nil {
		t.Fatal(modulePathError)
	}
	t.Run("real inventory", func(t *testing.T) {
		scanContext := watchScanContext{fileSet: token.NewFileSet(), modulePath: modulePath}
		sourceFiles, parseError := parseProductionSources(scanContext.fileSet, moduleRoot)
		if parseError != nil {
			t.Fatal(parseError)
		}
		for _, violation := range checkWatchConsumerInventory(scanContext, moduleRoot, sourceFiles, watchConsumerInventory) {
			t.Errorf("watch consumer inventory: %s", violation)
		}
	})
	t.Run("unlisted call fails", func(t *testing.T) {
		scanContext := watchScanContext{fileSet: token.NewFileSet(), modulePath: syntheticModulePrefix}
		sourceFiles := parseSyntheticSources(t, scanContext.fileSet, map[string]string{"sample/direct.go": syntheticDirectWatchSource})
		violations := checkWatchConsumerInventory(scanContext, moduleRoot, sourceFiles, nil)
		wantViolation := "unlisted watch acquisition point sample/direct.go:7 consumeDirectly (direct store Watch)"
		if !slices.Contains(violations, wantViolation) {
			t.Errorf("violations %q, want %q", violations, wantViolation)
		}
	})
	t.Run("unlisted helper call fails", func(t *testing.T) {
		scanContext := watchScanContext{fileSet: token.NewFileSet(), modulePath: syntheticModulePrefix}
		sourceFiles := parseSyntheticSources(t, scanContext.fileSet, map[string]string{
			"sample/helpers/helpers.go":   syntheticHelperSource,
			"sample/consumer/consumer.go": syntheticHelperCallerSource,
		})
		helperOnly := []watchConsumerEntry{{key: watchConsumerKey{"sample/helpers/helpers.go", "OpenSampleStream"}, kind: watchPassThrough}}
		violations := checkWatchConsumerInventory(scanContext, moduleRoot, sourceFiles, helperOnly)
		wantViolations := []string{"unlisted watch acquisition point sample/consumer/consumer.go:8 consumeThroughHelper (helper OpenSampleStream)"}
		if !slices.Equal(violations, wantViolations) {
			t.Errorf("violations %q, want %q", violations, wantViolations)
		}
	})
	t.Run("missing test fails", func(t *testing.T) {
		scanContext := watchScanContext{fileSet: token.NewFileSet(), modulePath: syntheticModulePrefix}
		sourceFiles := parseSyntheticSources(t, scanContext.fileSet, map[string]string{"sample/direct.go": syntheticDirectWatchSource})
		missingTestEntry := watchConsumerEntry{key: watchConsumerKey{"sample/direct.go", "consumeDirectly"}, kind: watchConsumerTriggerOnly,
			owner: "M305", behaviouralTests: []string{"agent/TestThisTestDoesNotExist"}}
		violations := checkWatchConsumerInventory(scanContext, moduleRoot, sourceFiles, []watchConsumerEntry{missingTestEntry})
		wantViolations := []string{"entry sample/direct.go consumeDirectly names behavioural test agent/TestThisTestDoesNotExist, which does not exist"}
		if !slices.Equal(violations, wantViolations) {
			t.Errorf("violations %q, want %q", violations, wantViolations)
		}
	})
	t.Run("API stream without test fails", func(t *testing.T) {
		scanContext := watchScanContext{fileSet: token.NewFileSet(), modulePath: syntheticModulePrefix}
		sourceFiles := parseSyntheticSources(t, scanContext.fileSet, map[string]string{"sample/direct.go": syntheticDirectWatchSource})
		untestedStreamEntry := watchConsumerEntry{key: watchConsumerKey{"sample/direct.go", "consumeDirectly"}, kind: watchConsumerAPIStream,
			owner: "M310"}
		violations := checkWatchConsumerInventory(scanContext, moduleRoot, sourceFiles, []watchConsumerEntry{untestedStreamEntry})
		wantViolations := []string{"entry sample/direct.go consumeDirectly names no behavioural test"}
		if !slices.Equal(violations, wantViolations) {
			t.Errorf("violations %q, want %q", violations, wantViolations)
		}
	})
	t.Run("graph index matches inventory", func(t *testing.T) {
		rows, tableError := parseWatchConsumerGraphTable(filepath.Join(moduleRoot, filepath.FromSlash(watchConsumerGraphPath)))
		if tableError != nil {
			t.Fatal(tableError)
		}
		for _, difference := range compareGraphWithInventory(rows, watchConsumerInventory) {
			t.Errorf("%s: %s", watchConsumerGraphPath, difference)
		}
	})
}
