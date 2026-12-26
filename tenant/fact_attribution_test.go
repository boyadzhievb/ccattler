// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package tenant

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// TestClassifyFactKeyFamilies: every family of the spec (service-keyed and
// instance-keyed) is attributed; cloud load-balancer keys, other
// infrastructure and a made-up area are unattributed (M296 D1).
func TestClassifyFactKeyFamilies(t *testing.T) {
	for _, testCase := range []struct {
		factKey string          // factKey is the key classified
		want    factAttribution // want is the expected classification
	}{
		{types.KeyDesiredServiceImage("checkout"), factAttribution{kind: factServiceKeyed, serviceName: "checkout"}},
		{types.KeyDesiredService("payments/checkout"), factAttribution{kind: factServiceKeyed, serviceName: "payments/checkout"}},
		{types.KeyEffectiveServiceInstances("checkout"), factAttribution{kind: factServiceKeyed, serviceName: "checkout"}},
		{types.KeyObservedServiceLastRequestTime("checkout"), factAttribution{kind: factServiceKeyed, serviceName: "checkout"}},
		{types.KeyDerivedServiceRolloutState("checkout"), factAttribution{kind: factServiceKeyed, serviceName: "checkout"}},
		{types.KeyIntentUserServiceInstances("checkout"), factAttribution{kind: factServiceKeyed, serviceName: "checkout"}},
		{types.KeyIntentAutoscalerServiceInstances("checkout"), factAttribution{kind: factServiceKeyed, serviceName: "checkout"}},
		{types.KeyEndpoint("payments/checkout", "a1", 8080), factAttribution{kind: factServiceKeyed, serviceName: "payments/checkout"}},
		{types.KeyNetworkVIPService("checkout"), factAttribution{kind: factServiceKeyed, serviceName: "checkout"}},
		{types.KeyNetworkVIPServicePort("checkout"), factAttribution{kind: factServiceKeyed, serviceName: "checkout"}},
		{types.KeyObservedInstance("a1"), factAttribution{kind: factInstanceKeyed, instanceID: "a1"}},
		{types.KeyObservedInstanceService("a1"), factAttribution{kind: factInstanceKeyed, instanceID: "a1"}},
		{types.KeyDerivedJobInstanceOwner("a1"), factAttribution{kind: factInstanceKeyed, instanceID: "a1"}},
		{types.KeyPlacementInstance("a1"), factAttribution{kind: factInstanceKeyed, instanceID: "a1"}},
		{types.KeyPlacementNodeInstance("node-1", "a1"), factAttribution{kind: factInstanceKeyed, instanceID: "a1"}},
		{types.KeyNetworkAllocation("a1"), factAttribution{kind: factInstanceKeyed, instanceID: "a1"}},
		{types.KeyObservedInstanceCPU("a1"), factAttribution{kind: factInstanceKeyed, instanceID: "a1"}},
		{types.KeyObservedCloudLoadBalancerAddress("checkout"), factAttribution{kind: factUnattributed}},
		{types.KeyObservedCloudLoadBalancerState("checkout"), factAttribution{kind: factUnattributed}},
		{"derived/cloud/loadbalancer/service/checkout/applied_hash/80", factAttribution{kind: factUnattributed}},
		{"observed/newarea/x", factAttribution{kind: factUnattributed}},
		{types.KeyObservedNodeState("node-1"), factAttribution{kind: factUnattributed}},
		{types.KeyNetworkDNSInstance("a1"), factAttribution{kind: factUnattributed}},
		{types.KeyDerivedSchedulerUnplacedReason("a1"), factAttribution{kind: factUnattributed}},
		{"observed/telemetry/node/node-1/cpu", factAttribution{kind: factUnattributed}},
		{types.ScanObservedInstances, factAttribution{kind: factUnattributed}},
		{types.ScanPlacementsForNode("node-1"), factAttribution{kind: factUnattributed}},
		{"placement/node/node-1", factAttribution{kind: factUnattributed}},
		{"desired/service/", factAttribution{kind: factUnattributed}},
	} {
		if got := classifyFactKey(testCase.factKey); got != testCase.want {
			t.Errorf("classifyFactKey(%q) = %+v, want %+v", testCase.factKey, got, testCase.want)
		}
	}
}

// readableRootPrefixes mirror api/state_access.go readableStateRoots (the
// API package imports tenant, so the list cannot be imported here).
var readableRootPrefixes = []string{
	types.PrefixDesired + "/", types.PrefixEffective + "/", types.PrefixObserved + "/", types.PrefixPlacement + "/",
	types.PrefixEndpoint + "/", types.PrefixIntent + "/", types.PrefixNetwork + "/", types.PrefixDerived + "/", types.PrefixEvent + "/",
}

