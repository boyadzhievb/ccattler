// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package controllers_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/controllers"
	"github.com/boyadzhievb/ccattler/security"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/tenant"
	"github.com/boyadzhievb/ccattler/types"
)

// markerJobInstanceID is the stopped job instance the deletion paths remove.
const markerJobInstanceID = "checkout-j1"

// markerDeletionPaths are the only functions that may delete the job marker
// (derived/instance/{id}/job_owner), keyed by file under the repository root:
// instance GC's per-instance change group, /api/gc's one transaction, and the
// shared builder of a fenced per-instance deletion transaction.
var markerDeletionPaths = map[string]string{
	"controllers/instance_gc.go": "buildInstanceDeletionChanges",
	"api/handler_gc.go":          "deleteInstanceFactsAtomically",
	"store/fenced_deletion.go":   "BuildFencedDeletion",
}

// fencedDeletionCallers are the only callers of store.BuildFencedDeletion,
// each deleting one whole instance (marker and mapping together, checked by
// the behavioural subtests): /api/gc and the tenant garbage collector. A new
// caller fails the guard until it is classified here.
var fencedDeletionCallers = map[string]string{
	"api/handler_gc.go":                     "deleteInstanceFactsAtomically",
	"tenant/garbage_collector_instances.go": "deleteInstanceAtomically",
}

// markerKeyReferences are the production functions allowed to name the job
// marker's key builder, none of them a delete: the job controller writes it,
// secret delivery and team visibility read it. A new reference fails the
// guard until it is classified here.
var markerKeyReferences = map[string]string{
	"controllers/job.go":             "buildJobInstanceCreationChanges",
	"security/secret_delivery.go":    "checkInstanceIsServiceInstance",
	"tenant/instance_attribution.go": "resolveInstanceAtOneRevision",
}

// reviewedComputedKeyDeletes are computed-key deletes in files that also
// scan derived/instance/, reviewed as never reaching that prefix. A new one
// fails the guard until it is reviewed here.
var reviewedComputedKeyDeletes = map[string]string{
	"controllers/endpoint.go:computeEndpointDiffChanges": "keys are built under endpoint/service/",
	"controllers/rollout_facts.go:remove":                "keys come from rolloutFieldKeys, derived/service/ builders",
}

// TestJobMarkerIsDeletedOnlyWithItsMapping: design D7's closed-world test
// (decision A, 2026-12-08). Instance GC and /api/gc delete a job instance's
// marker only together with its mapping, and no other production code
// deletes the marker: neither by its key builder nor through keys taken
// from a derived/instance/ scan, by Delete or by a transaction or change op.
// The tenant garbage collector (decision A) deletes it the same way.
func TestJobMarkerIsDeletedOnlyWithItsMapping(t *testing.T) {
	t.Run("instance GC", assertInstanceGCDeletesMarkerWithMapping)
	t.Run("manual GC", assertManualGCDeletesMarkerWithMapping)
	t.Run("tenant GC", assertTenantGCDeletesMarkerWithMapping)
	t.Run("source guard", func(t *testing.T) {
		for _, violation := range findMarkerDeletionViolations(t, repositoryRoot(t)) {
			t.Error(violation)
		}
	})
}

// stoppedJobInstanceFacts are a stopped job instance named like service
// checkout: mapping, marker and the usual instance facts.
func stoppedJobInstanceFacts() map[string]string {
	return map[string]string{
		types.KeyObservedInstance(markerJobInstanceID):        "",
		types.KeyObservedInstanceService(markerJobInstanceID): "checkout",
		types.KeyObservedInstanceState(markerJobInstanceID):   string(types.InstanceStopped),
		types.KeyDerivedJobInstanceOwner(markerJobInstanceID): "checkout",
		types.KeyDerivedInstanceImage(markerJobInstanceID):    "nginx:1.28",
		types.KeyPlacementInstance(markerJobInstanceID):       "node-1",
	}
}

