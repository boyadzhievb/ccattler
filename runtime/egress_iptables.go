// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// egress_iptables.go is the node's egress rule in iptables (M376 D1): the chain CCA_EGRESS of the nat table and
// the one plain jump to it from POSTROUTING.
package runtime

import (
	"context"
	"slices"
	"strings"
)

// egressChain is the chain of ours; its name is the only mark of the rule.
const egressChain = "CCA_EGRESS"

// listEgressTable returns the nat table of the iptables command as rule arguments.
func listEgressTable(ctx context.Context, tool firewallTool) ([][]string, error) {
	output, listError := runFirewallProgram(ctx, "", tool, "-w", "-t", "nat", "-S")
	if listError != nil {
		return nil, listError
	}
	return parseRuleListing(output)
}

// wantedChainRules are the rules of our chain, in order: every exclusion comes before the first masquerade.
func (keeper *EgressKeeper) wantedChainRules() [][]string {
	var exclusions, masquerades [][]string
	for _, subnet := range keeper.subnets {
		exclusions = append(exclusions, []string{"-A", egressChain, "-d", subnet.String(), "-j", "RETURN"})
		masquerades = append(masquerades, []string{"-A", egressChain, "-s", subnet.String(), "-j", "MASQUERADE"})
	}
	exclusions = append(exclusions, []string{"-A", egressChain, "-d", egressMulticast, "-j", "RETURN"})
	return append(exclusions, masquerades...)
}

// jumpsToEgressChain reports whether the rule of the listing leads to our chain.
func jumpsToEgressChain(line []string) bool {
	return line[0] == "-A" && (argumentAfter(line, "-j") == egressChain || argumentAfter(line, "-g") == egressChain)
}

// isPlainEgressJump reports whether the rule is nothing but "-j CCA_EGRESS": only such a jump is ours.
func isPlainEgressJump(line []string) bool {
	return len(line) == 4 && line[0] == "-A" && line[2] == "-j" && line[3] == egressChain
}

// foreignEgressJumps returns the jumps to our chain that somebody else wrote.
func foreignEgressJumps(lines [][]string) []string {
	var foreign []string
	for _, line := range lines {
		if jumpsToEgressChain(line) && !isPlainEgressJump(line) {
			foreign = append(foreign, strings.Join(line, " "))
		}
	}
	return foreign
}

// iptablesRuleIsRight reports whether the chain holds exactly its rules and one plain jump from POSTROUTING.
func (keeper *EgressKeeper) iptablesRuleIsRight(lines [][]string) bool {
	var chainRules [][]string
	exists, jumpsFromPostrouting, otherPlainJumps := false, 0, 0
	for _, line := range lines {
		switch {
		case line[0] == "-N" && line[1] == egressChain:
			exists = true
		case line[0] == "-A" && line[1] == egressChain:
			chainRules = append(chainRules, line)
		case isPlainEgressJump(line) && line[1] == natSourceChain:
			jumpsFromPostrouting++
		case isPlainEgressJump(line):
			otherPlainJumps++
		}
	}
	return exists && jumpsFromPostrouting == 1 && otherPlainJumps == 0 &&
		slices.EqualFunc(chainRules, keeper.wantedChainRules(), slices.Equal[[]string])
}

// surplusJumpDeletions returns the commands that delete every plain jump but one from POSTROUTING, and whether
// that one is there. keepOne false deletes them all.
func surplusJumpDeletions(lines [][]string, keepOne bool) ([]string, bool) {
	var deletions []string
	kept := false
	for _, line := range lines {
		switch {
		case !isPlainEgressJump(line):
		case keepOne && !kept && line[1] == natSourceChain:
			kept = true
		default:
			deletions = append(deletions, "-D "+line[1]+" -j "+egressChain)
		}
	}
	return deletions, kept
}

// natTransaction is the input of iptables-restore for the commands on the nat table. Declaring our chain
// empties that chain alone.
func natTransaction(commands []string) string {
	lines := append([]string{"*nat", ":" + egressChain + " - [0:0]"}, commands...)
	return strings.Join(append(lines, "COMMIT", ""), "\n")
}

// writeIptablesRule replaces our whole part in one transaction, so a correct rule is never absent.
func (keeper *EgressKeeper) writeIptablesRule(ctx context.Context, lines [][]string) error {
	var commands []string
	for _, rule := range keeper.wantedChainRules() {
		commands = append(commands, strings.Join(rule, " "))
	}
	deletions, jumpKept := surplusJumpDeletions(lines, true)
	commands = append(commands, deletions...)
	if !jumpKept {
		commands = append(commands, "-A "+natSourceChain+" -j "+egressChain)
	}
	_, writeError := runFirewallProgram(ctx, natTransaction(commands), iptablesRestoreTool, "-w", "--noflush")
	return writeError
}

// removeIptablesRule removes our chain and the plain jumps to it. A chain that another program's rule jumps to
// stays, empty.
func (keeper *EgressKeeper) removeIptablesRule(ctx context.Context, list firewallTool, restore firewallTool) error {
	lines, listError := listEgressTable(ctx, list)
	if listError != nil {
		return listError
	}
	deletions, _ := surplusJumpDeletions(lines, false)
	exists := slices.ContainsFunc(lines, func(line []string) bool { return line[0] == "-N" && line[1] == egressChain })
	if !exists {
		return nil
	}
	if len(foreignEgressJumps(lines)) == 0 {
		deletions = append(deletions, "-X "+egressChain)
	}
	_, removeError := runFirewallProgram(ctx, natTransaction(deletions), restore, "-w", "--noflush")
	return removeError
}
