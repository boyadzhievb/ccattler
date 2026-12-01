// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/network"
)

// installGuidePortsURL is the guide's "Ports and firewalling" section, the port list for operators.
const installGuidePortsURL = "https://ccattler.org/installation#ports-and-firewalling"

// printedFirewallCommandsDelimiter ends the quoted heredoc that prints the firewall
// commands; quoting it keeps the shell from expanding or running them (M286, D1).
const printedFirewallCommandsDelimiter = "FIREWALL_COMMANDS"

// printedForwardingRulesHeading introduces the forwarding rules in the printed commands.
const printedForwardingRulesHeading = "# Forwarding rules"

// printedClosingCommandsHeading introduces the commands that apply the printed permanent rules.
const printedClosingCommandsHeading = "# Apply the permanent rules"

// clusterPortProtocol is the transport protocol of a cluster port.
type clusterPortProtocol string

const (
	clusterPortProtocolTCP clusterPortProtocol = "tcp" // TCP port
	clusterPortProtocolUDP clusterPortProtocol = "udp" // UDP port
)

// gateProxyPortService is the guide's Service text shared by the gate proxy's HTTPS and HTTP ports.
const gateProxyPortService = "gates (agent gate proxy: HTTPS with `--proxy-tls-listen`, HTTP with `--proxy-listen`; " +
	"the Ansible roles use 8080 for HTTP)"

// gateProxyPortReachedFrom is the guide's "Reachable from" text for both gate proxy ports.
const gateProxyPortReachedFrom = "the clients of your gates"

// nodeDNSForwarderPortService is the guide's Service text shared by the node DNS forwarder's UDP and TCP ports.
const nodeDNSForwarderPortService = "node DNS forwarder (`cca agent`)"

// nodeDNSForwarderPortReachedFrom is the guide's "Reachable from" text for both node DNS forwarder ports.
const nodeDNSForwarderPortReachedFrom = "the containers on this node (the cluster CIDR)"

// nodeDNSForwarderRuleComment is the ufw comment of both printed node DNS forwarder rules.
const nodeDNSForwarderRuleComment = "CCattler node DNS"

// printedRuleSourceScope says which sources a printed port rule admits.
type printedRuleSourceScope string

const (
	printedRuleFromAnySource          printedRuleSourceScope = "any source"           // every source address
	printedRuleFromEtcdClientNetworks printedRuleSourceScope = "etcd client networks" // each --etcd-client-cidr network
	printedRuleFromClusterNetwork     printedRuleSourceScope = "cluster network"      // the --cluster-cidr (or its default)
)

// clusterPort is one port a cca init cluster uses, as the guide's port table lists it.
type clusterPort struct {
	port                 string                 // port number
	protocol             clusterPortProtocol    // tcp or udp
	service              string                 // the guide's Service column, word for word
	reachedFrom          string                 // the guide's "Reachable from" column, word for word
	printedBySetupScript bool                   // setup.sh prints a rule for it (2380 and the gate ports: no)
	ruleSourceScope      printedRuleSourceScope // which sources the printed rule admits
	ruleComment          string                 // the comment of the printed ufw rule
}

// printedRuleSource is one source network of a printed rule, in the form the firewalls write it.
type printedRuleSource struct {
	address string // the network, e.g. 192.0.2.0/24
	family  string // the firewalld rich-rule family: ipv4, ipv6, or a placeholder when unknown
}

// forwardingRuleLabel says which hosts need a printed forwarding rule (task 1.1 evidence, design.md D5).
type forwardingRuleLabel string

const (
	forwardingRuleNeededOnEveryHost     forwardingRuleLabel = "needed on every host"        // single hosts too
	forwardingRuleNotNeededOnSingleHost forwardingRuleLabel = "not needed on a single host" // several-node need: task 3.2
)

