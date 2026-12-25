// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package runtime

import (
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/pkg/cio"
	gocni "github.com/containerd/go-cni"
)

// The network every fake machine and its runtimes use.
const (
	fakeNetworkName = "cca-net"       // fakeNetworkName is CCattler's network.
	fakeSubnet      = "10.100.1.0/24" // fakeSubnet is the node's subnet.
)

// The ways the fake plugin's delete can answer wrongly, per instance ID.
const (
	pluginKeepsReservation = "keeps-reservation" // success, the reservation stays
	pluginErrorsAfter      = "errors-after"      // an error, everything released
	pluginHangs            = "hangs"             // never returns
	pluginFails            = "fails"             // an error, nothing released
	pluginStopsHalfway     = "stops-halfway"     // releases the reservation and the stored attachment, then fails
)

// fakeMachine is a machine whose namespaces, reservations, attachments and NAT rules behave as with the real
// bridge and host-local plugins 1.9.1; reservations and attachments are real files in a directory of its own.
type fakeMachine struct {
	gocni.CNI // CNI panics for what a runtime does not call.

	t         testing.TB
	root      string          // root holds the machine's directories.
	store     *fakeContainerd // store is the machine's containerd.
	mutex     sync.Mutex
	rules     [][]string        // rules are the nat rules, as iptables arguments.
	chains    map[string]bool   // chains are the nat table's own chains.
	addresses map[string]string // addresses maps a namespace path to the address on its interface.
	processes map[string]bool   // processes marks namespaces with a process of no container.
	plugin    map[string]string // plugin is how delete misbehaves, by instance ID.
	dies      string            // dies names the step at which the agent process is killed once.
	refuses   map[string]bool   // refuses names the start steps that fail.
	procError error             // procError makes the list of processes unreadable.
	natError  error             // natError makes iptables fail.
	clock     time.Time         // clock is the time the runtimes see.
	log       []string          // log records the plugin's calls and rule changes.
	onStep    func(step string) // onStep runs at every step of a start and a release.
	next      int               // next numbers the addresses.
}

// newFakeMachine returns an empty machine.
func newFakeMachine(t testing.TB) *fakeMachine {
	t.Helper()
	fake, _ := newFakeContainerd()
	machine := &fakeMachine{t: t, root: t.TempDir(), store: fake, chains: map[string]bool{}, addresses: map[string]string{},
		processes: map[string]bool{}, plugin: map[string]string{}, refuses: map[string]bool{}, next: 1,
		clock: time.Unix(1_800_000_000, 0)}
	for _, directory := range []string{"netns", "networks/" + fakeNetworkName, "results", "logs"} {
		if makeError := os.MkdirAll(filepath.Join(machine.root, directory), 0o700); makeError != nil {
			t.Fatal(makeError)
		}
	}
	return machine
}

// newRuntime returns the runtime of a new agent process on the machine.
func (machine *fakeMachine) newRuntime() *ContainerdRuntime {
	return &ContainerdRuntime{containerStore: machine.store, creator: machine, cniNetwork: machine,
		host: machine.host(), networkName: fakeNetworkName, networkCIDR: fakeSubnet,
		killWaitTimeout: 20 * time.Millisecond, callTimeout: time.Second, releaseTimeout: 500 * time.Millisecond, releaseBudget: 500 * time.Millisecond,
		logDirectory:      filepath.Join(machine.root, "logs"),
		trackedContainers: map[string]string{}, instanceHostPorts: map[string]map[int]int{},
		containerAddresses: map[string]string{}}
}

// host returns the machine as a runtime sees it.
func (machine *fakeMachine) host() networkHost {
	return networkHost{
		recordDirectory:      filepath.Join(machine.root, "records"),
		lockDirectory:        filepath.Join(machine.root, "lock"),
		reservationDirectory: filepath.Join(machine.root, "networks"),
		attachmentDirectory:  filepath.Join(machine.root, "results"),
		namespaceDirectory:   filepath.Join(machine.root, "netns"),
		createNamespace:      machine.createNamespace,
		removeNamespace:      machine.removeNamespace,
		namespaceHasProcess:  machine.namespaceHasProcess,
		runNAT:               machine.runNAT,
		now:                  machine.now,
	}
}

