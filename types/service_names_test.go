// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// minimumCheckedServiceKeyFormats guards the parser itself: fewer matches
// than this means it no longer finds the constructors (140 on 2026-12-02).
const minimumCheckedServiceKeyFormats = 120

// Placeholders a key format is rendered with: a service name argument and any
// other dynamic argument, each a whole segment in a well-formed key.
const (
	renderedServiceNamePlaceholder = "\x00name\x00"
	renderedDynamicPlaceholder     = "\x00dynamic\x00"
)

// formatVerbPattern matches the verbs used in key formats.
var formatVerbPattern = regexp.MustCompile(`%[sdvq]`)

// serviceNameParameters are the parameter names that carry a service name;
// "name" counts only in a function whose name holds "Service".
var serviceNameParameters = map[string]bool{
	"serviceName": true, "service": true, "consumerService": true, "exportedService": true, "targetService": true,
}

// serviceFactScanPrefixes are the service fact families split left to right
// by SplitServiceFactKey; the segment after the name must be a field root.
var serviceFactScanPrefixes = []string{ScanDesiredServices, ScanEffectiveServices, ScanObservedServices,
	ScanIntentUserServices, ScanIntentAutoscalerServices, ScanDerivedServices}

// splitFromEndTrailingSegments lists, by the rendered path before the name,
// every family whose name is followed by a fixed number of segments that are
// neither reserved nor impossible in a name, so it is split from the end (D8).
var splitFromEndTrailingSegments = map[string]int{
	ScanEndpoints:                           2, // endpoint/service/{name}/{instance}/{port}
	PrefixObserved + "/metric/service/":     1, // observed/metric/service/{name}/{metric}
	PrefixObserved + "/cloud/loadbalancer/": 1, // observed/cloud/loadbalancer/{name}/{address|state}
}

// serviceKeyFormat is one format call in package types whose arguments hold
// a service name, rendered with placeholders.
type serviceKeyFormat struct {
	functionName string // the constructor holding the call
	keyFormat    string // the unquoted format literal
	renderedKey  string // the format with the prefix constant and placeholders filled in
}

// collectStringConstants returns the value of every constant in the parsed
// files that is declared as a plain string literal (the Prefix* constants).
func collectStringConstants(parsedFiles []*ast.File) map[string]string {
	constantValues := make(map[string]string)
	for _, parsedFile := range parsedFiles {
		ast.Inspect(parsedFile, func(node ast.Node) bool {
			valueSpec, isValueSpec := node.(*ast.ValueSpec)
			if !isValueSpec {
				return true
			}
			for valueIndex, constantName := range valueSpec.Names {
				if valueIndex < len(valueSpec.Values) {
					if literal, isLiteral := valueSpec.Values[valueIndex].(*ast.BasicLit); isLiteral && literal.Kind == token.STRING {
						constantValues[constantName.Name], _ = strconv.Unquote(literal.Value)
					}
				}
			}
			return true
		})
	}
	return constantValues
}

// collectServiceKeyFormats parses every non-test file of package types and
// returns each format call that embeds a service name, in file order.
func collectServiceKeyFormats(t *testing.T) []serviceKeyFormat {
	t.Helper()
	sourcePaths, globError := filepath.Glob("*.go")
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
	constantValues := collectStringConstants(parsedFiles)
	var serviceKeyFormats []serviceKeyFormat
	for _, parsedFile := range parsedFiles {
		for _, declaration := range parsedFile.Decls {
			if function, isFunction := declaration.(*ast.FuncDecl); isFunction {
				serviceKeyFormats = append(serviceKeyFormats, serviceKeyFormatsInFunction(t, function, constantValues)...)
			}
		}
	}
	return serviceKeyFormats
}

// functionServiceNameParameters returns the parameters of function that carry
// a service name.
func functionServiceNameParameters(function *ast.FuncDecl) map[string]bool {
	nameParameters := make(map[string]bool)
	for _, parameterField := range function.Type.Params.List {
		for _, parameterName := range parameterField.Names {
			if serviceNameParameters[parameterName.Name] ||
				(parameterName.Name == "name" && strings.Contains(function.Name.Name, "Service")) {
				nameParameters[parameterName.Name] = true
			}
		}
	}
	return nameParameters
}