// printedForwardingRule is one forwarding rule setup.sh prints under its label.
type printedForwardingRule struct {
	command string              // the firewall command
	label   forwardingRuleLabel // which hosts need it
}

// portKey returns "port/protocol", as the guide's Port column and the firewall rules write it.
func (clusterPort clusterPort) portKey() string {
	return clusterPort.port + "/" + string(clusterPort.protocol)
}

// clusterPorts is the one cluster port list (M286, D2): setup.sh prints its rules from
// it, and TestClusterPortListMatchesInstallGuide keeps it equal to the guide's table.
var clusterPorts = []clusterPort{
	{port: setupScriptEtcdClientPort, protocol: clusterPortProtocolTCP, service: "etcd clients",
		reachedFrom:          "the API servers (control-plane hosts) and the agents on every node",
		printedBySetupScript: true, ruleSourceScope: printedRuleFromEtcdClientNetworks, ruleComment: "CCattler etcd clients"},
	{port: "2380", protocol: clusterPortProtocolTCP, service: "etcd peers (multi-node etcd only)",
		reachedFrom: "the etcd members only"},
	{port: defaultAPIListenPort, protocol: clusterPortProtocolTCP, service: "CCattler API (`cca server`)",
		reachedFrom:          "agents, `cca` CLI users and the other API servers",
		printedBySetupScript: true, ruleSourceScope: printedRuleFromAnySource, ruleComment: "CCattler API"},
	{port: defaultDNSListenPort, protocol: clusterPortProtocolUDP, service: "cluster DNS (`cca server --dns`)",
		reachedFrom: "the agents on every node", printedBySetupScript: true, ruleSourceScope: printedRuleFromAnySource,
		ruleComment: "CCattler DNS"},
	{port: nodeDNSForwarderPort, protocol: clusterPortProtocolUDP, service: nodeDNSForwarderPortService,
		reachedFrom: nodeDNSForwarderPortReachedFrom, printedBySetupScript: true,
		ruleSourceScope: printedRuleFromClusterNetwork, ruleComment: nodeDNSForwarderRuleComment},
	{port: nodeDNSForwarderPort, protocol: clusterPortProtocolTCP, service: nodeDNSForwarderPortService,
		reachedFrom: nodeDNSForwarderPortReachedFrom, printedBySetupScript: true,
		ruleSourceScope: printedRuleFromClusterNetwork, ruleComment: nodeDNSForwarderRuleComment},
	{port: defaultGateHTTPSPort, protocol: clusterPortProtocolTCP, service: gateProxyPortService, reachedFrom: gateProxyPortReachedFrom},
	{port: "80", protocol: clusterPortProtocolTCP, service: gateProxyPortService, reachedFrom: gateProxyPortReachedFrom},
	{port: "4789", protocol: clusterPortProtocolUDP, service: "VXLAN overlay", reachedFrom: "the other nodes",
		printedBySetupScript: true, ruleSourceScope: printedRuleFromAnySource, ruleComment: "CCattler VXLAN"},
}

// containersForwardRuleComment is the ufw comment of the printed route rules on the container bridge.
const containersForwardRuleComment = "CCattler containers forward"

// vxlanForwardRuleComment is the ufw comment of the printed route rules on the VXLAN interface.
const vxlanForwardRuleComment = "CCattler VXLAN forward"

// hostFirewall is how setup.sh detects one host firewall and which commands it prints for it.
type hostFirewall struct {
	name               string                                                        // printed, and stored in HOST_FIREWALL
	activeCondition    string                                                        // read-only shell test, true when it is active
	formatOpenPortRule func(listedPort clusterPort) string                           // rule opening a port to every source
	formatNetworkRule  func(listedPort clusterPort, source printedRuleSource) string // rule opening a port to one network
	forwardingRules    []printedForwardingRule                                       // forwarding rules, printed under their labels
	closingCommands    []string                                                      // commands that apply the permanent rules
}

