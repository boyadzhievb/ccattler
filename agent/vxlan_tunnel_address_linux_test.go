// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// The tunnel address is kept right and does not stop a container network from being created (M375), with the
// real ip in a private network.

package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/boyadzhievb/ccattler/network"
	"github.com/boyadzhievb/ccattler/runtime"
	"github.com/boyadzhievb/ccattler/runtime/egresstest"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// wantedTunnelAddress is the tunnel address of the tested node's subnet, as ip prints it.
const wantedTunnelAddress = "inet 10.100.1.0/32 "

// startTunnelNode gives the private network a card and returns a reconciler of a node that has one peer.
func startTunnelNode(t *testing.T) *VXLANReconciler {
	t.Helper()
	for _, commandLine := range []string{
		"ip link set lo up", "ip link add lan0 type dummy", "ip addr add 192.0.2.1/24 dev lan0",
		"ip link set lan0 up",
	} {
		egresstest.Run(t, commandLine)
	}
	facts := store.NewMemoryStore()
	t.Cleanup(func() { _ = facts.Close() })
	for key, value := range map[string]string{
		types.KeyObservedNodeAddress(overlayPeerID): "192.0.2.2",
		types.KeyNetworkNodeSubnet(overlayNodeID):   overlayNodeSubnet,
		types.KeyNetworkNodeSubnet(overlayPeerID):   overlayPeerSubnet,
	} {
		if _, putError := facts.Put(context.Background(), key, []byte(value)); putError != nil {
			t.Fatal(putError)
		}
	}
	reconciler := NewVXLANReconciler(overlayNodeID, facts, "192.0.2.1", overlayClusterCIDR)
	if _, subnetError := reconciler.AwaitSubnet(context.Background(), time.Millisecond); subnetError != nil {
		t.Fatal(subnetError)
	}
	return reconciler
}

// tunnelAddresses is the tunnel interface's IPv4 addresses, as ip prints them.
func tunnelAddresses(t *testing.T) string {
	t.Helper()
	return egresstest.Run(t, "ip -4 -o addr show dev cca-vxlan0")
}

// assertOnlyTunnelAddress wants the interface to have the wanted address and no other IPv4 one.
func assertOnlyTunnelAddress(t *testing.T) {
	t.Helper()
	addresses := tunnelAddresses(t)
	if strings.Count(addresses, "inet ") != 1 || !strings.Contains(addresses, wantedTunnelAddress) {
		t.Errorf("addresses of the tunnel interface:\n%swant only %s", addresses, wantedTunnelAddress)
	}
}

// assertPeerRoute wants the route to the other node's containers.
func assertPeerRoute(t *testing.T) {
	t.Helper()
	if routes := egresstest.Run(t, "ip route show dev cca-vxlan0"); !strings.Contains(routes, overlayPeerSubnet) {
		t.Errorf("routes of the tunnel interface: %q, want one to %s", routes, overlayPeerSubnet)
	}
}

// wrapIP puts a script before the real ip that logs the arguments and, after each command that changes an
// address, how many routes the tunnel has. It fails the commands that start with failOn. It returns the log.
func wrapIP(t *testing.T, failOn string) string {
	t.Helper()
	realIP, lookError := exec.LookPath("ip")
	if lookError != nil {
		t.Fatal(lookError)
	}
	binaries := t.TempDir()
	commandLog := filepath.Join(binaries, "commands.log")
	failCase := ""
	if failOn != "" {
		failCase = "case \"$*\" in \"" + failOn + "\"*) echo 'refused by the test' >&2; exit 2;; esac\n"
	}
	script := "#!/bin/sh\necho \"$*\" >>'" + commandLog + "'\n" + failCase +
		"'" + realIP + "' \"$@\"; status=$?\n" +
		"case \"$*\" in 'addr add'*|'addr del'*) echo \"routes $('" + realIP +
		"' route show dev cca-vxlan0 | wc -l)\" >>'" + commandLog + "';; esac\nexit $status\n"
	if writeError := os.WriteFile(filepath.Join(binaries, "ip"), []byte(script), 0o700); writeError != nil { //nolint:gosec // an executable stand-in
		t.Fatal(writeError)
	}
	t.Setenv("PATH", binaries+string(os.PathListSeparator)+os.Getenv("PATH"))
	return commandLog
}

// readLog returns the log, "" when nothing was written.
func readLog(t *testing.T, path string) string {
	t.Helper()
	content, readError := os.ReadFile(path) //nolint:gosec // the test's own file
	if readError != nil && !os.IsNotExist(readError) {
		t.Fatal(readError)
	}
	return string(content)
}