// serviceKeyFormatsInFunction renders every format call in function whose
// verbs take a service name parameter. A format holding "service/%s" without
// one fails the test: its service name parameter is not recognised.
func serviceKeyFormatsInFunction(t *testing.T, function *ast.FuncDecl, constantValues map[string]string) []serviceKeyFormat {
	nameParameters := functionServiceNameParameters(function)
	var functionFormats []serviceKeyFormat
	ast.Inspect(function, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall || len(call.Args) < 2 {
			return true
		}
		formatLiteral, isLiteral := call.Args[0].(*ast.BasicLit)
		if !isLiteral || formatLiteral.Kind != token.STRING {
			return true
		}
		keyFormat, unquoteError := strconv.Unquote(formatLiteral.Value)
		if unquoteError != nil || strings.Contains(keyFormat, " ") {
			return true // not a format, or a message rather than a key
		}
		renderedKey, holdsServiceName := renderKeyFormat(keyFormat, call.Args[1:], nameParameters, constantValues)
		if holdsServiceName {
			functionFormats = append(functionFormats, serviceKeyFormat{function.Name.Name, keyFormat, renderedKey})
		} else if strings.Contains(keyFormat, "service/%s") {
			t.Errorf("%s builds %q: no recognised service name parameter (serviceNameParameters)", function.Name.Name, keyFormat)
		}
		return true
	})
	return functionFormats
}

// renderKeyFormat fills the verbs of keyFormat: a leading constant by its
// value, a service name parameter by renderedServiceNamePlaceholder, anything
// else by renderedDynamicPlaceholder. holdsServiceName reports a name verb.
func renderKeyFormat(keyFormat string, arguments []ast.Expr, nameParameters map[string]bool, constantValues map[string]string) (string, bool) {
	argumentIndex := 0
	holdsServiceName := false
	renderedKey := formatVerbPattern.ReplaceAllStringFunc(keyFormat, func(string) string {
		replacement := renderedDynamicPlaceholder
		if argumentIndex < len(arguments) {
			if identifier, isIdentifier := arguments[argumentIndex].(*ast.Ident); isIdentifier {
				if constantValue, isConstant := constantValues[identifier.Name]; isConstant && argumentIndex == 0 {
					replacement = constantValue
				} else if nameParameters[identifier.Name] {
					replacement = renderedServiceNamePlaceholder
					holdsServiceName = true
				}
			}
		}
		argumentIndex++
		return replacement
	})
	return renderedKey, holdsServiceName
}

// serviceNameSegmentProblem returns why the segments after a service name at
// nameIndex do not keep one key to one service, or "" when they do.
func serviceNameSegmentProblem(keySegments []string, nameIndex int) string {
	pathBeforeName := strings.Join(keySegments[:nameIndex], "/") + "/"
	if trailingSegmentCount, splitFromEnd := splitFromEndTrailingSegments[pathBeforeName]; splitFromEnd {
		if len(keySegments)-nameIndex-1 == trailingSegmentCount {
			return ""
		}
		return "split from the end with " + strconv.Itoa(trailingSegmentCount) + " trailing segments, but has " +
			strconv.Itoa(len(keySegments)-nameIndex-1)
	}
	if nameIndex == len(keySegments)-1 {
		return ""
	}
	nextSegment := keySegments[nameIndex+1]
	if slices.Contains(serviceFactScanPrefixes, pathBeforeName) {
		if serviceFieldRoots[nextSegment] {
			return ""
		}
		return "field root " + strconv.Quote(nextSegment) + " is not in serviceFieldRoots"
	}
	if nextSegment == renderedDynamicPlaceholder || nextSegment == renderedServiceNamePlaceholder || nextSegment == "" {
		return "a dynamic segment follows the name; list the family in splitFromEndTrailingSegments"
	}
	if reservedServiceNameSegments[nextSegment] || !serviceNameSegmentPattern.MatchString(nextSegment) {
		return ""
	}
	return "segment " + strconv.Quote(nextSegment) + " after the name is neither reserved nor impossible in a name"
}