// hostFirewallsInDetectionOrder are the firewalls setup.sh detects, ufw first (as before M286).
var hostFirewallsInDetectionOrder = []hostFirewall{
	{
		name:            "ufw",
		activeCondition: "command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'",
		formatOpenPortRule: func(listedPort clusterPort) string {
			return fmt.Sprintf("ufw allow %s comment '%s'", listedPort.portKey(), listedPort.ruleComment)
		},
		formatNetworkRule: func(listedPort clusterPort, source printedRuleSource) string {
			return fmt.Sprintf("ufw allow from %s to any port %s proto %s comment '%s'",
				source.address, listedPort.port, listedPort.protocol, listedPort.ruleComment)
		},
		forwardingRules: slices.Concat(
			// Only `in` on cca0: `out` would forward into containers from any source (design.md D6, SA-M1).
			ufwRouteRules(network.ContainerBridgeInterface, []string{"in"}, containersForwardRuleComment,
				forwardingRuleNeededOnEveryHost),
			ufwRouteRules("cca-vxlan0", []string{"in", "out"}, vxlanForwardRuleComment, forwardingRuleNotNeededOnSingleHost),
		),
	},
	{
		name:            "firewalld",
		activeCondition: "command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state 2>/dev/null | grep -qx running",
		formatOpenPortRule: func(listedPort clusterPort) string {
			return "firewall-cmd --permanent --add-port=" + listedPort.portKey()
		},
		formatNetworkRule: func(listedPort clusterPort, source printedRuleSource) string {
			return "firewall-cmd --permanent --add-rich-rule=" + fmt.Sprintf(setupScriptFirewalldNetworkRule,
				source.family, source.address, listedPort.port, listedPort.protocol)
		},
		forwardingRules: []printedForwardingRule{
			{command: "firewall-cmd --permanent --add-masquerade", label: forwardingRuleNotNeededOnSingleHost},
		},
		closingCommands: []string{"firewall-cmd --reload"},
	},
}

// ufwRouteRules returns the ufw route rules that let forwarded traffic through one
// interface in the given directions ("in", "out"), with one label.
func ufwRouteRules(interfaceName string, directions []string, ruleComment string, label forwardingRuleLabel) []printedForwardingRule {
	var routeRules []printedForwardingRule
	for _, direction := range directions {
		routeRules = append(routeRules, printedForwardingRule{
			command: fmt.Sprintf("ufw route allow %s on %s comment '%s'", direction, interfaceName, ruleComment),
			label:   label,
		})
	}
	return routeRules
}

// printedRuleSourceForNetwork returns a parsed network as a printed rule source.
func printedRuleSourceForNetwork(sourceNetwork *net.IPNet) printedRuleSource {
	return printedRuleSource{address: sourceNetwork.String(), family: firewalldAddressFamily(sourceNetwork)}
}

// printedRuleSourceForClusterCIDR returns the cluster network as a printed rule source:
// the --cluster-cidr, or network.DefaultClusterCIDR when none was given. A value that
// does not parse is printed as given, with the family placeholder.
func printedRuleSourceForClusterCIDR(clusterCIDR string) printedRuleSource {
	if clusterCIDR == "" {
		clusterCIDR = network.DefaultClusterCIDR
	}
	_, clusterNetwork, parseError := net.ParseCIDR(clusterCIDR)
	if parseError != nil {
		return printedRuleSource{address: clusterCIDR, family: setupScriptEtcdFamilyPlaceholder}
	}
	return printedRuleSourceForNetwork(clusterNetwork)
}

// printedRuleSources returns the sources a listed port's printed rule admits, one rule each.
func printedRuleSources(listedPort clusterPort, clusterCIDR string, etcdClientNetworks []*net.IPNet) []printedRuleSource {
	switch listedPort.ruleSourceScope {
	case printedRuleFromClusterNetwork:
		return []printedRuleSource{printedRuleSourceForClusterCIDR(clusterCIDR)}
	case printedRuleFromEtcdClientNetworks:
		var etcdClientSources []printedRuleSource
		for _, etcdClientNetwork := range etcdClientNetworks {
			etcdClientSources = append(etcdClientSources, printedRuleSourceForNetwork(etcdClientNetwork))
		}
		return etcdClientSources
	default:
		return nil
	}
}