// inTunnelNetwork runs the body in a private network with a node that has one peer.
func inTunnelNetwork(t *testing.T, body func(t *testing.T, reconciler *VXLANReconciler)) {
	t.Helper()
	requireOverlayTools(t)
	if egresstest.RunInPrivateNetwork(t, privateNetworkProbe) {
		body(t, startTunnelNode(t))
	}
}

// TestTunnelAddressIsRestored: spec node-network, "Somebody removed it".
func TestTunnelAddressIsRestored(t *testing.T) {
	inTunnelNetwork(t, func(t *testing.T, reconciler *VXLANReconciler) {
		if passError := reconciler.Reconcile(context.Background()); passError != nil {
			t.Fatal(passError)
		}
		assertOnlyTunnelAddress(t)
		linkLocal := egresstest.Run(t, "ip -6 -o addr show dev cca-vxlan0 scope link")
		egresstest.Run(t, "ip addr del 10.100.1.0/32 dev cca-vxlan0")
		if routes := egresstest.Run(t, "ip route show dev cca-vxlan0"); strings.Contains(routes, overlayPeerSubnet) {
			t.Fatalf("the route is still there without the address: %q", routes)
		}
		if passError := reconciler.Reconcile(context.Background()); passError != nil {
			t.Fatal(passError)
		}
		assertOnlyTunnelAddress(t)
		assertPeerRoute(t)
		if after := egresstest.Run(t, "ip -6 -o addr show dev cca-vxlan0 scope link"); (linkLocal == "") != (after == "") {
			t.Errorf("the IPv6 link-local address changed: %q, then %q", linkLocal, after)
		}
	})
}

// TestTunnelAddressFollowsSubnet: spec node-network, "The node has another container subnet".
func TestTunnelAddressFollowsSubnet(t *testing.T) {
	inTunnelNetwork(t, func(t *testing.T, reconciler *VXLANReconciler) {
		for _, commandLine := range []string{ // an interface left by an agent with the subnet 10.100.7.0/24
			"ip link add cca-vxlan0 type vxlan id 42 dstport 4789 dev lan0 local 192.0.2.1",
			"ip link set cca-vxlan0 up mtu 1450", "ip addr add 10.100.7.0/32 dev cca-vxlan0",
			"ip route add " + overlayPeerSubnet + " via 10.100.2.0 dev cca-vxlan0 onlink",
		} {
			egresstest.Run(t, commandLine)
		}
		commandLog := wrapIP(t, "")
		if passError := reconciler.Reconcile(context.Background()); passError != nil {
			t.Fatal(passError)
		}
		assertOnlyTunnelAddress(t)
		assertPeerRoute(t)
		if commands := readLog(t, commandLog); !strings.Contains(commands, "addr del") ||
			strings.Contains(commands, "routes 0\n") {
			t.Errorf("an address was not removed, or the routes were lost on the way:\n%s", commands)
		}
	})
}

// TestTunnelAddressFailureIsFailedSetup: spec node-network, "It cannot be set".
func TestTunnelAddressFailureIsFailedSetup(t *testing.T) {
	inTunnelNetwork(t, func(t *testing.T, reconciler *VXLANReconciler) {
		wrapIP(t, "addr add")
		for pass := range 2 {
			passError := reconciler.Reconcile(context.Background())
			if passError == nil || !strings.Contains(passError.Error(), "refused by the test") {
				t.Errorf("pass %d: error = %v, want the failure to set the address", pass, passError)
			}
			assertPeerRoute(t)
		}
	})
}

// TestTunnelAddressIsLeftAlone: spec node-network, "Nothing to do".
func TestTunnelAddressIsLeftAlone(t *testing.T) {
	inTunnelNetwork(t, func(t *testing.T, reconciler *VXLANReconciler) {
		if passError := reconciler.Reconcile(context.Background()); passError != nil {
			t.Fatal(passError)
		}
		commandLog := wrapIP(t, "")
		if passError := reconciler.Reconcile(context.Background()); passError != nil {
			t.Fatal(passError)
		}
		for _, command := range strings.Split(readLog(t, commandLog), "\n") {
			if strings.HasPrefix(command, "addr ") {
				t.Errorf("a pass with nothing to do ran: ip %s", command)
			}
		}
	})
}