// assertInstanceGCDeletesMarkerWithMapping: instance GC's changes delete the
// marker in the same atomic group as the mapping.
func assertInstanceGCDeletesMarkerWithMapping(t *testing.T) {
	var scannedFacts []store.Fact
	for factKey, factValue := range stoppedJobInstanceFacts() {
		scannedFacts = append(scannedFacts, store.Fact{Key: factKey, Value: []byte(factValue)})
	}
	// The runner hands controllers key-sorted scans; store.FactsWithPrefix relies on it.
	slices.SortFunc(scannedFacts, func(left, right store.Fact) int { return strings.Compare(left.Key, right.Key) })
	instanceGC := controllers.NewInstanceGCController()
	instanceGC.NowFunc = func() time.Time { return time.Now().Add(instanceGC.RetentionPeriod) }
	changes, reconcileError := instanceGC.Reconcile(context.Background(), scannedFacts)
	if reconcileError != nil {
		t.Fatal(reconcileError)
	}
	groupByDeletedKey := make(map[string]string)
	for _, change := range changes {
		if change.Type == store.OpDelete {
			groupByDeletedKey[change.Key] = change.Group
		}
	}
	markerGroup, deletesMarker := groupByDeletedKey[types.KeyDerivedJobInstanceOwner(markerJobInstanceID)]
	mappingGroup, deletesMapping := groupByDeletedKey[types.KeyObservedInstanceService(markerJobInstanceID)]
	if !deletesMarker || !deletesMapping || markerGroup == "" || markerGroup != mappingGroup {
		t.Errorf("instance GC deletes marker %v (group %q) and mapping %v (group %q), want both in one group",
			deletesMarker, markerGroup, deletesMapping, mappingGroup)
	}
}

// transactionRecordingStore records the delete ops of every transaction
// and every direct Delete, to check how the marker is deleted.
type transactionRecordingStore struct {
	store.StateStore              // StateStore is the memory store serving every call
	recordMutex        sync.Mutex // recordMutex guards the records below
	transactionDeletes [][]string // transactionDeletes are the deleted keys of each transaction
	directDeletes      []string   // directDeletes are the keys deleted by Delete
}

// Transaction records the transaction's delete ops and runs it.
func (recordingStore *transactionRecordingStore) Transaction(ctx context.Context, compares []store.Compare, onSuccess []store.Op, onFailure []store.Op) (bool, error) {
	var deletedKeys []string
	for _, operation := range onSuccess {
		if operation.Type == store.OpDelete {
			deletedKeys = append(deletedKeys, operation.Key)
		}
	}
	recordingStore.recordMutex.Lock()
	recordingStore.transactionDeletes = append(recordingStore.transactionDeletes, deletedKeys)
	recordingStore.recordMutex.Unlock()
	return recordingStore.StateStore.Transaction(ctx, compares, onSuccess, onFailure)
}

// Delete records the key and deletes it.
func (recordingStore *transactionRecordingStore) Delete(ctx context.Context, factKey string) error {
	recordingStore.recordMutex.Lock()
	recordingStore.directDeletes = append(recordingStore.directDeletes, factKey)
	recordingStore.recordMutex.Unlock()
	return recordingStore.StateStore.Delete(ctx, factKey)
}

