// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// installGuidePath is the install guide whose "Ports and firewalling" table the cluster port list must match.
const installGuidePath = "../../website/installation.md"

// installGuidePortTableHeading starts the guide section that holds the port table.
const installGuidePortTableHeading = "### Ports and firewalling"

// guidePortRow is one port of the guide's port table; a row naming several ports yields one each.
type guidePortRow struct {
	service     string // the Service column
	reachedFrom string // the "Reachable from" column
}

// parseInstallGuidePortTable returns the guide's port table keyed by "port/protocol",
// splitting a Port cell such as "443/tcp, 80/tcp" into its ports.
func parseInstallGuidePortTable(t *testing.T, guideMarkdown string) map[string]guidePortRow {
	t.Helper()
	_, sectionText, headingFound := strings.Cut(guideMarkdown, installGuidePortTableHeading)
	if !headingFound {
		t.Fatalf("guide has no %q section", installGuidePortTableHeading)
	}
	portRowsByKey := map[string]guidePortRow{}
	tableStarted := false
	for _, sectionLine := range strings.Split(sectionText, "\n") {
		if !strings.HasPrefix(sectionLine, "|") {
			if tableStarted {
				break
			}
			continue
		}
		tableStarted = true
		tableCells := strings.Split(strings.Trim(sectionLine, "|"), "|")
		portCell := strings.TrimSpace(tableCells[0])
		if len(tableCells) != 3 || portCell == "Port" || strings.HasPrefix(portCell, "---") {
			continue
		}
		for _, portKey := range strings.Split(portCell, ", ") {
			portRowsByKey[portKey] = guidePortRow{service: strings.TrimSpace(tableCells[1]), reachedFrom: strings.TrimSpace(tableCells[2])}
		}
	}
	return portRowsByKey
}

// clusterPortListMismatches compares the cluster port list with the guide's table both
// ways and returns one sorted message per port that is missing from either or differs.
func clusterPortListMismatches(portList []clusterPort, guidePortRows map[string]guidePortRow) []string {
	var mismatches []string
	listedPortKeys := map[string]bool{}
	for _, listedPort := range portList {
		portKey := listedPort.portKey()
		listedPortKeys[portKey] = true
		guideRow, inGuide := guidePortRows[portKey]
		switch {
		case !inGuide:
			mismatches = append(mismatches, portKey+": in the cluster port list, not in the guide's table")
		case guideRow.service != listedPort.service:
			mismatches = append(mismatches, fmt.Sprintf("%s: service %q in the list, %q in the guide", portKey, listedPort.service, guideRow.service))
		case guideRow.reachedFrom != listedPort.reachedFrom:
			mismatches = append(mismatches, fmt.Sprintf("%s: reached from %q in the list, %q in the guide", portKey, listedPort.reachedFrom, guideRow.reachedFrom))
		}
	}
	for portKey := range guidePortRows {
		if !listedPortKeys[portKey] {
			mismatches = append(mismatches, portKey+": in the guide's table, not in the cluster port list")
		}
	}
	slices.Sort(mismatches)
	return mismatches
}

// printedPortPatterns pull "port", "protocol" out of every rule form setup.sh prints.
var printedPortPatterns = []*regexp.Regexp{
	regexp.MustCompile(`--add-port=(\d+)/(tcp|udp)`),
	regexp.MustCompile(`port port="(\d+)" protocol="(tcp|udp)"`),
	regexp.MustCompile(`ufw allow (\d+)/(tcp|udp)`),
	regexp.MustCompile(`to any port (\d+) proto (tcp|udp)`),
}

// printedPortKeys returns the sorted, distinct "port/protocol" keys of the rules in printed text.
func printedPortKeys(printedText string) []string {
	var portKeys []string
	for _, portPattern := range printedPortPatterns {
		for _, portMatch := range portPattern.FindAllStringSubmatch(printedText, -1) {
			portKeys = append(portKeys, portMatch[1]+"/"+portMatch[2])
		}
	}
	slices.Sort(portKeys)
	return slices.Compact(portKeys)
}

// TestClusterPortListMatchesInstallGuide: the cluster port list and the guide's
// "Ports and firewalling" table agree port by port (port, protocol, service, reached
// from), a changed table is caught naming the port, and every port the firewall step
// prints, for firewalld and ufw, is a list entry marked as printed (M286, D2).
func TestClusterPortListMatchesInstallGuide(t *testing.T) {
	guideContent, readError := os.ReadFile(filepath.Clean(installGuidePath))
	if readError != nil {
		t.Fatalf("read %s: %v", installGuidePath, readError)
	}
	guideMarkdown := string(guideContent)

	t.Run("guide", func(t *testing.T) {
		if mismatches := clusterPortListMismatches(clusterPorts, parseInstallGuidePortTable(t, guideMarkdown)); len(mismatches) != 0 {
			t.Errorf("cluster port list and %s disagree:\n%s", installGuidePath, strings.Join(mismatches, "\n"))
		}
	})

	t.Run("modified table", func(t *testing.T) {
		dnsRowPattern := regexp.MustCompile(`(?m)^\| 15353/udp \|.*\n`)
		if !dnsRowPattern.MatchString(guideMarkdown) {
			t.Fatalf("guide has no 15353/udp row to remove")
		}
		modifiedGuide := dnsRowPattern.ReplaceAllString(guideMarkdown, "| 1234/tcp | made-up service | nobody |\n")
		mismatches := strings.Join(clusterPortListMismatches(clusterPorts, parseInstallGuidePortTable(t, modifiedGuide)), "\n")
		for _, wantedPortKey := range []string{"15353/udp", "1234/tcp"} {
			if !strings.Contains(mismatches, wantedPortKey) {
				t.Errorf("mismatches do not name %s:\n%s", wantedPortKey, mismatches)
			}
		}
	})

	var wantedPrintedKeys []string
	for _, listedPort := range clusterPorts {
		if listedPort.printedBySetupScript {
			wantedPrintedKeys = append(wantedPrintedKeys, listedPort.portKey())
		}
	}
	slices.Sort(wantedPrintedKeys)
	for _, firewallCase := range []struct {
		name      string   // the active firewall
		omitTools []string // the other firewall's fake is left off PATH
	}{
		{name: "printed by firewalld step", omitTools: []string{"ufw"}},
		{name: "printed by ufw step", omitTools: []string{"firewall-cmd"}},
	} {
		t.Run(firewallCase.name, func(t *testing.T) {
			stepRun := runSetupScriptStep(t, buildSetupScriptFirewallStep(setupScriptTestClusterCIDR, parseTestNetworks(t, "192.0.2.0/24")),
				setupScriptStepOptions{omitFakeTools: firewallCase.omitTools})
			if stepRun.exitError != nil {
				t.Fatalf("firewall step failed: %v\n%s", stepRun.exitError, stepRun.output)
			}
			if printedKeys := printedPortKeys(stepRun.output); !slices.Equal(printedKeys, wantedPrintedKeys) {
				t.Errorf("printed ports %v, want the list's printed ports %v", printedKeys, wantedPrintedKeys)
			}
		})
	}
}