// buildSetupScriptFirewallStep returns the setup.sh step that detects an active ufw or
// firewalld with read-only calls and prints, never runs, its commands for the printed
// cluster ports and forwarding rules; with neither active it points to the guide (M286).
func buildSetupScriptFirewallStep(clusterCIDR string, etcdClientNetworks []*net.IPNet) string {
	var scriptBuilder strings.Builder
	scriptBuilder.WriteString("echo '==> Host firewall (setup.sh changes no firewall rule)'\n")
	scriptBuilder.WriteString("HOST_FIREWALL=\n")
	for firewallIndex, detectedFirewall := range hostFirewallsInDetectionOrder {
		conditionKeyword := "elif"
		if firewallIndex == 0 {
			conditionKeyword = "if"
		}
		fmt.Fprintf(&scriptBuilder, "%s %s; then\n", conditionKeyword, detectedFirewall.activeCondition)
		fmt.Fprintf(&scriptBuilder, "    HOST_FIREWALL=%s\n", detectedFirewall.name)
		fmt.Fprintf(&scriptBuilder, "    echo 'NOTE: %s is active. Open the cluster ports yourself with these commands (port list: %s):'\n",
			detectedFirewall.name, installGuidePortsURL)
		writePrintedFirewallCommands(&scriptBuilder, detectedFirewall, clusterCIDR, etcdClientNetworks)
	}
	scriptBuilder.WriteString("else\n")
	scriptBuilder.WriteString("    echo 'NOTE: No ufw or firewalld is active. If you enable one, open the ports listed in'\n")
	fmt.Fprintf(&scriptBuilder, "    echo '  %s'\n", installGuidePortsURL)
	scriptBuilder.WriteString("fi\n\n")
	if len(etcdClientNetworks) == 0 {
		scriptBuilder.WriteString(buildSetupScriptEtcdPortClosedNote())
	}
	return scriptBuilder.String()
}

// writePrintedFirewallCommands writes one firewall's commands as a quoted heredoc: a
// commented rule per printed cluster port (2379 per --etcd-client-cidr network, 53 from
// the cluster network), the forwarding rules under their labels, the closing commands.
func writePrintedFirewallCommands(scriptBuilder *strings.Builder, detectedFirewall hostFirewall, clusterCIDR string,
	etcdClientNetworks []*net.IPNet) {
	fmt.Fprintf(scriptBuilder, "    cat <<'%s'\n", printedFirewallCommandsDelimiter)
	for _, listedPort := range clusterPorts {
		if !listedPort.printedBySetupScript {
			continue
		}
		fmt.Fprintf(scriptBuilder, "  # %s %s, reached from %s\n", listedPort.portKey(), listedPort.service, listedPort.reachedFrom)
		if listedPort.ruleSourceScope == printedRuleFromAnySource {
			fmt.Fprintf(scriptBuilder, "  %s\n", detectedFirewall.formatOpenPortRule(listedPort))
			continue
		}
		ruleSources := printedRuleSources(listedPort, clusterCIDR, etcdClientNetworks)
		if len(ruleSources) == 0 {
			scriptBuilder.WriteString("  # cca init got no --etcd-client-cidr: see the etcd client port note below\n")
		}
		for _, ruleSource := range ruleSources {
			fmt.Fprintf(scriptBuilder, "  %s\n", detectedFirewall.formatNetworkRule(listedPort, ruleSource))
		}
	}
	fmt.Fprintf(scriptBuilder, "  %s\n", printedForwardingRulesHeading)
	var previousLabel forwardingRuleLabel
	for _, forwardingRule := range detectedFirewall.forwardingRules {
		if forwardingRule.label != previousLabel {
			fmt.Fprintf(scriptBuilder, "  # %s:\n", forwardingRule.label)
			previousLabel = forwardingRule.label
		}
		fmt.Fprintf(scriptBuilder, "  %s\n", forwardingRule.command)
	}
	if len(detectedFirewall.closingCommands) > 0 {
		fmt.Fprintf(scriptBuilder, "  %s\n", printedClosingCommandsHeading)
	}
	for _, closingCommand := range detectedFirewall.closingCommands {
		fmt.Fprintf(scriptBuilder, "  %s\n", closingCommand)
	}
	fmt.Fprintf(scriptBuilder, "%s\n", printedFirewallCommandsDelimiter)
}

