// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package egresstest

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The kernel's multicast routing options and sizes (linux/mroute.h).
const (
	multicastInit    = 200 // multicastInit is MRT_INIT.
	multicastAddVIF  = 202 // multicastAddVIF is MRT_ADD_VIF.
	multicastAddMFC  = 204 // multicastAddMFC is MRT_ADD_MFC.
	multicastUseIfID = 0x8 // multicastUseIfID is VIFF_USE_IFINDEX.
	maxVIFs          = 32  // maxVIFs is MAXVIFS.
	datagramTTL      = 8   // datagramTTL lets a datagram be forwarded.
)

const (
	group             = "239.1.2.3"            // group is the multicast group of the test.
	groupPort         = 5000                   // groupPort is its port.
	datagramPause     = 100 * time.Millisecond // datagramPause is between two datagrams.
	datagramWaitLimit = 5 * time.Second        // datagramWaitLimit bounds the wait for one.
	datagramSizeLimit = 64                     // datagramSizeLimit is more than any datagram of the test.
)

// interfaceVIF is struct vifctl with an interface index.
type interfaceVIF struct {
	index     uint16  // index is the number of the virtual interface.
	flags     uint8   // flags says that local holds an interface index.
	threshold uint8   // threshold is the least TTL that is forwarded.
	rateLimit uint32  // rateLimit is unused.
	local     int32   // local is the interface index.
	remote    [4]byte // remote is unused.
}

// forwardingEntry is struct mfcctl.
type forwardingEntry struct {
	origin         [4]byte       // origin is the sender.
	group          [4]byte       // group is the multicast group.
	parent         uint16        // parent is the virtual interface it arrives on.
	ttls           [maxVIFs]byte // ttls is non-zero for each virtual interface it leaves by.
	_              [2]byte       // padding
	packetCount    uint32        // packetCount is unused.
	byteCount      uint32        // byteCount is unused.
	wrongInterface uint32        // wrongInterface is unused.
	expire         int32         // expire is unused.
}

// setRawOption sets an IP option with the bytes of the value.
func setRawOption(socket int, option int, value unsafe.Pointer, size uintptr) error {
	return unix.SetsockoptString(socket, unix.IPPROTO_IP, option, string(unsafe.Slice((*byte)(value), size))) //nolint:gosec // G103: a kernel struct as option bytes
}

// routeGroup makes the node forward the group's datagrams of the sender from one interface to another, until
// the test ends.
func routeGroup(t *testing.T, sender string, from string, to string) {
	t.Helper()
	socket, socketError := unix.Socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_IGMP)
	if socketError != nil {
		t.Fatal(socketError)
	}
	t.Cleanup(func() { _ = unix.Close(socket) })
	if initError := unix.SetsockoptInt(socket, unix.IPPROTO_IP, multicastInit, 1); initError != nil {
		t.Skipf("the kernel has no multicast routing here: %v", initError)
	}
	for virtualIndex, name := range []string{from, to} {
		device, deviceError := net.InterfaceByName(name)
		if deviceError != nil {
			t.Fatal(deviceError)
		}
		virtual := interfaceVIF{index: uint16(virtualIndex), flags: multicastUseIfID, threshold: 1, local: int32(device.Index)}   //nolint:gosec // 0 or 1
		if addError := setRawOption(socket, multicastAddVIF, unsafe.Pointer(&virtual), unsafe.Sizeof(virtual)); addError != nil { //nolint:gosec // G103: a kernel struct
			t.Fatal(addError)
		}
	}
	entry := forwardingEntry{parent: 0}
	copy(entry.origin[:], net.ParseIP(sender).To4())
	copy(entry.group[:], net.ParseIP(group).To4())
	entry.ttls[1] = 1
	if addError := setRawOption(socket, multicastAddMFC, unsafe.Pointer(&entry), unsafe.Sizeof(entry)); addError != nil { //nolint:gosec // G103: a kernel struct
		t.Fatal(addError)
	}
}

// MulticastSource sends datagrams of the container to a group, lets the node forward them outside and returns
// the source the machine outside saw.
func (node *Node) MulticastSource(t *testing.T) string {
	t.Helper()
	Run(t, "ip link set cca0 type bridge mcast_snooping 0") // the bridge then hands every group up to the node
	routeGroup(t, Container, "cca0", "out0")
	// The receiver drops a datagram whose source it cannot answer; added after the unicast control.
	RunIn(t, node.OutsidePID, "ip route replace "+Subnet+" dev eth0")
	receiver := exec.Command("nsenter", "-t", strconv.Itoa(node.OutsidePID), "-n", os.Args[0]) //nolint:gosec // this binary
	receiver.Env = helperEnvironment(receiveVariable + "=" + Outside)
	output, outputError := receiver.StdoutPipe()
	if outputError != nil {
		t.Fatal(outputError)
	}
	if startError := receiver.Start(); startError != nil {
		t.Fatal(startError)
	}
	sender := node.ContainerProcess(Container, sendVariable, Container)
	input, inputError := sender.StdinPipe()
	if inputError != nil {
		t.Fatal(inputError)
	}
	if startError := sender.Start(); startError != nil {
		t.Fatal(startError)
	}
	defer func() {
		_ = input.Close()
		_ = sender.Wait()
	}()
	answer := make([]byte, datagramSizeLimit)
	length, _ := output.Read(answer)
	_ = receiver.Wait()
	return strings.TrimSpace(string(answer[:length]))
}

// sendToGroup sends datagrams from the address to the group until its input closes.
func sendToGroup(address string) {
	socket, listenError := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(address)})
	if listenError != nil {
		fmt.Println(listenError)
		os.Exit(1)
	}
	raw, rawError := socket.SyscallConn()
	if rawError != nil {
		os.Exit(1)
	}
	_ = raw.Control(func(descriptor uintptr) {
		interfaceAddress := [4]byte(net.ParseIP(address).To4())
		_ = unix.SetsockoptInet4Addr(int(descriptor), unix.IPPROTO_IP, unix.IP_MULTICAST_IF, interfaceAddress)
		_ = unix.SetsockoptInt(int(descriptor), unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, datagramTTL)
	})
	go exitWhenInputCloses()
	payload := binary.BigEndian.AppendUint32(nil, 1)
	for {
		_, _ = socket.WriteToUDP(payload, &net.UDPAddr{IP: net.ParseIP(group), Port: groupPort})
		time.Sleep(datagramPause)
	}
}

// receiveFromGroup joins the group on the interface with the address and prints the source of one datagram.
func receiveFromGroup(address string) {
	device, deviceError := net.InterfaceByName("eth0")
	if deviceError != nil {
		os.Exit(1)
	}
	socket, listenError := net.ListenMulticastUDP("udp4", device, &net.UDPAddr{IP: net.ParseIP(group), Port: groupPort})
	if listenError != nil {
		fmt.Println(listenError)
		os.Exit(1)
	}
	_ = socket.SetReadDeadline(time.Now().Add(datagramWaitLimit))
	_, sender, readError := socket.ReadFromUDP(make([]byte, datagramSizeLimit))
	if readError != nil {
		fmt.Println(NoAnswer + " at " + address)
		return
	}
	fmt.Println(sender.IP.String())
}