// TestEveryServiceKeyConstructorUsesARegisteredRoot: spec service-naming, "A
// new key without a registered root" (D1, D8 and its 2026-12-02 decisions).
// Every key format in package types that holds a service name must keep one
// key to one service: a service fact field starts with a registered root; in
// any other family the next segment is reserved, impossible in a name (not a
// DNS label), or the family is split from the end with a fixed segment count.
func TestEveryServiceKeyConstructorUsesARegisteredRoot(t *testing.T) {
	serviceKeyFormats := collectServiceKeyFormats(t)
	for _, keyFormat := range serviceKeyFormats {
		keySegments := strings.Split(keyFormat.renderedKey, "/")
		for segmentIndex, keySegment := range keySegments {
			if strings.Contains(keySegment, renderedServiceNamePlaceholder) && keySegment != renderedServiceNamePlaceholder {
				t.Errorf("%s builds %q: the service name shares a segment with other text", keyFormat.functionName, keyFormat.keyFormat)
			} else if keySegment == renderedServiceNamePlaceholder {
				if problem := serviceNameSegmentProblem(keySegments, segmentIndex); problem != "" {
					t.Errorf("%s builds %q: %s", keyFormat.functionName, keyFormat.keyFormat, problem)
				}
			}
		}
	}
	t.Logf("checked %d service key formats against %d field roots", len(serviceKeyFormats), len(serviceFieldRoots))
	if len(serviceKeyFormats) < minimumCheckedServiceKeyFormats {
		t.Errorf("checked only %d service key formats; the parser no longer finds the constructors", len(serviceKeyFormats))
	}
	for rootName := range serviceFieldRoots {
		if !reservedServiceNameSegments[rootName] {
			t.Errorf("field root %q is not a reserved service name segment", rootName)
		}
	}
}

// roundTripServiceNames are the names every round-trip test builds keys for:
// flat, a flat name equal to a root, two and three segments, and a name whose
// later segment is a final field segment but not a root.
var roundTripServiceNames = []string{"web", "image", "port", "payments", "payments/checkout", "payments/checkout/api", "payments/cpu"}

// TestSplitServiceFactKeyRoundTrip: spec service-naming, "Hierarchical name
// and nested field", "Overlapping names give the same answer every time" and
// "Endpoint and VIP keys of a nested service" (D2, D8).
func TestSplitServiceFactKeyRoundTrip(t *testing.T) {
	servicePrefixes := []string{ScanDesiredServices, ScanEffectiveServices, ScanObservedServices,
		ScanIntentUserServices, ScanIntentAutoscalerServices, ScanDerivedServices}
	fieldPaths := []string{"", "resources/cpu", "scale/horizontal/max", "expose/8080/external",
		"config/file//etc/app.conf", "config/env/image", "tag/team", "placement/zone/maxSkew", "init/0/exec",
		"probe/readiness/port", "rollout/history/3", "cloud_identity/aws/mount_path"}
	for rootName := range serviceFieldRoots {
		fieldPaths = append(fieldPaths, rootName)
	}
	slices.Sort(fieldPaths)
	for _, servicePrefix := range servicePrefixes {
		for _, serviceName := range roundTripServiceNames {
			for _, fieldPath := range fieldPaths {
				factKey := servicePrefix + serviceName
				if fieldPath != "" {
					factKey += "/" + fieldPath
				}
				gotName, gotField, isServiceKey := SplitServiceFactKey(factKey, servicePrefix)
				if !isServiceKey || gotName != serviceName || gotField != fieldPath {
					t.Errorf("SplitServiceFactKey(%q) = (%q, %q, %v), want (%q, %q, true)",
						factKey, gotName, gotField, isServiceKey, serviceName, fieldPath)
				}
			}
		}
	}
	for _, constructorKey := range []string{KeyDesiredServiceImage("payments/checkout"),
		KeyEffectiveServiceResourcesCPU("payments/checkout"), KeyIntentUserServiceInstances("payments/checkout")} {
		if gotName, _, _ := SplitServiceFactKey(constructorKey, scanPrefixOfServiceFactKey(constructorKey)); gotName != "payments/checkout" {
			t.Errorf("constructor key %q split to service %q, want payments/checkout", constructorKey, gotName)
		}
	}
	for _, notServiceKey := range []string{"desired/service/", "desired/volume/web/size", "desired/service//image", "desired/service/web//x"} {
		if _, _, isServiceKey := SplitServiceFactKey(notServiceKey, ScanDesiredServices); isServiceKey {
			t.Errorf("SplitServiceFactKey(%q) accepted a key that is not a service key", notServiceKey)
		}
	}
}