// hiddenKeyFamilyPrefixes is the explicit list of readable families that
// belong to no owned service and stay hidden from team readers (spec
// service-ownership, "Facts no owned service accounts for are hidden").
var hiddenKeyFamilyPrefixes = []string{
	"desired/cloud/", "desired/cloud_identity/", "desired/cluster/", "desired/connection/", "desired/credential_broker/",
	"desired/cronjob/", "desired/group/", "desired/job/", "desired/node/", "desired/route/", "desired/secret_generation/",
	"desired/tenant/", "desired/volume/",
	"derived/capacity/", "derived/cloud/", "derived/credential/", "derived/crash-loop/", "derived/cronjob/",
	"derived/job/", "derived/network/", "derived/node/", "derived/route/", "derived/scheduler/", "derived/volume/",
	"event/", "intent/keyring/", "network/dns/", "network/node/",
	"observed/cloud/", "observed/credential/", "observed/gate-keys/", "observed/keyring/", "observed/metric/",
	"observed/node/", "observed/telemetry/node/", "observed/tenant/", "observed/volume/",
}

// minimumRenderedKeyFormats guards the parser: fewer renders than this mean
// it no longer finds the key builders.
const minimumRenderedKeyFormats = 300

// TestEveryReadableKeyFamilyIsClassifiedOnPurpose: every key builder and
// scan prefix in package types under a readable root is either in the
// allowlist (attributed, or a scan prefix of or above a family) or on the
// explicit hidden list, so a new family is classified on purpose (M296 D1).
func TestEveryReadableKeyFamilyIsClassifiedOnPurpose(t *testing.T) {
	renderedKeys := renderTypesKeyFormats(t)
	if len(renderedKeys) < minimumRenderedKeyFormats {
		t.Fatalf("rendered only %d key formats from package types; the parser no longer finds the builders", len(renderedKeys))
	}
	for _, renderedKey := range renderedKeys {
		if !slices.ContainsFunc(readableRootPrefixes, func(root string) bool { return strings.HasPrefix(renderedKey, root) }) {
			continue
		}
		if problem := keyClassificationProblem(renderedKey); problem != "" {
			t.Errorf("%q: %s", renderedKey, problem)
		}
	}
	for _, family := range attributableKeyFamilies {
		if slices.ContainsFunc(hiddenKeyFamilyPrefixes, func(hidden string) bool {
			return strings.HasPrefix(family.prefix, hidden) || strings.HasPrefix(hidden, family.prefix)
		}) {
			t.Errorf("family %s overlaps the hidden list", family.prefix)
		}
	}
}

// keyClassificationProblem returns why a rendered key or prefix is neither
// in the allowlist nor on the hidden list, or "" when it is classified.
func keyClassificationProblem(renderedKey string) string {
	if slices.ContainsFunc(hiddenKeyFamilyPrefixes, func(hidden string) bool { return strings.HasPrefix(renderedKey, hidden) }) {
		return ""
	}
	for _, family := range attributableKeyFamilies {
		if strings.HasPrefix(family.prefix, renderedKey) {
			return "" // a scan prefix at or above a family: its keys are classified one by one
		}
		if strings.HasPrefix(renderedKey, family.prefix) {
			if strings.HasSuffix(renderedKey, "/") || classifyFactKey(renderedKey).kind != factUnattributed {
				return ""
			}
			return "lies in family " + family.prefix + " but is not attributed"
		}
	}
	return "is neither in the allowlist (tenant/fact_attribution.go) nor on hiddenKeyFamilyPrefixes"
}

// keyFormatVerbPattern matches the verbs of a key format.
var keyFormatVerbPattern = regexp.MustCompile(`%[sdvq]`)

// renderedArgumentPlaceholder fills every non-constant argument of a key.
const renderedArgumentPlaceholder = "x1"