// now returns the machine's time.
func (machine *fakeMachine) now() time.Time {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	return machine.clock
}

// advance moves the machine's time forward.
func (machine *fakeMachine) advance(duration time.Duration) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.clock = machine.clock.Add(duration)
}

// step runs the hook of a step and kills the agent process there when it is to die.
func (machine *fakeMachine) step(name string) {
	machine.mutex.Lock()
	hook, dies := machine.onStep, machine.dies == name
	if dies {
		machine.dies = ""
	}
	machine.mutex.Unlock()
	if hook != nil {
		hook(name)
	}
	if dies {
		panic(agentKilled)
	}
}

// agentKilled is the panic that stands for the death of the agent process.
const agentKilled = "the agent process is killed"

// refused returns the error of a step that is to fail.
func (machine *fakeMachine) refused(step string) error {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	if machine.refuses[step] {
		return fmt.Errorf("%s refused", step)
	}
	return nil
}

// namespace returns the path of the instance's namespace.
func (machine *fakeMachine) namespace(instanceID string) string {
	return filepath.Join(machine.root, "netns", "cca-"+instanceID)
}

// createNamespace creates the namespace file; a mounted one cannot be created again.
func (machine *fakeMachine) createNamespace(path string) error {
	machine.step("namespace")
	if refusal := machine.refused("namespace"); refusal != nil {
		return refusal
	}
	if _, statError := os.Stat(path); statError == nil {
		return fmt.Errorf("create netns file: open %s: operation not permitted", path)
	}
	return os.WriteFile(path, nil, 0o600)
}

// removeNamespace removes the namespace file and with it the interface.
func (machine *fakeMachine) removeNamespace(path string) error {
	machine.step("remove-namespace")
	machine.mutex.Lock()
	delete(machine.addresses, path)
	machine.mutex.Unlock()
	if removeError := os.Remove(path); removeError != nil && !errors.Is(removeError, fs.ErrNotExist) {
		return removeError
	}
	return nil
}

// namespaceHasProcess reports a process of a running container, or one of none.
func (machine *fakeMachine) namespaceHasProcess(path string) (bool, error) {
	machine.mutex.Lock()
	procError, stray := machine.procError, machine.processes[path]
	machine.mutex.Unlock()
	if procError != nil {
		return false, procError
	}
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	for _, container := range machine.store.containers {
		if container.netnsPath == path && container.task != nil && container.task.status == containerd.Running {
			return true, nil
		}
	}
	return stray, nil
}

// Setup is the plugins' ADD: it reserves an address, adds the masquerade rule and stores the attachment.
func (machine *fakeMachine) Setup(_ context.Context, instanceID string, path string, _ ...gocni.NamespaceOpts) (*gocni.Result, error) {
	machine.step("setup")
	if _, statError := os.Stat(path); statError != nil {
		return nil, fmt.Errorf("plugin type=\"bridge\" failed (add): %w", statError)
	}
	if len(machine.reservations(instanceID)) > 0 {
		return nil, fmt.Errorf("duplicate allocation is not allowed: %s", instanceID)
	}
	address := machine.reserve(fakeNetworkName, instanceID+"\r\neth0")
	machine.addRule(address, instanceID)
	machine.mutex.Lock()
	machine.addresses[path] = address
	machine.log = append(machine.log, "add "+instanceID)
	machine.mutex.Unlock()
	if refusal := machine.refused("setup"); refusal != nil {
		return nil, refusal
	}
	machine.writeAttachment(fakeNetworkName, instanceID, path, address)
	return &gocni.Result{}, nil
}