// fakeNerdctlNetwork puts a nerdctl on the PATH that keeps one network and, like the real one, refuses to
// create it while an interface has an address in the subnet. Files in the returned directory steer and record
// it: "network" exists, "broken" makes it fail, "hang" makes it not answer, "calls" lists what was run.
func fakeNerdctlNetwork(t *testing.T) string {
	t.Helper()
	state := t.TempDir()
	script := `#!/bin/sh
state='` + state + `'
echo "$*" >>"$state/calls"
[ -f "$state/hang" ] && sleep 60
[ -f "$state/broken" ] && { echo 'nerdctl is broken' >&2; exit 1; }
case "$1 $2" in
"network inspect") [ -f "$state/network" ] || { echo 'no such network' >&2; exit 1; } ;;
"network ls") if [ -f "$state/network" ]; then echo cca-net; fi ;;
"network create")
    ip -4 -o addr show | grep -q ' inet 10\.100\.1\.' && { echo 'subnet overlaps with another network' >&2; exit 1; }
    touch "$state/network" ;;
esac
`
	if writeError := os.WriteFile(filepath.Join(state, "nerdctl"), []byte(script), 0o700); writeError != nil { //nolint:gosec // an executable stand-in
		t.Fatal(writeError)
	}
	t.Setenv("PATH", state+string(os.PathListSeparator)+os.Getenv("PATH"))
	return state
}

// networkedSimulator is a simulator that creates its container network the way the nerdctl runtime does.
type networkedSimulator struct {
	runtime.Runtime                           // Runtime runs the instances.
	nerdctl         *runtime.ContainerRuntime // nerdctl owns the container network.
}

// EnsureContainerNetwork hands the request to the nerdctl runtime.
func (simulator networkedSimulator) EnsureContainerNetwork(ctx context.Context, beforeCreate func(context.Context) error) error {
	return simulator.nerdctl.EnsureContainerNetwork(ctx, beforeCreate)
}

// newNerdctlRuntime returns a nerdctl runtime with the agent's network, using the fake on the PATH.
func newNerdctlRuntime() *runtime.ContainerRuntime {
	nerdctl := runtime.NewContainerRuntime()
	nerdctl.SetNetwork("cca-net", overlayNodeSubnet)
	return nerdctl
}

// withNerdctlAgent wires the reconciler to an agent with a nerdctl network, as the agent's start does.
func withNerdctlAgent(t *testing.T, reconciler *VXLANReconciler) *Agent {
	t.Helper()
	nodeAgent := New(overlayNodeID, reconciler.factStore,
		networkedSimulator{Runtime: runtime.NewSimulatorRuntime(), nerdctl: newNerdctlRuntime()})
	nodeAgent.SetVXLANReconciler(reconciler)
	return nodeAgent
}

// exists reports whether the file is there.
func exists(path string) bool {
	_, statError := os.Stat(path)
	return statError == nil
}

