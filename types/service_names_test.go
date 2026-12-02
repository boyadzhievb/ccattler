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
// than this means it no longer finds the constructors (121 on 2026-12-02).
const minimumCheckedServiceKeyFormats = 100

// serviceFactKeyFormatPattern captures the field path after the name of a
// service fact key format, e.g. "%s/service/%s/resources/cpu" or
// "%s/autoscaler/service/%s/instances" ("" for the marker "%s/service/%s").
var serviceFactKeyFormatPattern = regexp.MustCompile(`^%s/(?:user/|autoscaler/)?service/%s(?:/(.*))?$`)

// serviceFactPrefixArguments are the prefix constants of the service fact
// families split left to right by SplitServiceFactKey.
var serviceFactPrefixArguments = map[string]bool{
	"PrefixDesired": true, "PrefixEffective": true, "PrefixIntent": true, "PrefixDerived": true, "PrefixObserved": true,
}

// splitFromEndFamily is a key family whose service name is followed by a
// fixed number of segments, so it is split from the end, not by root.
type splitFromEndFamily struct {
	prefixArgument       string // the Prefix* constant passed to Sprintf
	pathBeforeName       string // the literal path between the prefix and the name
	trailingSegmentCount int    // segments after the name, all dynamic
}

// splitFromEndFamilies lists every family with a service name that is not a
// service fact family (D8). The VIP family is checked against the reserved set.
var splitFromEndFamilies = []splitFromEndFamily{
	{"PrefixEndpoint", "/service/", 2},        // endpoint/service/{name}/{instance}/{port}
	{"PrefixObserved", "/metric/service/", 1}, // observed/metric/service/{name}/{metric}
}

// serviceKeyFormat is one Sprintf format in package types that embeds a
// service name, with the function that builds it.
type serviceKeyFormat struct {
	functionName   string // the constructor holding the Sprintf call
	keyFormat      string // the unquoted format literal
	prefixArgument string // identifier of the first Sprintf argument
}

// collectServiceKeyFormats parses every non-test file of package types and
// returns each Sprintf format that contains "service/%s", in file order.
func collectServiceKeyFormats(t *testing.T) []serviceKeyFormat {
	t.Helper()
	sourcePaths, globError := filepath.Glob("*.go")
	if globError != nil {
		t.Fatal(globError)
	}
	var serviceKeyFormats []serviceKeyFormat
	fileSet := token.NewFileSet()
	for _, sourcePath := range sourcePaths {
		if strings.HasSuffix(sourcePath, "_test.go") {
			continue
		}
		parsedFile, parseError := parser.ParseFile(fileSet, sourcePath, nil, 0)
		if parseError != nil {
			t.Fatal(parseError)
		}
		for _, declaration := range parsedFile.Decls {
			if function, isFunction := declaration.(*ast.FuncDecl); isFunction {
				serviceKeyFormats = append(serviceKeyFormats, serviceKeyFormatsInFunction(function)...)
			}
		}
	}
	return serviceKeyFormats
}

// serviceKeyFormatsInFunction returns the service-name formats of every call
// in function whose first two arguments are a string literal and an identifier.
func serviceKeyFormatsInFunction(function *ast.FuncDecl) []serviceKeyFormat {
	var functionFormats []serviceKeyFormat
	ast.Inspect(function, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall || len(call.Args) < 2 {
			return true
		}
		formatLiteral, isLiteral := call.Args[0].(*ast.BasicLit)
		prefixArgument, isIdentifier := call.Args[1].(*ast.Ident)
		if !isLiteral || formatLiteral.Kind != token.STRING || !isIdentifier {
			return true
		}
		keyFormat, unquoteError := strconv.Unquote(formatLiteral.Value)
		if unquoteError == nil && strings.Contains(keyFormat, "service/%s") {
			functionFormats = append(functionFormats, serviceKeyFormat{function.Name.Name, keyFormat, prefixArgument.Name})
		}
		return true
	})
	return functionFormats
}

