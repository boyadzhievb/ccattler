// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package lang

import (
	"fmt"
	"sort"
	"strings"

	"github.com/boyadzhievb/ccattler/types"
)

// maxValidPort is the highest valid TCP/UDP port number.
const maxValidPort = 65535

// LintDiagnostic represents a single lint finding with severity and location.
type LintDiagnostic struct {
	Severity string // "error" or "warning"
	Message  string // human-readable description of the issue
	Line     int    // source line number (0 if not available)
}

// Lint performs static analysis on a parsed AST and returns diagnostics. It
// checks for undefined references, duplicate names, missing required fields,
// and invalid values — without writing anything to the fact store.
func Lint(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	diagnostics = append(diagnostics, lintServiceNames(file)...)
	diagnostics = append(diagnostics, lintGateNames(file)...)
	diagnostics = append(diagnostics, lintDuplicateNames(file)...)
	diagnostics = append(diagnostics, lintMissingRequiredFields(file)...)
	diagnostics = append(diagnostics, lintPortRanges(file)...)
	diagnostics = append(diagnostics, lintUndefinedReferences(file)...)
	diagnostics = append(diagnostics, lintTCPHealthWithoutExpose(file)...)
	diagnostics = append(diagnostics, lintResourceValues(file)...)
	diagnostics = append(diagnostics, ApplyTimeWarnings(file)...)
	return diagnostics
}

// lintServiceNames reports, as an error, each service name and network rule
// reference apply would refuse, with the same rules and messages as the
// compiler (types.ValidateServiceName, validateNetworkRuleReferences; M230
// D3', D13).
func lintServiceNames(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, serviceDecl := range file.Services {
		if nameError := types.ValidateServiceName(serviceDecl.Name); nameError != nil {
			diagnostics = append(diagnostics, LintDiagnostic{Severity: "error", Message: nameError.Error(), Line: serviceDecl.Line})
		}
	}
	for _, networkDecl := range file.Networks {
		for _, rule := range networkDecl.Rules {
			if referenceError := validateNetworkRuleReferences(rule); referenceError != nil {
				diagnostics = append(diagnostics, LintDiagnostic{Severity: "error", Message: referenceError.Error(), Line: rule.Line})
			}
		}
	}
	return diagnostics
}

// lintGateNames reports, as an error, each gate name apply would refuse (types.ValidateGateName).
func lintGateNames(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, routeDecl := range file.Routes {
		if nameError := types.ValidateGateName(routeDecl.Name); nameError != nil {
			diagnostics = append(diagnostics, LintDiagnostic{Severity: "error", Message: nameError.Error(), Line: routeDecl.Line})
		}
	}
	return diagnostics
}

// lintResourceValues reports, as an error, each service whose resource or
// vertical value apply would refuse, with the compiler's own check and message
// (validateServiceResourceValues, M243 D3; 3g.2).
func lintResourceValues(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, serviceDecl := range file.Services {
		validationError := validateServiceResourceValues(serviceDecl, nil)
		if validationError == nil {
			continue
		}
		message := validationError.Error()
		if parseError, isParseError := validationError.(*ParseError); isParseError {
			message = parseError.Message
		}
		diagnostics = append(diagnostics, LintDiagnostic{Severity: "error", Message: message, Line: serviceDecl.Line})
	}
	return diagnostics
}