// renderTypesKeyFormats parses package types and renders every string
// constant and every key builder's return expression, non-constant
// arguments filled with a placeholder segment.
func renderTypesKeyFormats(t *testing.T) []string {
	t.Helper()
	sourcePaths, globError := filepath.Glob(filepath.Join("..", "types", "*.go"))
	if globError != nil {
		t.Fatal(globError)
	}
	var parsedFiles []*ast.File
	for _, sourcePath := range sourcePaths {
		if strings.HasSuffix(sourcePath, "_test.go") {
			continue
		}
		parsedFile, parseError := parser.ParseFile(token.NewFileSet(), sourcePath, nil, 0)
		if parseError != nil {
			t.Fatal(parseError)
		}
		parsedFiles = append(parsedFiles, parsedFile)
	}
	renderer := keyFormatRenderer{constantExpressions: collectConstantExpressions(parsedFiles)}
	var renderedKeys []string
	for constantName := range renderer.constantExpressions {
		if renderedValue, isString := renderer.constantValue(constantName); isString {
			renderedKeys = append(renderedKeys, renderedValue)
		}
	}
	for _, parsedFile := range parsedFiles {
		ast.Inspect(parsedFile, func(node ast.Node) bool {
			if returnStatement, isReturn := node.(*ast.ReturnStmt); isReturn && len(returnStatement.Results) == 1 {
				if renderedValue, isString := renderer.render(returnStatement.Results[0]); isString {
					renderedKeys = append(renderedKeys, renderedValue)
				}
			}
			return true
		})
	}
	slices.Sort(renderedKeys)
	return slices.Compact(renderedKeys)
}

// collectConstantExpressions returns the expression of every package-level
// constant and variable initialised with one value.
func collectConstantExpressions(parsedFiles []*ast.File) map[string]ast.Expr {
	constantExpressions := make(map[string]ast.Expr)
	for _, parsedFile := range parsedFiles {
		for _, declaration := range parsedFile.Decls {
			general, isGeneral := declaration.(*ast.GenDecl)
			if !isGeneral || general.Tok != token.CONST {
				continue
			}
			for _, specification := range general.Specs {
				valueSpec := specification.(*ast.ValueSpec)
				for valueIndex, constantName := range valueSpec.Names {
					if valueIndex < len(valueSpec.Values) {
						constantExpressions[constantName.Name] = valueSpec.Values[valueIndex]
					}
				}
			}
		}
	}
	return constantExpressions
}

// keyFormatRenderer renders string expressions of package types.
type keyFormatRenderer struct {
	constantExpressions map[string]ast.Expr // constantExpressions are the package's constant initialisers
}

// constantValue renders a constant by name; false when it is not a string.
func (renderer keyFormatRenderer) constantValue(constantName string) (string, bool) {
	constantExpression, isConstant := renderer.constantExpressions[constantName]
	if !isConstant {
		return "", false
	}
	return renderer.render(constantExpression)
}

// render evaluates a string expression: literals, constants, "+", and
// fmt.Sprintf with a literal format; any other value is the placeholder.
// false means the expression is not a string built from those parts.
func (renderer keyFormatRenderer) render(expression ast.Expr) (string, bool) {
	switch typedExpression := expression.(type) {
	case *ast.BasicLit:
		if typedExpression.Kind != token.STRING {
			return "", false
		}
		literalValue, unquoteError := strconv.Unquote(typedExpression.Value)
		return literalValue, unquoteError == nil
	case *ast.Ident:
		if constantRender, isConstant := renderer.constantValue(typedExpression.Name); isConstant {
			return constantRender, true
		}
		return renderedArgumentPlaceholder, true
	case *ast.ParenExpr:
		return renderer.render(typedExpression.X)
	case *ast.BinaryExpr:
		if typedExpression.Op != token.ADD {
			return "", false
		}
		leftRender, leftIsString := renderer.render(typedExpression.X)
		rightRender, rightIsString := renderer.render(typedExpression.Y)
		return leftRender + rightRender, leftIsString && rightIsString && strings.Contains(leftRender+rightRender, "/")
	case *ast.CallExpr:
		return renderer.renderSprintf(typedExpression)
	}
	return "", false
}

// renderSprintf renders fmt.Sprintf(literal, args...): each verb takes its
// rendered argument.
func (renderer keyFormatRenderer) renderSprintf(call *ast.CallExpr) (string, bool) {
	selector, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector || selector.Sel.Name != "Sprintf" || len(call.Args) == 0 {
		return "", false
	}
	formatLiteral, isLiteral := call.Args[0].(*ast.BasicLit)
	if !isLiteral || formatLiteral.Kind != token.STRING {
		return "", false
	}
	keyFormat, unquoteError := strconv.Unquote(formatLiteral.Value)
	if unquoteError != nil || strings.Contains(keyFormat, " ") {
		return "", false
	}
	argumentIndex := 1
	return keyFormatVerbPattern.ReplaceAllStringFunc(keyFormat, func(string) string {
		replacement := renderedArgumentPlaceholder
		if argumentIndex < len(call.Args) {
			if argumentRender, isString := renderer.render(call.Args[argumentIndex]); isString {
				replacement = argumentRender
			}
		}
		argumentIndex++
		return replacement
	}), true
}