// assertManualGCDeletesMarkerWithMapping: POST /api/gc deletes the marker
// only inside a transaction that also deletes the mapping.
func assertManualGCDeletesMarkerWithMapping(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	for factKey, factValue := range stoppedJobInstanceFacts() {
		if _, putError := memoryStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	recordingStore := &transactionRecordingStore{StateStore: memoryStore}
	apiServer := api.NewServer(recordingStore)
	apiAuthorizer := security.NewAPIAuthorizer()
	apiAuthorizer.Grant("user:gc-admin", security.CapabilityClusterAdmin, security.ScopeCluster)
	apiServer.SetAPIAuthorizer(apiAuthorizer)
	gcAdmin := security.Principal{Kind: security.PrincipalKindUser, Name: "gc-admin"}
	request := httptest.NewRequest(http.MethodPost, "/api/gc", nil)
	request = request.WithContext(security.WithPrincipal(security.WithPrincipalStruct(request.Context(), gcAdmin), "user:gc-admin"))
	responseRecorder := httptest.NewRecorder()
	apiServer.Handler().ServeHTTP(responseRecorder, request)
	if responseRecorder.Code != http.StatusOK {
		t.Fatalf("POST /api/gc: HTTP %d %s", responseRecorder.Code, responseRecorder.Body.String())
	}
	assertMarkerDeletedWithMapping(t, "/api/gc", memoryStore, recordingStore)
}

// assertTenantGCDeletesMarkerWithMapping: deleting tenant payments, which
// owns checkout, deletes the job instance's marker only inside a transaction
// that also deletes the mapping.
func assertTenantGCDeletesMarkerWithMapping(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	tenantFacts := stoppedJobInstanceFacts()
	tenantFacts[types.KeyDesiredTenant("payments")] = ""
	tenantFacts[types.KeyDesiredTenantState("payments")] = "active"
	tenantFacts[types.KeyDesiredService("checkout")] = ""
	tenantFacts[types.KeyDesiredServiceOwner("checkout")] = "payments"
	for factKey, factValue := range tenantFacts {
		if _, putError := memoryStore.Put(ctx, factKey, []byte(factValue)); putError != nil {
			t.Fatal(putError)
		}
	}
	recordingStore := &transactionRecordingStore{StateStore: memoryStore}
	if _, deleteError := tenant.NewGarbageCollector(recordingStore, tenant.NewTenantRegistry(recordingStore)).DeleteTenantResources(ctx, "payments"); deleteError != nil {
		t.Fatal(deleteError)
	}
	assertMarkerDeletedWithMapping(t, "tenant GC", memoryStore, recordingStore)
}

// assertMarkerDeletedWithMapping checks a deletion path's record: the marker
// was deleted, never by a direct Delete, and only in a transaction that also
// deleted the mapping.
func assertMarkerDeletedWithMapping(t *testing.T, pathName string, memoryStore *store.MemoryStore, recordingStore *transactionRecordingStore) {
	t.Helper()
	markerKey, mappingKey := types.KeyDerivedJobInstanceOwner(markerJobInstanceID), types.KeyObservedInstanceService(markerJobInstanceID)
	if slices.Contains(recordingStore.directDeletes, markerKey) {
		t.Errorf("%s deleted the marker with a direct Delete", pathName)
	}
	markerDeleted := false
	for _, deletedKeys := range recordingStore.transactionDeletes {
		if slices.Contains(deletedKeys, markerKey) {
			markerDeleted = true
			if !slices.Contains(deletedKeys, mappingKey) {
				t.Errorf("%s deleted the marker in a transaction without the mapping: %v", pathName, deletedKeys)
			}
		}
	}
	if _, getError := memoryStore.Get(context.Background(), markerKey); !markerDeleted || getError == nil {
		t.Errorf("%s did not delete the stopped job instance's marker (in a transaction %v)", pathName, markerDeleted)
	}
}

// repositoryRoot returns the module root, the parent of this package.
func repositoryRoot(t *testing.T) string {
	t.Helper()
	rootPath, absoluteError := filepath.Abs("..")
	if absoluteError != nil {
		t.Fatal(absoluteError)
	}
	return rootPath
}

// minimumScannedSourceFiles guards the walk: fewer files mean it no longer
// reaches the production sources.
const minimumScannedSourceFiles = 200

// findMarkerDeletionViolations parses every production Go file under
// rootPath and returns each place that can delete the job marker outside
// markerDeletionPaths, and each unclassified reference to its key builder.
func findMarkerDeletionViolations(t *testing.T, rootPath string) []string {
	t.Helper()
	var violations []string
	scannedFileCount := 0
	walkError := filepath.WalkDir(rootPath, func(sourcePath string, entry fs.DirEntry, walkError error) error {
		if walkError != nil {
			return walkError
		}
		if entry.IsDir() && (entry.Name() == "vendor" || entry.Name() == "testdata" || strings.HasPrefix(entry.Name(), ".")) {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(sourcePath, ".go") || strings.HasSuffix(sourcePath, "_test.go") {
			return nil
		}
		relativePath, _ := filepath.Rel(rootPath, sourcePath)
		parsedFile, parseError := parser.ParseFile(token.NewFileSet(), sourcePath, nil, 0)
		if parseError != nil {
			return parseError
		}
		scannedFileCount++
		violations = append(violations, markerViolationsInFile(filepath.ToSlash(relativePath), parsedFile)...)
		return nil
	})
	if walkError != nil {
		t.Fatal(walkError)
	}
	if scannedFileCount < minimumScannedSourceFiles {
		t.Fatalf("the guard parsed only %d production files", scannedFileCount)
	}
	return violations
}

// markerViolationsInFile checks one file. A delete counts when its key is
// the marker builder, or a computed key (not a types.Key* builder, not a
// literal) in a file that scans derived/instance/: such keys can include
// the marker. Both are allowed only in markerDeletionPaths.
func markerViolationsInFile(relativePath string, parsedFile *ast.File) []string {
	scansDerivedInstances := fileScansDerivedInstances(parsedFile)
	var violations []string
	for _, declaration := range parsedFile.Decls {
		function, isFunction := declaration.(*ast.FuncDecl)
		if !isFunction || function.Body == nil {
			continue
		}
		location := relativePath + ":" + function.Name.Name
		if referencesMarkerBuilder(function.Body) && markerKeyReferences[relativePath] != function.Name.Name &&
			markerDeletionPaths[relativePath] != function.Name.Name {
			violations = append(violations, location+" names the job marker key; classify it in markerKeyReferences")
		}
		if callsFunctionNamed(function.Body, "BuildFencedDeletion") && fencedDeletionCallers[relativePath] != function.Name.Name {
			violations = append(violations, location+" builds a fenced deletion; classify it in fencedDeletionCallers")
		}
		if markerDeletionPaths[relativePath] == function.Name.Name {
			continue
		}
		for _, deletedKey := range collectDeletedKeyExpressions(function.Body) {
			_, isReviewed := reviewedComputedKeyDeletes[location]
			if isMarkerBuilderCall(deletedKey) || (scansDerivedInstances && isComputedKey(deletedKey) && !isReviewed) {
				violations = append(violations, location+" can delete the job marker outside instance GC and /api/gc")
			}
		}
	}
	return violations
}

// callsFunctionNamed reports whether body calls a function or method named
// functionName.
func callsFunctionNamed(body *ast.BlockStmt, functionName string) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		if call, isCall := node.(*ast.CallExpr); isCall {
			switch callee := call.Fun.(type) {
			case *ast.SelectorExpr:
				found = found || callee.Sel.Name == functionName
			case *ast.Ident:
				found = found || callee.Name == functionName
			}
		}
		return !found
	})
	return found
}