// lintDuplicateNames checks for duplicate names within each top-level type.
func lintDuplicateNames(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic

	serviceNames := make(map[string]int)
	for _, serviceDecl := range file.Services {
		if previousLine, alreadySeen := serviceNames[serviceDecl.Name]; alreadySeen {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("duplicate service name %q (first defined at line %d)", serviceDecl.Name, previousLine),
				Line:     serviceDecl.Line,
			})
		} else {
			serviceNames[serviceDecl.Name] = serviceDecl.Line
		}
	}

	volumeNames := make(map[string]int)
	for _, volumeDecl := range file.Volumes {
		if previousLine, alreadySeen := volumeNames[volumeDecl.Name]; alreadySeen {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("duplicate volume name %q (first defined at line %d)", volumeDecl.Name, previousLine),
				Line:     volumeDecl.Line,
			})
		} else {
			volumeNames[volumeDecl.Name] = volumeDecl.Line
		}
	}

	connectionNames := make(map[string]int)
	for _, connectionDecl := range file.Connections {
		if previousLine, alreadySeen := connectionNames[connectionDecl.Name]; alreadySeen {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("duplicate connection name %q (first defined at line %d)", connectionDecl.Name, previousLine),
				Line:     connectionDecl.Line,
			})
		} else {
			connectionNames[connectionDecl.Name] = connectionDecl.Line
		}
	}

	routeNames := make(map[string]int)
	for _, routeDecl := range file.Routes {
		if previousLine, alreadySeen := routeNames[routeDecl.Name]; alreadySeen {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("duplicate gate name %q (first defined at line %d)", routeDecl.Name, previousLine),
				Line:     routeDecl.Line,
			})
		} else {
			routeNames[routeDecl.Name] = routeDecl.Line
		}
	}

	roleNames := make(map[string]int)
	for _, roleDecl := range file.Roles {
		if previousLine, alreadySeen := roleNames[roleDecl.Name]; alreadySeen {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("duplicate role name %q (first defined at line %d)", roleDecl.Name, previousLine),
				Line:     roleDecl.Line,
			})
		} else {
			roleNames[roleDecl.Name] = roleDecl.Line
		}
	}

	return diagnostics
}

// lintMissingRequiredFields checks that mandatory fields are present.
func lintMissingRequiredFields(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic

	for _, serviceDecl := range file.Services {
		if serviceDecl.Image == "" && serviceDecl.Command == "" {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("service %q requires at least one of: image, command", serviceDecl.Name),
				Line:     serviceDecl.Line,
			})
		}
	}

	for _, routeDecl := range file.Routes {
		if routeDecl.ServiceName == "" {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("gate %q requires a service target", routeDecl.Name),
				Line:     routeDecl.Line,
			})
		}
		if routeDecl.TLS != nil && routeDecl.Host == "" {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("gate %q has tls but no host — cannot issue certificate without a hostname", routeDecl.Name),
				Line:     routeDecl.Line,
			})
		}
	}

	for _, grantDecl := range file.Grants {
		if grantDecl.RoleName == "" {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  "grant requires a role name",
				Line:     grantDecl.Line,
			})
		}
	}

	return diagnostics
}

// lintPortRanges validates that port numbers are in the valid range (1–65535).
func lintPortRanges(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic

	for _, serviceDecl := range file.Services {
		for _, portNumber := range serviceDecl.Ports {
			if portNumber < 1 || portNumber > maxValidPort {
				diagnostics = append(diagnostics, LintDiagnostic{
					Severity: "error",
					Message:  fmt.Sprintf("service %q: port %d is out of range (1-%d)", serviceDecl.Name, portNumber, maxValidPort),
					Line:     serviceDecl.Line,
				})
			}
		}
		for _, externalPort := range serviceDecl.ExternalPorts {
			if externalPort.Port < 1 || externalPort.Port > maxValidPort {
				diagnostics = append(diagnostics, LintDiagnostic{
					Severity: "error",
					Message:  fmt.Sprintf("service %q: external port %d is out of range (1-%d)", serviceDecl.Name, externalPort.Port, maxValidPort),
					Line:     serviceDecl.Line,
				})
			}
		}
	}

	for _, connectionDecl := range file.Connections {
		if connectionDecl.Port != 0 && (connectionDecl.Port < 1 || connectionDecl.Port > maxValidPort) {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "error",
				Message:  fmt.Sprintf("connection %q: port %d is out of range (1-%d)", connectionDecl.Name, connectionDecl.Port, maxValidPort),
				Line:     connectionDecl.Line,
			})
		}
	}

	for _, networkDecl := range file.Networks {
		for _, rule := range networkDecl.Rules {
			if rule.Port != 0 && (rule.Port < 1 || rule.Port > maxValidPort) {
				diagnostics = append(diagnostics, LintDiagnostic{
					Severity: "error",
					Message:  fmt.Sprintf("network rule: port %d is out of range (1-%d)", rule.Port, maxValidPort),
					Line:     rule.Line,
				})
			}
		}
	}

	return diagnostics
}