// TestContainerNetworkExistsBeforeTunnelAddress: spec node-network, "New node with nerdctl".
func TestContainerNetworkExistsBeforeTunnelAddress(t *testing.T) {
	inTunnelNetwork(t, func(t *testing.T, reconciler *VXLANReconciler) {
		nerdctl := fakeNerdctlNetwork(t)
		nodeAgent := withNerdctlAgent(t, reconciler)
		nodeAgent.SetDataPlaneProvider(network.NewSimulatorDataPlane())
		nodeAgent.SetInterval(startPassInterval)
		nodeAgent.networkPassInterval = startPassInterval
		facts := reconciler.factStore
		for key, value := range map[string]string{
			types.KeyDesiredServiceImage("app"):                    "image:app",
			types.KeyObservedInstanceService("app-1"):              "app",
			types.KeyObservedInstanceState("app-1"):                string(types.InstancePending),
			types.KeyPlacementNodeInstance(overlayNodeID, "app-1"): "",
		} {
			if _, putError := facts.Put(context.Background(), key, []byte(value)); putError != nil {
				t.Fatal(putError)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			_ = nodeAgent.Run(ctx)
		}()
		defer func() {
			cancel()
			<-stopped
		}()
		waitFor(t, startTestLimit, "the network, the tunnel address and the running instance", func() bool {
			state, readError := facts.Get(context.Background(), types.KeyObservedInstanceState("app-1"))
			addresses, _ := exec.Command("ip", "-4", "-o", "addr", "show", "dev", vxlanInterfaceName).Output()
			return exists(filepath.Join(nerdctl, "network")) && strings.Contains(string(addresses), wantedTunnelAddress) &&
				readError == nil && string(state.Value) == string(types.InstanceRunning)
		})
		if creations := strings.Count(readLog(t, filepath.Join(nerdctl, "calls")), "network create"); creations != 1 {
			t.Errorf("the network was created %d times", creations)
		}
	})
}

// TestContainerNetworkIsRetriedBeforeTunnelAddress: spec node-network, "The network cannot be created yet".
func TestContainerNetworkIsRetriedBeforeTunnelAddress(t *testing.T) {
	inTunnelNetwork(t, func(t *testing.T, reconciler *VXLANReconciler) {
		nerdctl := fakeNerdctlNetwork(t)
		withNerdctlAgent(t, reconciler)
		broken := filepath.Join(nerdctl, "broken")
		if writeError := os.WriteFile(broken, nil, 0o600); writeError != nil {
			t.Fatal(writeError)
		}
		for pass := range 2 {
			passError := reconciler.Reconcile(context.Background())
			if passError == nil || !strings.Contains(passError.Error(), "nerdctl is broken") {
				t.Errorf("pass %d: error = %v, want nerdctl's", pass, passError)
			}
			if addresses := tunnelAddresses(t); addresses != "" {
				t.Errorf("an address was set without the network: %s", addresses)
			}
			assertPeerRoute(t)
		}
		if removeError := os.Remove(broken); removeError != nil {
			t.Fatal(removeError)
		}
		if passError := reconciler.Reconcile(context.Background()); passError != nil {
			t.Fatal(passError)
		}
		assertOnlyTunnelAddress(t)
		calls := filepath.Join(nerdctl, "calls")
		before := readLog(t, calls)
		if passError := reconciler.Reconcile(context.Background()); passError != nil || readLog(t, calls) != before {
			t.Errorf("after a success: error = %v, calls:\n%s", passError, readLog(t, calls))
		}
	})
}

// TestLeftTunnelAddressDoesNotBlockContainerNetwork: spec node-network, "An address left by a killed agent".
// While nerdctl cannot say whether the network is there, or it is there, the address stays.
func TestLeftTunnelAddressDoesNotBlockContainerNetwork(t *testing.T) {
	inTunnelNetwork(t, func(t *testing.T, reconciler *VXLANReconciler) {
		nerdctl := fakeNerdctlNetwork(t)
		for _, commandLine := range []string{
			"ip link add cca-vxlan0 type vxlan id 42 dstport 4789 dev lan0 local 192.0.2.1",
			"ip link set cca-vxlan0 up mtu 1450", "ip addr add 10.100.1.0/32 dev cca-vxlan0",
		} {
			egresstest.Run(t, commandLine)
		}
		withNerdctlAgent(t, reconciler)
		broken := filepath.Join(nerdctl, "broken")
		if writeError := os.WriteFile(broken, nil, 0o600); writeError != nil {
			t.Fatal(writeError)
		}
		if passError := reconciler.Reconcile(context.Background()); passError == nil {
			t.Error("a pass with a broken nerdctl did not fail")
		}
		assertOnlyTunnelAddress(t)
		if removeError := os.Remove(broken); removeError != nil {
			t.Fatal(removeError)
		}
		commandLog := wrapIP(t, "")
		if passError := reconciler.Reconcile(context.Background()); passError != nil {
			t.Fatal(passError)
		}
		if !exists(filepath.Join(nerdctl, "network")) || !strings.Contains(readLog(t, commandLog), "addr del") {
			t.Errorf("the network was not created after removing the address:\n%s", readLog(t, commandLog))
		}
		assertOnlyTunnelAddress(t)

		// The next agent finds the network and leaves the address it finds.
		restarted := NewVXLANReconciler(overlayNodeID, reconciler.factStore, "192.0.2.1", overlayClusterCIDR)
		if _, subnetError := restarted.AwaitSubnet(context.Background(), time.Millisecond); subnetError != nil {
			t.Fatal(subnetError)
		}
		withNerdctlAgent(t, restarted)
		before := readLog(t, commandLog)
		if passError := restarted.Reconcile(context.Background()); passError != nil {
			t.Fatal(passError)
		}
		if added := strings.TrimPrefix(readLog(t, commandLog), before); strings.Contains(added, "addr del") {
			t.Errorf("the address was removed although the network exists:\n%s", added)
		}
	})
}

// TestContainerNetworkHangDoesNotHoldThePass: a nerdctl that does not answer fails the pass (design D4).
func TestContainerNetworkHangDoesNotHoldThePass(t *testing.T) {
	inTunnelNetwork(t, func(t *testing.T, reconciler *VXLANReconciler) {
		nerdctl := fakeNerdctlNetwork(t)
		withNerdctlAgent(t, reconciler)
		if writeError := os.WriteFile(filepath.Join(nerdctl, "hang"), nil, 0o600); writeError != nil {
			t.Fatal(writeError)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		started := time.Now()
		passError := reconciler.Reconcile(ctx)
		if passError == nil || ctx.Err() != nil {
			t.Errorf("after %s: error = %v", strconv.FormatInt(int64(time.Since(started)/time.Second), 10)+" s", passError)
		}
		assertPeerRoute(t)
	})
}