// TestCompareOnlyTransactionWritesNothing: a compare-only transaction, held
// or failed, changes no revision and sends no watch event on the memory
// store (M296 D2). The etcd store is not reached by the unit tests.
func TestCompareOnlyTransactionWritesNothing(t *testing.T) {
	ctx := context.Background()
	memoryStore := store.NewMemoryStore()
	defer memoryStore.Close()
	_, _ = memoryStore.Put(ctx, types.KeyObservedInstanceService("a1"), []byte("checkout"))
	watchContext, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()
	eventChannel, watchError := memoryStore.Watch(watchContext, "", store.WatchOption{Prefix: true})
	if watchError != nil {
		t.Fatal(watchError)
	}
	revisionBefore, _ := memoryStore.Revision(ctx)
	mappingFact, _ := memoryStore.Get(ctx, types.KeyObservedInstanceService("a1"))
	for _, compares := range [][]store.Compare{
		{{Key: types.KeyObservedInstanceService("a1"), Revision: mappingFact.Revision}, {Key: types.KeyDerivedJobInstanceOwner("a1"), Revision: 0}},
		{{Key: types.KeyObservedInstanceService("a1"), Revision: mappingFact.Revision + 1}},
	} {
		if _, transactionError := memoryStore.Transaction(ctx, compares, nil, nil); transactionError != nil {
			t.Fatal(transactionError)
		}
	}
	if revisionAfter, _ := memoryStore.Revision(ctx); revisionAfter != revisionBefore {
		t.Errorf("compare-only transactions moved the revision from %d to %d", revisionBefore, revisionAfter)
	}
	select {
	case event := <-eventChannel:
		t.Errorf("a compare-only transaction sent a watch event: %+v", event)
	default:
	}
}

// TestInstanceTableClassifiesOnlyMappingsCreatedByMarkerScan: the D3 table
// classifies a mapping only when it was created by the marker scan's
// revision R1; a mapping created later, here between the two scans, is left
// to the single-instance check (M296 D3).
func TestInstanceTableClassifiesOnlyMappingsCreatedByMarkerScan(t *testing.T) {
	scannedTable := classifyScannedInstances(10,
		[]store.Fact{{Key: types.KeyDerivedJobInstanceOwner("j1"), Value: []byte("checkout")}, {Key: types.KeyDerivedInstanceInitPhase("a1")}},
		[]store.Fact{
			{Key: types.KeyObservedInstanceService("a1"), Value: []byte("checkout"), CreateRevision: 5},
			{Key: types.KeyObservedInstanceService("j1"), Value: []byte("checkout"), CreateRevision: 10},
			{Key: types.KeyObservedInstanceService("late"), Value: []byte("checkout"), CreateRevision: 11},
			{Key: types.KeyObservedInstanceState("a1"), Value: []byte("running"), CreateRevision: 5},
		})
	wantTable := map[string]instanceAttribution{
		"a1": {serviceName: "checkout", isServiceInstance: true},
		"j1": {serviceName: "checkout", isServiceInstance: false},
	}
	if len(scannedTable) != len(wantTable) || scannedTable["a1"] != wantTable["a1"] || scannedTable["j1"] != wantTable["j1"] {
		t.Errorf("classifyScannedInstances = %+v, want %+v", scannedTable, wantTable)
	}

	lateCreation := []store.Op{
		{Type: store.OpPut, Key: types.KeyObservedInstanceService("late"), Value: []byte("checkout")},
		{Type: store.OpPut, Key: types.KeyDerivedJobInstanceOwner("late"), Value: []byte("checkout")},
	}
	interleaving := newInterleavingStore(t, interleavingScenario{commitOperations: lateCreation}, readMarkerScan)
	attributionTable, markerScanRevision, scanError := scanInstanceAttributions(context.Background(), interleaving)
	if scanError != nil {
		t.Fatal(scanError)
	}
	if _, classified := attributionTable["late"]; classified || !interleaving.hasCommitted() {
		t.Errorf("a mapping created after the marker scan (R1 %d) was classified from the table: %+v", markerScanRevision, attributionTable)
	}
	if attributionTable[interleavingServiceInstanceID] != (instanceAttribution{serviceName: "checkout", isServiceInstance: true}) {
		t.Errorf("checkout-a1 was not classified as a service instance of checkout: %+v", attributionTable)
	}
}