// lintTCPHealthWithoutExpose warns when a service has a TCP health check but
// no exposed ports, which means the probe silently does nothing at runtime.
func lintTCPHealthWithoutExpose(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, serviceDecl := range file.Services {
		if serviceDecl.Health != nil && serviceDecl.Health.Method == "tcp" && len(serviceDecl.Ports) == 0 {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "warning",
				Message:  fmt.Sprintf("service %q has TCP health check but no exposed ports — probe will have no target", serviceDecl.Name),
				Line:     serviceDecl.Line,
			})
		}
	}
	return diagnostics
}

// lintUndefinedReferences checks that service names referenced in routes,
// service groups, and network rules actually exist in the file.
func lintUndefinedReferences(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic

	definedServices := make(map[string]bool)
	for _, serviceDecl := range file.Services {
		definedServices[serviceDecl.Name] = true
	}

	definedVolumes := make(map[string]bool)
	for _, volumeDecl := range file.Volumes {
		definedVolumes[volumeDecl.Name] = true
	}

	definedConnections := make(map[string]bool)
	for _, connectionDecl := range file.Connections {
		definedConnections[connectionDecl.Name] = true
	}

	definedRoles := make(map[string]bool)
	for _, roleDecl := range file.Roles {
		definedRoles[roleDecl.Name] = true
	}

	diagnostics = append(diagnostics, lintRouteServiceReferences(file, definedServices)...)
	diagnostics = append(diagnostics, lintServiceGroupReferences(file, definedServices)...)
	diagnostics = append(diagnostics, lintNetworkServiceReferences(file, definedServices)...)
	diagnostics = append(diagnostics, lintGrantRoleReferences(file, definedRoles)...)
	diagnostics = append(diagnostics, lintServiceConnectionReferences(file, definedConnections)...)
	diagnostics = append(diagnostics, lintServiceVolumeReferences(file, definedVolumes)...)

	return diagnostics
}

// lintRouteServiceReferences checks route targets reference defined services.
func lintRouteServiceReferences(file *File, definedServices map[string]bool) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, routeDecl := range file.Routes {
		if routeDecl.ServiceName != "" && !definedServices[routeDecl.ServiceName] {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "warning",
				Message:  fmt.Sprintf("route %q references undefined service %q", routeDecl.Name, routeDecl.ServiceName),
				Line:     routeDecl.Line,
			})
		}
	}
	return diagnostics
}

// lintServiceGroupReferences checks service group processes reference defined services.
func lintServiceGroupReferences(file *File, definedServices map[string]bool) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, serviceGroupDecl := range file.ServiceGroups {
		for _, processName := range serviceGroupDecl.Processes {
			if !definedServices[processName] {
				diagnostics = append(diagnostics, LintDiagnostic{
					Severity: "warning",
					Message:  fmt.Sprintf("group %q references undefined service %q", serviceGroupDecl.Name, processName),
					Line:     serviceGroupDecl.Line,
				})
			}
		}
	}
	return diagnostics
}

// lintNetworkServiceReferences checks network rules reference defined services.
func lintNetworkServiceReferences(file *File, definedServices map[string]bool) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, networkDecl := range file.Networks {
		for _, rule := range networkDecl.Rules {
			if !isWildcardIdentifier(rule.Source) && !definedServices[rule.Source] {
				diagnostics = append(diagnostics, LintDiagnostic{
					Severity: "warning",
					Message:  fmt.Sprintf("network rule references undefined source service %q", rule.Source),
					Line:     rule.Line,
				})
			}
			if !isWildcardIdentifier(rule.Target) && !definedServices[rule.Target] {
				diagnostics = append(diagnostics, LintDiagnostic{
					Severity: "warning",
					Message:  fmt.Sprintf("network rule references undefined target service %q", rule.Target),
					Line:     rule.Line,
				})
			}
		}
	}
	return diagnostics
}

// lintGrantRoleReferences checks grants reference defined roles.
func lintGrantRoleReferences(file *File, definedRoles map[string]bool) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, grantDecl := range file.Grants {
		if grantDecl.RoleName != "" && !definedRoles[grantDecl.RoleName] {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "warning",
				Message:  fmt.Sprintf("grant references undefined role %q", grantDecl.RoleName),
				Line:     grantDecl.Line,
			})
		}
	}
	return diagnostics
}

