// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_contract_test.go runs the same cases against the fake network plugin and, as root on Linux with the
// plugins installed, against the real bridge and host-local plugins, in a throwaway network (M360).
package runtime

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"testing"
	"time"
)

const (
	contractNetwork = "cca-contract"    // contractNetwork is the throwaway network of the real plugins.
	contractBridge  = "ccacontract0"    // contractBridge is its bridge.
	contractSubnet  = "10.231.231.0/24" // contractSubnet is its subnet.
)

// pluginUnderTest is one machine with a plugin, seen through the runtime that reads it.
type pluginUnderTest struct {
	runtime *ContainerdRuntime // runtime has the machine's host and plugin.
}

// realPluginUnderTest returns the real plugins in a network of their own, or skips.
func realPluginUnderTest(t *testing.T) pluginUnderTest {
	t.Helper()
	if goruntime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("the contract with the real CNI plugins runs as root on Linux only")
	}
	if !slices.ContainsFunc(cniPluginDirectories, func(directory string) bool {
		_, statError := os.Stat(directory + "/bridge")
		return statError == nil
	}) {
		t.Skip("the CNI bridge plugin is not installed")
	}
	conflist := fmt.Sprintf(`{"cniVersion":%q,"name":%q,"plugins":[{"type":"bridge","bridge":%q,"isGateway":true,`+
		`"ipMasq":true,"ipam":{"type":"host-local","subnet":%q,"routes":[{"dst":"0.0.0.0/0"}]}}]}`,
		cniConfVersion, contractNetwork, contractBridge, contractSubnet)
	plugin, initError := newContainerdCNINetwork([]byte(conflist))
	if initError != nil {
		t.Fatal(initError)
	}
	t.Cleanup(func() {
		removeNetworkDirectory(t, filepath.Join(cniReservationDirectory, contractNetwork))
		if output, deleteError := exec.Command("ip", "link", "del", contractBridge).CombinedOutput(); deleteError != nil {
			t.Logf("bridge %s not removed: %v: %s", contractBridge, deleteError, output)
		}
	})
	host := newMachineNetworkHost()
	directory := t.TempDir()
	host.recordDirectory, host.lockDirectory = directory+"/records", directory+"/lock"
	return pluginUnderTest{runtime: &ContainerdRuntime{networkName: contractNetwork, networkCIDR: contractSubnet,
		cniNetwork: plugin, host: host, releaseTimeout: time.Minute, releaseBudget: time.Minute}}
}

// removeNetworkDirectory removes what the address plugin leaves of the throwaway network: its two own files,
// then the directory, which stays if anything else is in it.
func removeNetworkDirectory(t *testing.T, directory string) {
	for _, path := range []string{filepath.Join(directory, "lock"), filepath.Join(directory, "last_reserved_ip.0"), directory} {
		if removeError := removeFile(path); removeError != nil {
			t.Logf("%s not removed: %v", path, removeError)
		}
	}
}

// fakePluginUnderTest returns the fake plugin on a fake machine.
func fakePluginUnderTest(t *testing.T) pluginUnderTest {
	machine := newFakeMachine(t)
	return pluginUnderTest{runtime: machine.newRuntime()}
}

// contractID is an instance ID that no earlier run used.
func contractID(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("contract-%d", time.Now().UnixNano())
}

// add creates the namespace and runs the plugin's ADD.
func (plugin pluginUnderTest) add(t *testing.T, instanceID string) error {
	t.Helper()
	path := plugin.runtime.namespacePath(instanceID)
	if _, statError := os.Stat(path); statError != nil {
		if createError := plugin.runtime.host.createNamespace(path); createError != nil {
			t.Fatal(createError)
		}
	}
	_, addError := plugin.runtime.cniNetwork.Setup(context.Background(), instanceID, path)
	return addError
}

// del runs the plugin's DEL with the path.
func (plugin pluginUnderTest) del(instanceID string, path string) error {
	return plugin.runtime.cniNetwork.Remove(context.Background(), instanceID, path)
}

// state is what the machine shows of the ID: reservations, POSTROUTING rules, chain and stored attachment.
func (plugin pluginUnderTest) state(t *testing.T, instanceID string) (reservations int, rules int, chain bool, attachment bool) {
	t.Helper()
	inventory, readError := plugin.runtime.readNetworkResources()
	if readError != nil {
		t.Fatal(readError)
	}
	own, natError := plugin.runtime.readOwnNATEntries(context.Background(), instanceID)
	if natError != nil {
		t.Fatal(natError)
	}
	if resources := inventory.byID[instanceID]; resources != nil {
		reservations, attachment = len(resources.reservations), resources.attached
	}
	return reservations, len(own.rules), own.chain != "", attachment
}