// unregisteredServiceKeyProblem returns why a service key format breaks the
// one-key-one-service rule, or "" when it keeps it: a service fact field must
// start with a registered root, a VIP suffix must be reserved, and any other
// family must be split from the end with its declared segment count.
func unregisteredServiceKeyProblem(keyFormat serviceKeyFormat) string {
	if formatMatch := serviceFactKeyFormatPattern.FindStringSubmatch(keyFormat.keyFormat); formatMatch != nil &&
		serviceFactPrefixArguments[keyFormat.prefixArgument] {
		fieldRoot := strings.SplitN(formatMatch[1], "/", 2)[0]
		if formatMatch[1] == "" || serviceFieldRoots[fieldRoot] {
			return ""
		}
		return "field root " + strconv.Quote(fieldRoot) + " is not in serviceFieldRoots"
	}
	if vipSuffix, isVIPFormat := strings.CutPrefix(keyFormat.keyFormat, "%s/vip/service/%s"); isVIPFormat && keyFormat.prefixArgument == "PrefixNetwork" {
		if vipSuffix == "" || reservedServiceNameSegments[strings.TrimPrefix(vipSuffix, "/")] {
			return ""
		}
		return "VIP sub-key " + strconv.Quote(vipSuffix) + " is not a reserved service name segment"
	}
	for _, family := range splitFromEndFamilies {
		nameSuffix, inFamily := strings.CutPrefix(keyFormat.keyFormat, "%s"+family.pathBeforeName+"%s")
		if inFamily && keyFormat.prefixArgument == family.prefixArgument {
			if strings.Count(nameSuffix, "/") == family.trailingSegmentCount {
				return ""
			}
			return "suffix " + strconv.Quote(nameSuffix) + " does not have the family's " + strconv.Itoa(family.trailingSegmentCount) + " trailing segments"
		}
	}
	return "service-keyed family is neither split by root, a VIP key, nor listed in splitFromEndFamilies"
}

// TestEveryServiceKeyConstructorUsesARegisteredRoot: spec service-naming, "A
// new key without a registered root" (D1, D8). Every Sprintf format in package
// types that embeds a service name must keep one key to one service.
func TestEveryServiceKeyConstructorUsesARegisteredRoot(t *testing.T) {
	serviceKeyFormats := collectServiceKeyFormats(t)
	for _, keyFormat := range serviceKeyFormats {
		if problem := unregisteredServiceKeyProblem(keyFormat); problem != "" {
			t.Errorf("%s builds %q (prefix %s): %s", keyFormat.functionName, keyFormat.keyFormat, keyFormat.prefixArgument, problem)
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
	if !reservedServiceNameSegments[serviceVIPPortSegment] {
		t.Errorf("VIP port segment %q is not reserved", serviceVIPPortSegment)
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
		gotName, trailingSegments, isServiceKey := SplitServiceKeyFromEnd(endpointKey, ScanEndpoints, 2)
		if !isServiceKey || gotName != serviceName || !slices.Equal(trailingSegments, []string{"payments-checkout-1", "8080"}) {
			t.Errorf("SplitServiceKeyFromEnd(%q) = (%q, %v, %v), want (%q, [payments-checkout-1 8080], true)",
				endpointKey, gotName, trailingSegments, isServiceKey, serviceName)
		}
		metricKey := KeyObservedMetric(serviceName, "cpu")
		gotName, trailingSegments, isServiceKey = SplitServiceKeyFromEnd(metricKey, metricPrefix, 1)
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
		if _, _, isServiceKey := SplitServiceKeyFromEnd(notEndpointKey, ScanEndpoints, 2); isServiceKey {
			t.Errorf("SplitServiceKeyFromEnd(%q) accepted a key that is not an endpoint key", notEndpointKey)
		}
	}
	for _, notVIPKey := range []string{ScanNetworkVIPs, ScanNetworkVIPs + "web//port", "network/dns/web"} {
		if _, _, isVIPKey := SplitServiceVIPKey(notVIPKey); isVIPKey {
			t.Errorf("SplitServiceVIPKey(%q) accepted a key that is not a VIP key", notVIPKey)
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
		"payments/scale": "scale", "payments/port": "port", "payments/check.out": "check.out",
		"Payments/checkout": "Payments", "payments/check out": "check out", "payments/check_out": "check_out",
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