// reserve writes a reservation file of the next free address with the content.
func (machine *fakeMachine) reserve(network string, content string) string {
	machine.mutex.Lock()
	machine.next++
	address := fmt.Sprintf("10.100.1.%d", machine.next)
	machine.mutex.Unlock()
	directory := filepath.Join(machine.root, "networks", network)
	_ = os.MkdirAll(directory, 0o700)
	_ = os.WriteFile(filepath.Join(directory, "last_reserved_ip.0"), []byte(address), 0o600)
	if writeError := os.WriteFile(filepath.Join(directory, address), []byte(content), 0o600); writeError != nil {
		machine.t.Error(writeError)
	}
	return address
}

// writeAttachment stores the attachment as the CNI library does.
func (machine *fakeMachine) writeAttachment(network string, instanceID string, path string, address string) {
	content, _ := json.Marshal(map[string]any{"kind": "cniCacheV1", "containerId": instanceID, "ifName": "eth0",
		"networkName": network, "netns": path, "result": map[string]any{"ips": []any{map[string]any{"address": address + "/24"}}}})
	if writeError := os.WriteFile(machine.attachment(network, instanceID), content, 0o600); writeError != nil {
		machine.t.Error(writeError)
	}
}

// attachment is the file of an ID's stored attachment.
func (machine *fakeMachine) attachment(network string, instanceID string) string {
	return filepath.Join(machine.root, "results", network+"-"+instanceID+"-eth0")
}

// chainOf is the fake's copy of the plugin's chain name.
func chainOf(instanceID string) string {
	digest := sha512.Sum512([]byte(fakeNetworkName + instanceID))
	return fmt.Sprintf("CNI-%x", digest)[:28]
}

// addRule adds the masquerade rule of an address and its chain.
func (machine *fakeMachine) addRule(address string, instanceID string) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	chain := chainOf(instanceID)
	machine.chains[chain] = true
	machine.rules = append(machine.rules,
		[]string{chain, "-d", "10.100.1.0/24", "-j", "ACCEPT"},
		[]string{"POSTROUTING", "-s", address + "/32", "-m", "comment", "--comment",
			fmt.Sprintf("name: %q id: %q", fakeNetworkName, instanceID), "-j", chain})
}

// Remove is the plugins' DEL, with the answers of the real ones: it releases by ID, removes rules only for
// the interface it finds, and can fail after having released.
func (machine *fakeMachine) Remove(ctx context.Context, instanceID string, path string, _ ...gocni.NamespaceOpts) error {
	machine.step("delete")
	machine.mutex.Lock()
	mode := machine.plugin[instanceID]
	address := machine.addresses[path]
	machine.log = append(machine.log, "del "+instanceID)
	machine.mutex.Unlock()
	switch mode {
	case pluginHangs:
		<-ctx.Done()
		return ctx.Err()
	case pluginFails:
		return errors.New("plugin type=\"bridge\" failed (delete): exit status 1")
	}
	if mode != pluginKeepsReservation {
		for _, reserved := range machine.reservations(instanceID) {
			_ = os.Remove(filepath.Join(machine.root, "networks", fakeNetworkName, reserved))
		}
	}
	if mode == pluginStopsHalfway {
		_ = os.Remove(machine.attachment(fakeNetworkName, instanceID))
		return errors.New("plugin type=\"bridge\" failed (delete): killed")
	}
	if address != "" && !machine.removeRules(address, instanceID, path) {
		return errors.New("running [/usr/sbin/iptables -t nat -X]: CHAIN_DEL failed (Device or resource busy)")
	}
	if mode == pluginErrorsAfter {
		return errors.New("plugin type=\"bridge\" failed (delete): exit status 1")
	}
	_ = os.Remove(machine.attachment(fakeNetworkName, instanceID))
	return nil
}

