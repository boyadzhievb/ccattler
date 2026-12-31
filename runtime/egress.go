// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// egress.go keeps the node's own masquerade rule for its container subnets (M376): the containers' way to
// machines outside the cluster comes back after a firewall flush, when the plugin's rules are gone.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const (
	// egressPassLimit bounds one pass over the rule, waiting for the iptables lock included.
	egressPassLimit = 5 * time.Second

	// LegacyTablesFile lists the tables of iptables-legacy that the kernel has.
	LegacyTablesFile = "/proc/net/ip_tables_names"

	// egressMulticast is the multicast range, whose source is kept.
	egressMulticast = "224.0.0.0/4"
)

// egressPlace is the firewall interface a rule is written through.
type egressPlace string

// The three places a rule can be.
const (
	placeNftables       egressPlace = "nftables"        // placeNftables is the table "ip cca_egress".
	placeIptablesNft    egressPlace = "iptables-nft"    // placeIptablesNft is the chain in iptables on nf_tables.
	placeIptablesLegacy egressPlace = "iptables-legacy" // placeIptablesLegacy is the chain in iptables-legacy.
)

// EgressKeeper keeps one masquerade rule of CCattler's own for each container subnet of the node. Its methods
// are not safe for concurrent use: the network loop calls Ensure, the stop calls Remove after the loop ended.
type EgressKeeper struct {
	networkName      string         // networkName is the container network whose containers the plugin serves.
	subnets          []netip.Prefix // subnets are the node's container subnets, sorted and without duplicates.
	subnetError      error          // subnetError says why the subnets cannot be used.
	legacyTablesFile string         // legacyTablesFile lists the tables of iptables-legacy.
	clearedFor       egressPlace    // clearedFor is the place for which our parts elsewhere were removed, "" none.
	// existingHolders returns the IDs under which the containers that exist can hold rules of the plugin, without
	// the store. Without one, every holder of a rule counts as existing.
	existingHolders func(context.Context) (map[string]bool, error)
}

// NewEgressKeeper returns the keeper of the rule for the subnets of the named container network. A subnet that
// is not IPv4 makes every pass fail.
func NewEgressKeeper(networkName string, legacyTablesFile string, subnetCIDRs ...string) *EgressKeeper {
	keeper := &EgressKeeper{networkName: networkName, legacyTablesFile: legacyTablesFile}
	for _, subnetCIDR := range subnetCIDRs {
		prefix, parseError := netip.ParsePrefix(subnetCIDR)
		if parseError != nil || !prefix.Addr().Is4() {
			keeper.subnetError = fmt.Errorf("the container subnet %q is not an IPv4 subnet", subnetCIDR)
			continue
		}
		keeper.subnets = append(keeper.subnets, prefix.Masked())
	}
	slices.SortFunc(keeper.subnets, netip.Prefix.Compare)
	keeper.subnets = slices.Compact(keeper.subnets)
	if len(keeper.subnets) == 0 && keeper.subnetError == nil {
		keeper.subnetError = errors.New("the node has no container subnet")
	}
	return keeper
}

// egressReading is what a place holds of the rule.
type egressReading struct {
	nftables bool       // nftables is set when the plugin would write with nft, not with iptables.
	right    bool       // right is set when the rule is exactly as wanted.
	lines    [][]string // lines is the nat table of iptables, nil for nft.
}

// Ensure makes the rule of every subnet complete and reports whether it wrote. An error says why the rule is
// not known to be right; a failed reading leads to no write.
func (keeper *EgressKeeper) Ensure(ctx context.Context) (bool, error) {
	if keeper.subnetError != nil {
		return false, keeper.subnetError
	}
	ctx, cancelPass := context.WithTimeout(ctx, egressPassLimit)
	defer cancelPass()
	reading, readError := keeper.readChosenPlace(ctx)
	if readError != nil {
		return false, readError
	}
	restored := false
	if !reading.right {
		var writeError error
		if reading, writeError = keeper.restore(ctx, reading); writeError != nil {
			return false, writeError
		}
		restored = true
	}
	keeper.clearOtherPlaces(ctx, reading, restored)
	if foreign := foreignEgressJumps(reading.lines); len(foreign) > 0 {
		return restored, fmt.Errorf("another program's rule jumps to %s and is left alone: %s",
			egressChain, strings.Join(foreign, "; "))
	}
	return restored, nil
}

