// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_wire_fake_test.go is the fake machine's hardware addresses and neighbour table: the node reaches a
// namespace only when its entry for the address names the MAC that is there, as measured for M367.
package runtime

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"time"

	gocni "github.com/containerd/go-cni"
)

// The MACs of the fake result's host interfaces, which are not the container's.
const (
	fakeBridgeMAC = "02:00:00:00:00:01" // fakeBridgeMAC is the bridge's.
	fakeVethMAC   = "02:00:00:00:00:02" // fakeVethMAC is the host end of the pair.
)

// fakeReachabilityTimeout is the time the fake machine's runtimes give a container to answer.
const fakeReachabilityTimeout = 250 * time.Millisecond

// fakeWire is what is between the node and the namespaces; the machine's mutex guards it.
type fakeWire struct {
	hardware   map[string]string // hardware maps a namespace path to the MAC of its interface.
	neighbours map[string]string // neighbours maps an address to the MAC the node has for it.
	requested  []string          // requested lists the MAC each ADD asked for, "" for none.
	ignoresMAC bool              // ignoresMAC makes the plugin give its own MAC.
	dialError  error             // dialError is what a connect gets in place of the namespace's answer.
	dials      []string          // dials lists the addresses connected to.
	onDial     func()            // onDial runs before a connect is answered.
	made       int               // made numbers the MACs.
}

// newFakeWire returns a wire with nothing on it.
func newFakeWire() fakeWire {
	return fakeWire{hardware: map[string]string{}, neighbours: map[string]string{}}
}

// plug gives the namespace's interface the requested MAC, or a new one. The caller holds the machine's mutex.
func (machine *fakeMachine) plug(path string, requested string) string {
	machine.requested = append(machine.requested, requested)
	hardwareAddress := requested
	if hardwareAddress == "" || machine.ignoresMAC {
		machine.made++
		hardwareAddress = fmt.Sprintf("02:00:00:00:01:%02x", machine.made)
	}
	machine.hardware[path] = hardwareAddress
	return hardwareAddress
}

// fakeResult is a plugin result as the bridge plugin's: the bridge and the host end too, each with a MAC.
func fakeResult(path string, address string, hardwareAddress string) *gocni.Result {
	return &gocni.Result{Interfaces: map[string]*gocni.Config{
		"cca0":     {Mac: fakeBridgeMAC},
		"veth1234": {Mac: fakeVethMAC},
		"eth0":     {Mac: hardwareAddress, Sandbox: path, IPConfigs: []*gocni.IPConfig{{IP: net.ParseIP(address)}}},
	}}
}

// dialContainer connects to the address: refused by the namespace's kernel when the node's entry leads there,
// else nothing answers until the attempt's time is over.
func (machine *fakeMachine) dialContainer(ctx context.Context, address string) error {
	machine.step("dial")
	machine.mutex.Lock()
	machine.dials = append(machine.dials, address)
	hook := machine.onDial
	machine.mutex.Unlock()
	if hook != nil {
		hook()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	if machine.dialError != nil {
		return machine.dialError
	}
	for path, there := range machine.addresses {
		if there != address {
			continue
		}
		if entry := machine.neighbours[address]; entry != "" && entry != machine.hardware[path] {
			break
		}
		machine.neighbours[address] = machine.hardware[path]
		return &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	}
	return &net.OpError{Op: "dial", Err: context.DeadlineExceeded}
}

// deleteNeighbour forgets the node's entry of the address.
func (machine *fakeMachine) deleteNeighbour(_ context.Context, address string) error {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	delete(machine.neighbours, address)
	machine.log = append(machine.log, "neighbour-del "+address)
	return nil
}

// setDialError makes every connect get the error, nil lets the namespaces answer again.
func (machine *fakeMachine) setDialError(dialError error) {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	machine.dialError = dialError
}

// hardwareOf is the MAC of the instance's interface.
func (machine *fakeMachine) hardwareOf(instanceID string) string {
	machine.mutex.Lock()
	defer machine.mutex.Unlock()
	return machine.hardware[machine.namespace(instanceID)]
}