// removeRules removes the rule of the interface's address and the chain; false when another rule still uses it.
func (machine *fakeMachine) removeRules(address string, instanceID string, path string) bool {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	delete(machine.addresses, path)
	chain := chainOf(instanceID)
	machine.rules = slices.DeleteFunc(machine.rules, func(rule []string) bool {
		return rule[0] == "POSTROUTING" && rule[2] == address+"/32"
	})
	if slices.ContainsFunc(machine.rules, func(rule []string) bool { return rule[len(rule)-1] == chain }) {
		return false
	}
	machine.rules = slices.DeleteFunc(machine.rules, func(rule []string) bool { return rule[0] == chain })
	delete(machine.chains, chain)
	return true
}

// quoteRuleArgument renders an argument as "iptables -S" does.
func quoteRuleArgument(argument string) string {
	if !strings.ContainsAny(argument, " \"") {
		return argument
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(argument) + `"`
}

// runNAT answers the iptables commands a release and the plugins use.
func (machine *fakeMachine) runNAT(_ context.Context, args ...string) (string, error) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	if machine.natError != nil {
		return "", machine.natError
	}
	switch args[0] {
	case "-S":
		output := "-P PREROUTING ACCEPT\n-P POSTROUTING ACCEPT\n"
		for _, chain := range slices.Sorted(maps.Keys(machine.chains)) {
			output += "-N " + chain + "\n"
		}
		for _, rule := range machine.rules {
			quoted := make([]string, len(rule))
			for index, argument := range rule {
				quoted[index] = quoteRuleArgument(argument)
			}
			output += "-A " + strings.Join(quoted, " ") + "\n"
		}
		return output, nil
	case "-D":
		found := slices.IndexFunc(machine.rules, func(rule []string) bool { return slices.Equal(rule, args[1:]) })
		if found < 0 {
			return "", errors.New("iptables: Bad rule (does a matching rule exist in that chain?)")
		}
		machine.rules = slices.Delete(machine.rules, found, found+1)
	case "-F":
		if !machine.chains[args[1]] {
			return "", errors.New("iptables: No chain/target/match by that name")
		}
		machine.rules = slices.DeleteFunc(machine.rules, func(rule []string) bool { return rule[0] == args[1] })
	case "-X":
		if !machine.chains[args[1]] || slices.ContainsFunc(machine.rules, func(rule []string) bool {
			return rule[0] == args[1] || rule[len(rule)-1] == args[1]
		}) {
			return "", errors.New("iptables: CHAIN_DEL failed (Device or resource busy)")
		}
		delete(machine.chains, args[1])
	default:
		return "", fmt.Errorf("unexpected iptables arguments %v", args)
	}
	machine.log = append(machine.log, "nat "+strings.Join(args, " "))
	return "", nil
}

// reservations returns the addresses of CCattler's network that the ID holds.
func (machine *fakeMachine) reservations(instanceID string) []string {
	directory := filepath.Join(machine.root, "networks", fakeNetworkName)
	entries, _ := os.ReadDir(directory)
	var held []string
	for _, entry := range entries {
		content, _ := os.ReadFile(filepath.Join(directory, entry.Name())) // #nosec G304 — the test's own directory
		if strings.TrimSpace(string(content)) == instanceID || strings.TrimSpace(string(content)) == instanceID+"\r\neth0" {
			held = append(held, entry.Name())
		}
	}
	return held
}

// rulesOf counts the POSTROUTING rules and chains of the ID.
func (machine *fakeMachine) rulesOf(instanceID string) int {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	count := 0
	for _, rule := range machine.rules {
		if rule[0] == "POSTROUTING" && rule[len(rule)-1] == chainOf(instanceID) {
			count++
		}
	}
	if machine.chains[chainOf(instanceID)] {
		count++
	}
	return count
}