// scanPrefixOfServiceFactKey returns the service fact family prefix a
// constructor key starts with, longest first so intent layers win.
func scanPrefixOfServiceFactKey(factKey string) string {
	for _, servicePrefix := range []string{ScanIntentUserServices, ScanIntentAutoscalerServices,
		ScanDesiredServices, ScanEffectiveServices, ScanObservedServices, ScanDerivedServices} {
		if strings.HasPrefix(factKey, servicePrefix) {
			return servicePrefix
		}
	}
	return ""
}

// TestSplitServiceKeyFromEndRoundTrip: spec service-naming, "Endpoint and VIP
// keys of a nested service" (D8). Endpoint, metric and VIP keys built by their
// constructors split back to the same name.
func TestSplitServiceKeyFromEndRoundTrip(t *testing.T) {
	metricPrefix := PrefixObserved + "/metric/service/"
	for _, serviceName := range roundTripServiceNames {
		endpointKey := KeyEndpoint(serviceName, "payments-checkout-1", 8080)
		gotName, instanceID, portText, isServiceKey := SplitServiceEndpointKey(endpointKey)
		if !isServiceKey || gotName != serviceName || instanceID != "payments-checkout-1" || portText != "8080" {
			t.Errorf("SplitServiceEndpointKey(%q) = (%q, %q, %q, %v), want (%q, payments-checkout-1, 8080, true)",
				endpointKey, gotName, instanceID, portText, isServiceKey, serviceName)
		}
		metricKey := KeyObservedMetric(serviceName, "cpu")
		gotName, trailingSegments, isServiceKey := SplitServiceKeyFromEnd(metricKey, metricPrefix, 1)
		if !isServiceKey || gotName != serviceName || !slices.Equal(trailingSegments, []string{"cpu"}) {
			t.Errorf("SplitServiceKeyFromEnd(%q) = (%q, %v, %v), want (%q, [cpu], true)",
				metricKey, gotName, trailingSegments, isServiceKey, serviceName)
		}
		for vipKey, wantPortKey := range map[string]bool{KeyNetworkVIPService(serviceName): false, KeyNetworkVIPServicePort(serviceName): true} {
			gotVIPName, gotPortKey, isVIPKey := SplitServiceVIPKey(vipKey)
			if !isVIPKey || gotVIPName != serviceName || gotPortKey != wantPortKey {
				t.Errorf("SplitServiceVIPKey(%q) = (%q, %v, %v), want (%q, %v, true)",
					vipKey, gotVIPName, gotPortKey, isVIPKey, serviceName, wantPortKey)
			}
		}
	}
	for _, notEndpointKey := range []string{ScanEndpoints + "web/8080", ScanEndpoints + "web//8080", "desired/service/web/a/8080"} {
		if _, _, _, isServiceKey := SplitServiceEndpointKey(notEndpointKey); isServiceKey {
			t.Errorf("SplitServiceEndpointKey(%q) accepted a key that is not an endpoint key", notEndpointKey)
		}
	}
	for _, notVIPKey := range []string{ScanNetworkVIPs, ScanNetworkVIPs + "web//port", "network/dns/web"} {
		if _, _, isVIPKey := SplitServiceVIPKey(notVIPKey); isVIPKey {
			t.Errorf("SplitServiceVIPKey(%q) accepted a key that is not a VIP key", notVIPKey)
		}
	}
}

// TestSplitServiceKeyAtSubKeyRoundTrip: export, import and derived cloud load
// balancer keys split at their per-service sub-key, reserved (allow, uses) or
// not a DNS label (applied_hash), for every round-trip name (D8 decisions).
func TestSplitServiceKeyAtSubKeyRoundTrip(t *testing.T) {
	for _, serviceName := range roundTripServiceNames {
		subKeyCases := []struct {
			factKey        string // key built by its constructor
			servicePrefix  string // the family's scan prefix
			wantSubKeyPath string // the expected path after the name
		}{
			{KeyExportService(serviceName), PrefixExport, ""},
			{KeyExportServiceAllowTenant(serviceName, "team-a"), PrefixExport, "allow/team-a"},
			{KeyImportService(serviceName, "payments/checkout"), PrefixImport, "uses/payments/checkout"},
			{KeyDerivedCloudLBAppliedHashForPort(serviceName, 443), ScanDerivedCloudLoadBalancers, "applied_hash/443"},
			{KeyDerivedCloudLBPendingOperation(serviceName), ScanDerivedCloudLoadBalancers, "pending_operation"},
		}
		for _, subKeyCase := range subKeyCases {
			gotName, gotSubKeyPath, isServiceKey := SplitServiceKeyAtSubKey(subKeyCase.factKey, subKeyCase.servicePrefix)
			if !isServiceKey || gotName != serviceName || gotSubKeyPath != subKeyCase.wantSubKeyPath {
				t.Errorf("SplitServiceKeyAtSubKey(%q) = (%q, %q, %v), want (%q, %q, true)",
					subKeyCase.factKey, gotName, gotSubKeyPath, isServiceKey, serviceName, subKeyCase.wantSubKeyPath)
			}
		}
	}
}

