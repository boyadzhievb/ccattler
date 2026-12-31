// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package egresstest

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Variant is the firewall a test node has.
type Variant string

// The three variants; each is the name of its subtest.
const (
	Nftables       Variant = "nftables_only"   // Nftables has nft and no iptables.
	IptablesNft    Variant = "iptables_nft"    // IptablesNft has iptables on nf_tables, and nft.
	IptablesLegacy Variant = "iptables_legacy" // IptablesLegacy has iptables-legacy as iptables, and nft.
)

// Variants are all of them.
var Variants = []Variant{IptablesNft, IptablesLegacy, Nftables}

// Tools is the PATH of a test node: wrappers that record each firewall command and can be made to fail.
type Tools struct {
	directory    string  // directory holds the wrappers and is the whole PATH.
	Variant      Variant // Variant is the firewall of the node.
	LegacyTables string  // LegacyTables stands for /proc/net/ip_tables_names, which a test cannot read.
}

// realPath finds the program before the PATH is replaced.
func realPath(t *testing.T, program string) string {
	t.Helper()
	found, lookError := exec.LookPath(program)
	if lookError != nil {
		t.Skipf("%s is not installed", program)
	}
	return found
}

// UseFirewall replaces the PATH with one that has the firewall of the variant. It skips the variant by name
// where this machine lacks it.
func UseFirewall(t *testing.T, variant Variant) *Tools {
	t.Helper()
	tools := &Tools{directory: t.TempDir(), Variant: variant, LegacyTables: filepath.Join(t.TempDir(), "ip_tables_names")}
	for _, program := range []string{"ip", "nsenter", "sysctl", "unshare", "sh"} {
		if linkError := os.Symlink(realPath(t, program), filepath.Join(tools.directory, program)); linkError != nil {
			t.Fatal(linkError)
		}
	}
	tools.wrap(t, "nft", realPath(t, "nft"))
	if variant != Nftables {
		kind := "nft"
		if variant == IptablesLegacy {
			kind = "legacy"
			if output, probeError := exec.Command("iptables-legacy", "-t", "nat", "-S").CombinedOutput(); probeError != nil {
				t.Skipf("iptables-legacy is not usable here: %v: %s", probeError, output)
			}
			tools.SetLegacyTables(t, "nat")
		}
		for _, suffix := range []string{"", "-restore"} {
			tools.wrap(t, "iptables"+suffix, realPath(t, "iptables-"+kind+suffix))
			tools.wrap(t, "iptables-nft"+suffix, realPath(t, "iptables-nft"+suffix))
			if legacy, lookError := exec.LookPath("iptables-legacy" + suffix); lookError == nil {
				tools.wrap(t, "iptables-legacy"+suffix, legacy)
			}
		}
	}
	t.Setenv("PATH", tools.directory)
	return tools
}

// wrap puts a wrapper of the real program under the name.
func (tools *Tools) wrap(t *testing.T, name string, real string) {
	t.Helper()
	path := func(prefix string) string { return filepath.Join(tools.directory, prefix+name) }
	script := "#!/bin/sh\necho \"" + name + " $*\" >> " + filepath.Join(tools.directory, "commands") + "\n" +
		"if [ -f " + path("fail.") + " ]; then /bin/cat " + path("fail.") + " >&2; exit 4; fi\n" +
		"if [ -f " + path("ignore.") + " ]; then exit 0; fi\n" +
		"exec " + real + " \"$@\"\n"
	if writeError := os.WriteFile(path(""), []byte(script), 0o700); writeError != nil { //nolint:gosec // test wrapper
		t.Fatal(writeError)
	}
}

// Fail makes the program fail with the message.
func (tools *Tools) Fail(t *testing.T, program string, message string) {
	t.Helper()
	tools.mark(t, "fail."+program, message)
}

// Ignore makes the program succeed without doing anything.
func (tools *Tools) Ignore(t *testing.T, program string) {
	t.Helper()
	tools.mark(t, "ignore."+program, "")
}

// Heal undoes Fail and Ignore.
func (tools *Tools) Heal(t *testing.T, program string) {
	t.Helper()
	for _, name := range []string{"fail." + program, "ignore." + program} {
		if removeError := os.Remove(filepath.Join(tools.directory, name)); removeError != nil &&
			!errors.Is(removeError, fs.ErrNotExist) {
			t.Fatal(removeError)
		}
	}
}

// Remove takes the program off the PATH.
func (tools *Tools) Remove(t *testing.T, program string) {
	t.Helper()
	if removeError := os.Remove(filepath.Join(tools.directory, program)); removeError != nil {
		t.Fatal(removeError)
	}
}

// mark writes a marker a wrapper looks at.
func (tools *Tools) mark(t *testing.T, name string, content string) {
	t.Helper()
	if writeError := os.WriteFile(filepath.Join(tools.directory, name), []byte(content), 0o600); writeError != nil {
		t.Fatal(writeError)
	}
}

// SetLegacyTables writes the list of iptables-legacy's tables.
func (tools *Tools) SetLegacyTables(t *testing.T, names string) {
	t.Helper()
	if writeError := os.WriteFile(tools.LegacyTables, []byte(names+"\n"), 0o600); writeError != nil {
		t.Fatal(writeError)
	}
}

// Commands returns the firewall commands run since the last call.
func (tools *Tools) Commands(t *testing.T) []string {
	t.Helper()
	path := filepath.Join(tools.directory, "commands")
	content, readError := os.ReadFile(path) //nolint:gosec // G304: a file under the test directory
	if errors.Is(readError, fs.ErrNotExist) {
		return nil
	}
	if readError != nil {
		t.Fatal(readError)
	}
	if removeError := os.Remove(path); removeError != nil {
		t.Fatal(removeError)
	}
	return strings.Split(strings.TrimSpace(string(content)), "\n")
}

// Writes returns the commands that change a firewall.
func Writes(commands []string) []string {
	var writes []string
	for _, command := range commands {
		fields := strings.Fields(command)
		reading := strings.HasSuffix(command, " -S") || strings.HasSuffix(command, " --version") ||
			(len(fields) > 2 && fields[0] == "nft" && fields[1] == "-j" && fields[2] == "list")
		if !reading {
			writes = append(writes, command)
		}
	}
	return writes
}

// Flush removes all firewall rules of the node, as the tools of the variant do. Each table of iptables-legacy
// goes in one step: an agent that runs beside it can add a rule between a flush and the removal of its chain.
func (tools *Tools) Flush(t *testing.T) {
	t.Helper()
	Run(t, "nft flush ruleset")
	if tools.Variant != IptablesLegacy {
		return
	}
	restore := exec.Command("iptables-legacy-restore", "-w")
	restore.Stdin = strings.NewReader("*nat\nCOMMIT\n*filter\nCOMMIT\n")
	if output, restoreError := restore.CombinedOutput(); restoreError != nil {
		t.Fatalf("emptying the tables of iptables-legacy: %v: %s", restoreError, output)
	}
}