// holds lists everything the machine has of the ID: namespace, reservations, rules, record, attachment.
func (machine *fakeMachine) holds(instanceID string) []string {
	var held []string
	if _, statError := os.Stat(machine.namespace(instanceID)); statError == nil {
		held = append(held, "namespace")
	}
	if len(machine.reservations(instanceID)) > 0 {
		held = append(held, "reservation")
	}
	if machine.rulesOf(instanceID) > 0 {
		held = append(held, "rules")
	}
	if _, statError := os.Stat(filepath.Join(machine.root, "records", instanceID+".json")); statError == nil {
		held = append(held, "record")
	}
	if _, statError := os.Stat(machine.attachment(fakeNetworkName, instanceID)); statError == nil {
		held = append(held, "attachment")
	}
	return held
}

// running is everything a running container of CCattler has.
var runningHoldings = []string{"namespace", "reservation", "rules", "record", "attachment"}

// leftover puts on the machine what an earlier version's agent left of a container that is gone: no record.
func (machine *fakeMachine) leftover(instanceID string) {
	path := machine.namespace(instanceID)
	if writeError := os.WriteFile(path, nil, 0o600); writeError != nil {
		machine.t.Fatal(writeError)
	}
	if _, setupError := machine.Setup(context.Background(), instanceID, path); setupError != nil {
		machine.t.Fatal(setupError)
	}
}

// powerOff is a hard power loss: namespaces, interfaces, rules and processes are gone, the disk stays.
func (machine *fakeMachine) powerOff() {
	entries, _ := os.ReadDir(filepath.Join(machine.root, "netns"))
	for _, entry := range entries {
		_ = os.Remove(filepath.Join(machine.root, "netns", entry.Name()))
	}
	machine.mutex.Lock()
	machine.rules, machine.chains, machine.addresses = nil, map[string]bool{}, map[string]string{}
	machine.mutex.Unlock()
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	for _, container := range machine.store.containers {
		container.task = nil
	}
}

// exit ends the process of the instance's container.
func (machine *fakeMachine) exit(instanceID string) {
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	for _, container := range machine.store.containers {
		if container.instanceID == instanceID && container.task != nil {
			container.task.status = containerd.Stopped
		}
	}
}

// findImage finds every image.
func (machine *fakeMachine) findImage(context.Context, string) (containerd.Image, error) {
	return nil, nil
}

// createContainer adds the instance's container to the fake containerd.
func (machine *fakeMachine) createContainer(_ context.Context, spec Spec, _ containerd.Image, netnsPath string,
	_ string) (containerd.Container, error) {
	machine.step("container")
	if refusal := machine.refused("container"); refusal != nil {
		return nil, refusal
	}
	name := buildContainerName(spec.ServiceName, spec.ID)
	machine.store.mutex.Lock()
	defer machine.store.mutex.Unlock()
	if machine.store.containers[name] != nil {
		return nil, fmt.Errorf("container %q: already exists", name)
	}
	container := &fakeContainer{owner: machine.store, name: name, instanceID: spec.ID, hostPaths: sortedHostPaths(spec.VolumeMounts),
		labels:    map[string]string{containerLabelInstanceID: spec.ID, containerLabelServiceName: spec.ServiceName},
		namespace: containerdNamespace, netnsPath: netnsPath, machine: machine}
	machine.store.containers[name] = container
	return container, nil
}

// NewTask creates the container's process, not yet started.
func (container *fakeContainer) NewTask(context.Context, cio.Creator, ...containerd.NewTaskOpts) (containerd.Task, error) {
	if machine := container.machine; machine != nil {
		machine.step("task")
		if refusal := machine.refused("task"); refusal != nil {
			return nil, refusal
		}
	}
	container.task = &fakeTask{container: container, status: containerd.Created, exit: make(chan containerd.ExitStatus, 1)}
	return container.task, nil
}

// Start starts the process.
func (task *fakeTask) Start(context.Context) error {
	machine := task.container.machine
	if refusal := machine.refused("task-start"); refusal != nil {
		return refusal
	}
	task.container.owner.mutex.Lock()
	task.status = containerd.Running
	task.container.owner.mutex.Unlock()
	machine.step("task-start")
	return nil
}