// lintServiceConnectionReferences checks services reference defined connections.
func lintServiceConnectionReferences(file *File, definedConnections map[string]bool) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, serviceDecl := range file.Services {
		for _, connectionRef := range serviceDecl.Connections {
			if !definedConnections[connectionRef.ConnectionName] {
				diagnostics = append(diagnostics, LintDiagnostic{
					Severity: "warning",
					Message:  fmt.Sprintf("service %q references undefined connection %q", serviceDecl.Name, connectionRef.ConnectionName),
					Line:     serviceDecl.Line,
				})
			}
		}
	}
	return diagnostics
}

// lintServiceVolumeReferences checks service volume mounts reference defined volumes.
func lintServiceVolumeReferences(file *File, definedVolumes map[string]bool) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, serviceDecl := range file.Services {
		for _, volumeMount := range serviceDecl.VolumeMounts {
			if !definedVolumes[volumeMount.VolumeName] {
				diagnostics = append(diagnostics, LintDiagnostic{
					Severity: "warning",
					Message:  fmt.Sprintf("service %q references undefined volume %q", serviceDecl.Name, volumeMount.VolumeName),
					Line:     serviceDecl.Line,
				})
			}
		}
	}
	return diagnostics
}

// isWildcardIdentifier returns true for special identifiers that match any
// service (e.g. "*" or "any"). Network rules may use wildcards for broad rules.
func isWildcardIdentifier(identifier string) bool {
	return identifier == "*" || identifier == "any"
}

// FormatDiagnostics returns a sorted, human-readable string of all diagnostics.
func FormatDiagnostics(diagnostics []LintDiagnostic) string {
	sort.Slice(diagnostics, func(indexA, indexB int) bool {
		if diagnostics[indexA].Severity != diagnostics[indexB].Severity {
			return diagnostics[indexA].Severity == "error"
		}
		return diagnostics[indexA].Line < diagnostics[indexB].Line
	})

	var result string
	for _, diagnostic := range diagnostics {
		if diagnostic.Line > 0 {
			result += fmt.Sprintf("  line %d: %s: %s\n", diagnostic.Line, diagnostic.Severity, diagnostic.Message)
		} else {
			result += fmt.Sprintf("  %s: %s\n", diagnostic.Severity, diagnostic.Message)
		}
	}
	return result
}

// ApplyTimeWarnings returns warnings for deprecated or ambiguous constructs;
// they never refuse an apply. cca lint and cca apply both print them. Today: legacy_secret_api (decision
// C, M174), and bare CPU values of 64 cores or more (M243 D10).
func ApplyTimeWarnings(file *File) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, serviceDecl := range file.Services {
		if serviceDecl.LegacySecretAPI {
			diagnostics = append(diagnostics, LintDiagnostic{
				Severity: "warning",
				Message:  fmt.Sprintf("service %q: legacy_secret_api is deprecated and will be removed in the next release; read secrets from the mounted files", serviceDecl.Name),
				Line:     serviceDecl.Line,
			})
		}
		diagnostics = append(diagnostics, bareCPUValueWarnings(serviceDecl)...)
	}
	return diagnostics
}

// bareCPUWarningMillicores is the smallest CPU value written without m that
// draws a warning: 64 cores, more than most nodes have, so a bare value this
// large was probably meant as millicores (M243 D10).
const bareCPUWarningMillicores = 64 * types.MillicoresPerCore

// bareCPUValueWarnings warns for each CPU request, limit or vertical bound of
// a service written without m that reads as 64 cores or more. Bare CPU means
// cores since M243; such a value was probably meant as millicores.
func bareCPUValueWarnings(serviceDecl ServiceDecl) []LintDiagnostic {
	var diagnostics []LintDiagnostic
	for _, declaredValue := range declaredResourceValues(serviceDecl) {
		fieldName, valueText := declaredValue.fieldName, declaredValue.valueText
		if declaredValue.kind != types.ResourceKindCPU || valueText == "" || strings.HasSuffix(valueText, "m") {
			continue
		}
		if millicores, parseError := types.ParseCPUMillicores(valueText); parseError != nil || millicores < bareCPUWarningMillicores {
			continue
		}
		diagnostics = append(diagnostics, LintDiagnostic{
			Severity: "warning",
			Message: fmt.Sprintf("service %q %s %s is read as %s cores (a CPU value without m means cores since M243); write %sm if you meant millicores",
				serviceDecl.Name, fieldName, valueText, valueText, valueText),
			Line: serviceDecl.Line,
		})
	}
	return diagnostics
}