// setupScriptFirewalldNetworkRule is the firewalld rich rule that opens a port to one
// network; its format verbs are the address family, the network, the port and the protocol.
const setupScriptFirewalldNetworkRule = `'rule family="%s" source address="%s" port port="%s" protocol="%s" accept'`

// setupScriptEtcdFamilyPlaceholder stands for the rich-rule family of the operator's
// network, which the note cannot know.
const setupScriptEtcdFamilyPlaceholder = "<ipv4 or ipv6>"

// setupScriptEtcdPortPlaceholder stands for the operator's node network in the
// printed commands when cca init got no --etcd-client-cidr.
const setupScriptEtcdPortPlaceholder = "<your node network>"

// firewalldAddressFamily returns the firewalld rich-rule family of a network.
func firewalldAddressFamily(sourceNetwork *net.IPNet) string {
	if sourceNetwork.IP.To4() != nil {
		return "ipv4"
	}
	return "ipv6"
}

// buildSetupScriptEtcdPortClosedNote returns the setup.sh lines printed without
// --etcd-client-cidr: that the active firewall keeps 2379/tcp closed, or that nothing
// blocks it, and the firewalld and ufw commands that open it for one network (D5).
func buildSetupScriptEtcdPortClosedNote() string {
	var noteBuilder strings.Builder
	noteBuilder.WriteString("if [ -n \"$HOST_FIREWALL\" ]; then\n")
	fmt.Fprintf(&noteBuilder, "    echo \"NOTE: $HOST_FIREWALL is active and setup.sh did not open the etcd client port %s/tcp (it changes no rule),\"\n", setupScriptEtcdClientPort)
	noteBuilder.WriteString("    echo 'and cca init got no --etcd-client-cidr for the printed rule. Agents on worker hosts need it. Open it only for your node network:'\n")
	noteBuilder.WriteString("else\n")
	fmt.Fprintf(&noteBuilder, "    echo 'NOTE: Nothing blocks the etcd client port %s/tcp now. If you enable ufw or firewalld, open it only for your'\n", setupScriptEtcdClientPort)
	noteBuilder.WriteString("    echo 'node network (with cca init --etcd-client-cidr, setup.sh prints the rule with your network filled in):'\n")
	noteBuilder.WriteString("fi\n")
	noteBuilder.WriteString("cat <<'ETCD_PORT_NOTE'\n")
	fmt.Fprintf(&noteBuilder, "  firewalld: firewall-cmd --permanent --add-rich-rule="+setupScriptFirewalldNetworkRule+" && firewall-cmd --reload\n",
		setupScriptEtcdFamilyPlaceholder, setupScriptEtcdPortPlaceholder, setupScriptEtcdClientPort, clusterPortProtocolTCP)
	fmt.Fprintf(&noteBuilder, "  ufw:       ufw allow from '%s' to any port %s proto tcp comment 'CCattler etcd clients'\n",
		setupScriptEtcdPortPlaceholder, setupScriptEtcdClientPort)
	noteBuilder.WriteString("ETCD_PORT_NOTE\n\n")
	return noteBuilder.String()
}