// fileScansDerivedInstances reports whether the file names the
// derived/instance/ scan prefix (types.ScanDerivedInstances or the literal).
func fileScansDerivedInstances(parsedFile *ast.File) bool {
	found := false
	ast.Inspect(parsedFile, func(node ast.Node) bool {
		switch typedNode := node.(type) {
		case *ast.SelectorExpr:
			found = found || typedNode.Sel.Name == "ScanDerivedInstances"
		case *ast.BasicLit:
			found = found || strings.Contains(typedNode.Value, "derived/instance")
		}
		return !found
	})
	return found
}

// collectDeletedKeyExpressions returns the key of every delete in body: the
// key argument of a X.Delete(ctx, key) call, and the Key field of a
// composite literal (store.Op, Change) whose Type is OpDelete.
func collectDeletedKeyExpressions(body *ast.BlockStmt) []ast.Expr {
	var deletedKeys []ast.Expr
	ast.Inspect(body, func(node ast.Node) bool {
		switch typedNode := node.(type) {
		case *ast.CallExpr:
			if selector, isSelector := typedNode.Fun.(*ast.SelectorExpr); isSelector && selector.Sel.Name == "Delete" && len(typedNode.Args) == 2 {
				deletedKeys = append(deletedKeys, typedNode.Args[1])
			}
		case *ast.CompositeLit:
			if deletedKey, isDelete := deleteOpKey(typedNode); isDelete {
				deletedKeys = append(deletedKeys, deletedKey)
			}
		}
		return true
	})
	return deletedKeys
}

// deleteOpKey returns the Key field of a composite literal with Type
// OpDelete.
func deleteOpKey(literal *ast.CompositeLit) (ast.Expr, bool) {
	var keyExpression ast.Expr
	isDelete := false
	for _, element := range literal.Elts {
		keyValue, isKeyValue := element.(*ast.KeyValueExpr)
		if !isKeyValue {
			continue
		}
		fieldName, isIdent := keyValue.Key.(*ast.Ident)
		if !isIdent {
			continue
		}
		switch fieldName.Name {
		case "Type":
			if selector, isSelector := keyValue.Value.(*ast.SelectorExpr); isSelector && selector.Sel.Name == "OpDelete" {
				isDelete = true
			}
		case "Key":
			keyExpression = keyValue.Value
		}
	}
	return keyExpression, isDelete && keyExpression != nil
}

// isMarkerBuilderCall reports whether expression calls the marker's key
// builder types.KeyDerivedJobInstanceOwner.
func isMarkerBuilderCall(expression ast.Expr) bool {
	call, isCall := expression.(*ast.CallExpr)
	if !isCall {
		return false
	}
	selector, isSelector := call.Fun.(*ast.SelectorExpr)
	return isSelector && selector.Sel.Name == "KeyDerivedJobInstanceOwner"
}

// isComputedKey reports whether a deleted key is computed rather than one
// named fact: not a types.Key* builder call and not a string literal.
func isComputedKey(expression ast.Expr) bool {
	if _, isLiteral := expression.(*ast.BasicLit); isLiteral {
		return false
	}
	if call, isCall := expression.(*ast.CallExpr); isCall {
		if selector, isSelector := call.Fun.(*ast.SelectorExpr); isSelector {
			if packageName, isIdent := selector.X.(*ast.Ident); isIdent && packageName.Name == "types" && strings.HasPrefix(selector.Sel.Name, "Key") {
				return false
			}
		}
	}
	return true
}

// referencesMarkerBuilder reports whether body names the marker's key
// builder at all.
func referencesMarkerBuilder(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		if selector, isSelector := node.(*ast.SelectorExpr); isSelector && selector.Sel.Name == "KeyDerivedJobInstanceOwner" {
			found = true
		}
		return !found
	})
	return found
}