// readChosenPlace reads the rule through the interface the plugin uses: iptables when it can read its rules,
// nft only when iptables is not installed.
func (keeper *EgressKeeper) readChosenPlace(ctx context.Context) (egressReading, error) {
	lines, tableError := listEgressTable(ctx, iptablesTool)
	switch {
	case tableError == nil:
		return egressReading{right: keeper.iptablesRuleIsRight(lines), lines: lines}, nil
	case !errors.Is(tableError, exec.ErrNotFound):
		return egressReading{}, fmt.Errorf("iptables cannot read its rules%s, no rule is written: %w", variantNote(ctx), tableError)
	}
	right, chainError := keeper.nftRuleIsRight(ctx)
	switch {
	case errors.Is(chainError, exec.ErrNotFound):
		return egressReading{}, errors.New("neither iptables nor nft is installed, no rule is written")
	case chainError != nil:
		return egressReading{}, fmt.Errorf("iptables is not installed and nft cannot read its rules: %w", chainError)
	}
	return egressReading{nftables: true, right: right}, nil
}

// variantNote names the variant of iptables for a report, "" when it cannot be told. The pass's time can be
// used up by then, so it has its own.
func variantNote(ctx context.Context) string {
	noteContext, cancelNote := context.WithTimeout(context.WithoutCancel(ctx), firewallWaitDelay)
	defer cancelNote()
	_, description, versionError := describePlace(noteContext, false)
	if versionError != nil {
		return ""
	}
	return " (" + description + ")"
}

// restore checks that the containers' rules are not somewhere else, writes our whole part in one transaction
// and reads it again.
func (keeper *EgressKeeper) restore(ctx context.Context, reading egressReading) (egressReading, error) {
	place, description, placeError := describePlace(ctx, reading.nftables)
	if placeError != nil {
		return reading, placeError
	}
	if evidenceError := keeper.checkEvidence(ctx, place, description); evidenceError != nil {
		return reading, evidenceError
	}
	var writeError error
	if reading.nftables {
		writeError = keeper.writeNftRule(ctx)
	} else {
		writeError = keeper.writeIptablesRule(ctx, reading.lines)
	}
	if writeError != nil {
		return reading, fmt.Errorf("writing the rule with %s failed: %w", description, writeError)
	}
	after, readError := keeper.readChosenPlace(ctx)
	if readError != nil {
		return reading, fmt.Errorf("the rule written with %s cannot be confirmed: %w", description, readError)
	}
	if !after.right {
		return reading, fmt.Errorf("the rule is not there after it was written with %s", description)
	}
	return after, nil
}

// describePlace names the chosen interface: its place and how a report calls it.
func describePlace(ctx context.Context, nftables bool) (egressPlace, string, error) {
	if nftables {
		return placeNftables, "nft", nil
	}
	version, versionError := runFirewallProgram(ctx, "", iptablesTool, "--version")
	if versionError != nil {
		return "", "", fmt.Errorf("the variant of iptables cannot be told, no rule is written: %w", versionError)
	}
	return placeOfVersion(version), strings.TrimSpace(version), nil
}

// placeOfVersion returns the variant of iptables that "iptables --version" printed.
func placeOfVersion(version string) egressPlace {
	if strings.Contains(version, "(legacy)") {
		return placeIptablesLegacy
	}
	return placeIptablesNft
}

// checkEvidence refuses a write when rules of the network's existing containers are in another place than the
// chosen one. Rules of removed containers stay behind after a switch of the variant and say nothing.
func (keeper *EgressKeeper) checkEvidence(ctx context.Context, chosen egressPlace, description string) error {
	for _, place := range []egressPlace{placeNftables, placeIptablesNft, placeIptablesLegacy} {
		if place == chosen {
			continue
		}
		holders, name, readError := keeper.containerRulesIn(ctx, place)
		if readError != nil {
			return fmt.Errorf("%s cannot be checked for containers' rules, no rule is written: %w", name, readError)
		}
		existing, existingError := keeper.existingOf(ctx, holders)
		if existingError != nil {
			return fmt.Errorf("rules of containers %s are in %s and whether they still exist is unknown, "+
				"no rule is written: %w", strings.Join(holders, ", "), name, existingError)
		}
		if holders = existing; len(holders) > 0 {
			return fmt.Errorf("rules of containers %s are in %s, but the node writes with %s: no rule is written",
				strings.Join(holders, ", "), name, description)
		}
	}
	return nil
}