// TestValidateServiceNameFieldRoots: spec service-naming, "Valid hierarchical
// names", "Name with a reserved segment" and "Name segment that is not a DNS
// label" (D3, D8). Errors name the service and the offending segment.
func TestValidateServiceNameFieldRoots(t *testing.T) {
	for _, validName := range []string{"web", "image", "port", "payments/checkout", "frontend/web",
		"payments/checkout/api", "payments/cpu", "payments/path", "a1/b-2/" + strings.Repeat("c", 63)} {
		if validationError := ValidateServiceName(validName); validationError != nil {
			t.Errorf("ValidateServiceName(%q) = %v, want nil", validName, validationError)
		}
	}
	offendingSegmentByInvalidName := map[string]string{
		"web/image": "image", "web/instances": "instances", "payments/checkout/image": "image",
		"payments/scale": "scale", "payments/port": "port", "payments/allow/t1": "allow", "web/uses": "uses",
		"payments/check.out": "check.out",
		"Payments/checkout":  "Payments", "payments/check out": "check out", "payments/check_out": "check_out",
		"web//api": `""`, "web/": `""`, "": `""`, "payments/-checkout": "-checkout",
		"payments/" + strings.Repeat("c", 64): strings.Repeat("c", 64),
	}
	for invalidName, offendingSegment := range offendingSegmentByInvalidName {
		validationError := ValidateServiceName(invalidName)
		if validationError == nil || !strings.Contains(validationError.Error(), offendingSegment) ||
			!strings.Contains(validationError.Error(), strconv.Quote(invalidName)) {
			t.Errorf("ValidateServiceName(%q) = %v, want an error naming the name and segment %s", invalidName, validationError, offendingSegment)
		}
	}
	for rootName := range reservedServiceNameSegments {
		if validationError := ValidateServiceName("team/" + rootName); validationError == nil {
			t.Errorf("ValidateServiceName(%q) = nil, want the reserved segment %q refused", "team/"+rootName, rootName)
		}
	}
}

// ownerHintText is the part of the D3' error that suggests a flat name with an
// owner instead of a nested one.
const ownerHintText = "owner"

// TestValidateServiceNameIsOneLabel: spec service-naming, "Valid names",
// "Nested name" and "Name that is not a DNS label" (M230 D3'). A service name
// is one DNS label; a name with "/" is refused naming it and suggesting owner.
func TestValidateServiceNameIsOneLabel(t *testing.T) {
	for _, validName := range []string{"checkout", "web", "payments-api", "image", "port", strings.Repeat("c", 63)} {
		if validationError := ValidateServiceName(validName); validationError != nil {
			t.Errorf("ValidateServiceName(%q) = %v, want nil", validName, validationError)
		}
	}
	for _, nestedName := range []string{"payments/checkout", "web/image", "payments/checkout/api"} {
		validationError := ValidateServiceName(nestedName)
		if validationError == nil || !strings.Contains(validationError.Error(), strconv.Quote(nestedName)) ||
			!strings.Contains(validationError.Error(), ownerHintText) {
			t.Errorf("ValidateServiceName(%q) = %v, want an error naming it and suggesting %s", nestedName, validationError, ownerHintText)
		}
	}
	for _, invalidLabel := range []string{"check.out", "Checkout", "check_out", "check out", strings.Repeat("c", 64), "", "-web"} {
		validationError := ValidateServiceName(invalidLabel)
		if validationError == nil || !strings.Contains(validationError.Error(), strconv.Quote(invalidLabel)) {
			t.Errorf("ValidateServiceName(%q) = %v, want an error naming it", invalidLabel, validationError)
		}
	}
}