// expect fails unless the machine shows exactly this of the ID.
func (plugin pluginUnderTest) expect(t *testing.T, instanceID string, reservations int, rules int, chain bool, attachment bool) {
	t.Helper()
	gotReservations, gotRules, gotChain, gotAttachment := plugin.state(t, instanceID)
	if gotReservations != reservations || gotRules != rules || gotChain != chain || gotAttachment != attachment {
		t.Errorf("reservations %d rules %d chain %v attachment %v, want %d %d %v %v",
			gotReservations, gotRules, gotChain, gotAttachment, reservations, rules, chain, attachment)
	}
}

// cleanUp releases what a case left.
func (plugin pluginUnderTest) cleanUp(instanceID string) {
	path := plugin.runtime.namespacePath(instanceID)
	_ = plugin.del(instanceID, path)
	_ = plugin.runtime.host.removeNamespace(path)
	_ = plugin.runtime.removeSurvivingNATRules(context.Background(), instanceID)
}

// TestNetworkPluginContract: the fake answers as the real plugins do, and the runtime reads what they write.
func TestNetworkPluginContract(t *testing.T) {
	cases := map[string]func(t *testing.T, plugin pluginUnderTest, instanceID string){
		"add then delete": func(t *testing.T, plugin pluginUnderTest, instanceID string) {
			mustSucceed(t, plugin.add(t, instanceID))
			plugin.expect(t, instanceID, 1, 1, true, true)
			path := plugin.runtime.namespacePath(instanceID)
			mustSucceed(t, plugin.del(instanceID, path))
			plugin.expect(t, instanceID, 0, 0, false, false)
			mustSucceed(t, plugin.del(instanceID, path))
			mustSucceed(t, plugin.del(instanceID, ""))
		},
		"delete with the namespace gone": func(t *testing.T, plugin pluginUnderTest, instanceID string) {
			mustSucceed(t, plugin.add(t, instanceID))
			path := plugin.runtime.namespacePath(instanceID)
			mustSucceed(t, plugin.runtime.host.removeNamespace(path))
			mustSucceed(t, plugin.del(instanceID, path))
			plugin.expect(t, instanceID, 0, 1, true, false)
			mustSucceed(t, plugin.runtime.removeSurvivingNATRules(context.Background(), instanceID))
			plugin.expect(t, instanceID, 0, 0, false, false)
		},
		"an existing reservation": func(t *testing.T, plugin pluginUnderTest, instanceID string) {
			mustSucceed(t, plugin.add(t, instanceID))
			mustSucceed(t, plugin.runtime.host.removeNamespace(plugin.runtime.namespacePath(instanceID)))
			if addError := plugin.add(t, instanceID); addError == nil {
				t.Error("a second address for the same ID was given")
			}
		},
		"delete after two adds": func(t *testing.T, plugin pluginUnderTest, instanceID string) {
			path := plugin.runtime.namespacePath(instanceID)
			mustSucceed(t, plugin.add(t, instanceID))
			mustSucceed(t, plugin.runtime.host.removeNamespace(path))
			mustSucceed(t, plugin.del(instanceID, path))
			mustSucceed(t, plugin.add(t, instanceID))
			if delError := plugin.del(instanceID, path); delError == nil {
				t.Error("the delete reports success although the chain is still used")
			}
			if reservations, rules, _, _ := plugin.state(t, instanceID); reservations != 0 || rules != 1 {
				t.Errorf("reservations %d rules %d, want the address released and the old rule left", reservations, rules)
			}
		},
		"empty reservation": func(t *testing.T, plugin pluginUnderTest, instanceID string) {
			mustSucceed(t, plugin.add(t, instanceID))
			inventory, readError := plugin.runtime.readNetworkResources()
			mustSucceed(t, readError)
			reservation := inventory.byID[instanceID].reservations[0]
			mustSucceed(t, os.WriteFile(reservation, nil, 0o600))
			defer func() { _ = os.Remove(reservation) }()
			mustSucceed(t, plugin.del(instanceID, plugin.runtime.namespacePath(instanceID)))
			assertKept(t, reservation)
		},
	}
	for name, subject := range map[string]func(t *testing.T) pluginUnderTest{"fake": fakePluginUnderTest, "real": realPluginUnderTest} {
		t.Run(name, func(t *testing.T) {
			plugin := subject(t)
			for caseName, run := range cases {
				t.Run(caseName, func(t *testing.T) {
					instanceID := contractID(t)
					defer plugin.cleanUp(instanceID)
					run(t, plugin, instanceID)
				})
			}
		})
	}
}

// mustSucceed stops the case on an error.
func mustSucceed(t *testing.T, operationError error) {
	t.Helper()
	if operationError != nil {
		t.Fatal(operationError)
	}
}