// existingOf returns the holders whose container exists. The containers are listed only when there is a holder.
func (keeper *EgressKeeper) existingOf(ctx context.Context, holders []string) ([]string, error) {
	if len(holders) == 0 || keeper.existingHolders == nil {
		return holders, nil
	}
	existing, listError := keeper.existingHolders(ctx)
	if listError != nil {
		return nil, listError
	}
	return slices.DeleteFunc(slices.Clone(holders), func(holder string) bool { return !existing[holder] }), nil
}

// containerRulesIn returns the containers of the network that have a rule of the plugin in the place, and what
// a report calls the place. A program that is not installed holds none.
func (keeper *EgressKeeper) containerRulesIn(ctx context.Context, place egressPlace) ([]string, string, error) {
	var lines [][]string
	var rules []nftRule
	var readError error
	name := string(place)
	switch place {
	case placeNftables:
		name = "the nftables table " + nftFamily + " " + nftTable
		rules, readError = readNftRules(ctx, runFirewallTool)
	case placeIptablesNft:
		lines, readError = listEgressTable(ctx, iptablesNftTool)
	case placeIptablesLegacy:
		var listed bool
		if listed, readError = keeper.legacyTableExists(); listed {
			lines, readError = listEgressTable(ctx, iptablesLegacyTool)
		}
	}
	if readError != nil && !errors.Is(readError, exec.ErrNotFound) {
		return nil, name, readError
	}
	return masqueradeHolders(keeper.networkName, lines, rules), name, nil
}

// legacyTableExists reports whether iptables-legacy has a nat table.
func (keeper *EgressKeeper) legacyTableExists() (bool, error) {
	return legacyNATTableExists(keeper.legacyTablesFile)
}

// legacyNATTableExists reports whether the file of iptables-legacy's tables lists nat. Asking iptables-legacy
// itself would create one.
func legacyNATTableExists(tablesFile string) (bool, error) {
	content, readError := os.ReadFile(tablesFile) //nolint:gosec // G304: the kernel's list, or a test's stand-in
	if errors.Is(readError, fs.ErrNotExist) {
		return false, nil
	}
	if readError != nil {
		return false, readError
	}
	return slices.Contains(strings.Fields(string(content)), "nat"), nil
}

// clearOtherPlaces removes our part from the places not chosen, once per process and per change of the choice.
func (keeper *EgressKeeper) clearOtherPlaces(ctx context.Context, reading egressReading, restored bool) {
	changed := keeper.clearedFor == "" || reading.nftables != (keeper.clearedFor == placeNftables) || restored
	if !changed {
		return
	}
	chosen, _, placeError := describePlace(ctx, reading.nftables)
	if placeError != nil || chosen == keeper.clearedFor {
		return
	}
	if removeError := keeper.removeFrom(ctx, chosen); removeError != nil {
		logEgressCleanup(removeError) // two correct rules do no harm; the next pass tries again
		return
	}
	keeper.clearedFor = chosen
}

// Remove takes our part away from every place it can be in.
func (keeper *EgressKeeper) Remove(ctx context.Context) error {
	ctx, cancelRemove := context.WithTimeout(ctx, egressPassLimit)
	defer cancelRemove()
	removeError := keeper.removeIptablesRule(ctx, iptablesTool, iptablesRestoreTool)
	if errors.Is(removeError, exec.ErrNotFound) {
		removeError = nil
	}
	keeper.clearedFor = ""
	return errors.Join(removeError, keeper.removeFrom(ctx, ""))
}

// removeFrom removes our part from nft and both named iptables variants, except the given one.
func (keeper *EgressKeeper) removeFrom(ctx context.Context, keep egressPlace) error {
	var failures []error
	note := func(removeError error) {
		if removeError != nil && !errors.Is(removeError, exec.ErrNotFound) {
			failures = append(failures, removeError)
		}
	}
	if keep != placeNftables {
		note(removeNftRule(ctx))
	}
	if keep != placeIptablesNft {
		note(keeper.removeIptablesRule(ctx, iptablesNftTool, iptablesNftRestoreTool))
	}
	if keep != placeIptablesLegacy {
		listed, listError := keeper.legacyTableExists()
		note(listError)
		if listed {
			note(keeper.removeIptablesRule(ctx, iptablesLegacyTool, iptablesLegacyRestoreTool))
		}
	}
	return errors.Join(failures...)
}
