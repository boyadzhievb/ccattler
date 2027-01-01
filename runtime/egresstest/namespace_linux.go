// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package egresstest

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// privateNetworkVariable marks the run of a test that already has a network of its own.
const privateNetworkVariable = "CCA_TEST_PRIVATE_NETWORK"

// Roles of a run of the test binary that is not a test run.
const (
	serveVariable   = "CCA_TEST_EGRESS_SERVE"   // serve: tell each connection on this port its client address
	dialVariable    = "CCA_TEST_EGRESS_DIAL"    // dial the host and port and print the answer
	limitVariable   = "CCA_TEST_EGRESS_LIMIT"   // the time limit of that connection
	sendVariable    = "CCA_TEST_EGRESS_SEND"    // send datagrams to the group until the input closes
	receiveVariable = "CCA_TEST_EGRESS_RECEIVE" // print the source of one datagram of the group
)

const (
	// NoAnswer is what a connection without an answer gives.
	NoAnswer = "no answer"

	// servePort is the port of the servers of a Node.
	servePort = "80"

	// answerTimeout bounds one connection.
	answerTimeout = time.Second

	// EgressProbe uses what the tests of the egress rule need of a private network.
	EgressProbe = "ip link add probe0 type veth peer name probe1 && ip link add probe2 type bridge && " +
		"nft add table ip probe && iptables -t nat -N CCA_PROBE && nsenter --version && sysctl --version"
)

// InPrivateNetwork reports whether this run of the test already has a network of its own.
func InPrivateNetwork() bool { return os.Getenv(privateNetworkVariable) != "" }

// RunInPrivateNetwork runs the calling test again in an unprivileged network namespace with mounts of its own,
// which do not reach the machine (unshare makes them private), and returns true inside it. The probe is a shell
// command line that uses what the test needs there; where it fails, the test is skipped.
func RunInPrivateNetwork(t *testing.T, probe string) bool {
	t.Helper()
	if InPrivateNetwork() {
		return true
	}
	t.Setenv("PATH", os.Getenv("PATH")+":/usr/sbin:/sbin")
	t.Setenv("XTABLES_LOCKFILE", filepath.Join(t.TempDir(), "xtables.lock"))
	if output, probeError := exec.Command("unshare", "-rnm", "sh", "-c", probe).CombinedOutput(); probeError != nil { //nolint:gosec // the test's own probe
		t.Skipf("no unprivileged network namespace with the tools of this test: %v: %s", probeError, output)
	}
	// -test.run matches a subtest part by part.
	parts := strings.Split(t.Name(), "/")
	for index, part := range parts {
		parts[index] = "^" + regexp.QuoteMeta(part) + "$"
	}
	again := exec.Command("unshare", "-rnm", os.Args[0], "-test.run="+strings.Join(parts, "/"), "-test.v") //nolint:gosec // this test binary
	again.Env = helperEnvironment(privateNetworkVariable + "=1")
	output, runError := again.CombinedOutput()
	t.Logf("in the private network:\n%s", output)
	if runError != nil {
		t.Errorf("in the private network: %v", runError)
	}
	// By name: the parents of a skipped subtest report a pass of their own in that run.
	if strings.Contains(string(output), "--- SKIP: "+t.Name()+" ") {
		t.Skip("skipped inside the private network")
	}
	return false
}

// ServeRole serves as the process a test started this binary for, and returns when it is a test run.
func ServeRole() {
	switch {
	case os.Getenv(serveVariable) != "":
		serveClientAddress(os.Getenv(serveVariable))
	case os.Getenv(dialVariable) != "":
		limit, parseError := time.ParseDuration(os.Getenv(limitVariable))
		if parseError != nil {
			fmt.Println(parseError)
			os.Exit(1)
		}
		fmt.Print(Dial(os.Getenv(dialVariable), limit))
	case os.Getenv(sendVariable) != "":
		sendToGroup(os.Getenv(sendVariable))
	case os.Getenv(receiveVariable) != "":
		receiveFromGroup(os.Getenv(receiveVariable))
	default:
		return
	}
	os.Exit(0)
}

// serveClientAddress answers each connection with the address it came from, until its input closes.
func serveClientAddress(port string) {
	listener, listenError := net.Listen("tcp", ":"+port) //nolint:gosec // the test's own private network
	if listenError != nil {
		fmt.Println(listenError)
		os.Exit(1)
	}
	fmt.Println("listening")
	go exitWhenInputCloses()
	for {
		connection, acceptError := listener.Accept()
		if acceptError != nil {
			os.Exit(1)
		}
		client, _, _ := net.SplitHostPort(connection.RemoteAddr().String())
		_, _ = io.WriteString(connection, client)
		_ = connection.Close()
	}
}

// exitWhenInputCloses ends the process when the test closes its input.
func exitWhenInputCloses() {
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// Dial connects to the host and port within the limit and returns the client address the server saw, or
// NoAnswer.
func Dial(address string, limit time.Duration) string {
	connection, dialError := net.DialTimeout("tcp", address, limit) //nolint:gosec // test address
	if dialError != nil {
		return NoAnswer
	}
	defer func() { _ = connection.Close() }()
	_ = connection.SetDeadline(time.Now().Add(limit))
	answer, readError := io.ReadAll(connection)
	if readError != nil || len(answer) == 0 {
		return NoAnswer
	}
	return string(answer)
}

// helperEnvironment is the environment of a run of this binary as a helper. One built with -race waits a
// second before it exits, which would turn every connection into a second; the detection stays on.
func helperEnvironment(variables ...string) []string {
	environment := append(os.Environ(), variables...)
	return append(environment, "GORACE="+strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
}

// DialFrom is Dial from the network namespace of the process.
func DialFrom(t *testing.T, processID int, address string, limit time.Duration) string {
	t.Helper()
	client := exec.Command("nsenter", "-t", strconv.Itoa(processID), "-n", os.Args[0]) //nolint:gosec // this binary
	client.Env = helperEnvironment(dialVariable+"="+address, limitVariable+"="+limit.String())
	output, runError := client.Output()
	if runError != nil {
		t.Fatalf("connecting from the namespace to %s: %v", address, runError)
	}
	return string(output)
}

// start runs this test binary with the role in a new network namespace and returns it with its first line.
func start(t *testing.T, variable string, value string) (*exec.Cmd, *bufio.Reader) {
	t.Helper()
	process := exec.Command(os.Args[0]) //nolint:gosec // this test binary
	process.Env = helperEnvironment(variable + "=" + value)
	process.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNET}
	input, inputError := process.StdinPipe()
	output, outputError := process.StdoutPipe()
	if inputError != nil || outputError != nil {
		t.Fatal(inputError, outputError)
	}
	if startError := process.Start(); startError != nil {
		t.Fatal(startError)
	}
	t.Cleanup(func() {
		_ = input.Close()
		_ = process.Wait()
	})
	return process, bufio.NewReader(output)
}

// StartListening runs this test binary in a new network namespace with the variable set to the value, and
// returns its process ID once it has printed "listening". It ends with the test.
func StartListening(t *testing.T, variable string, value string) int {
	t.Helper()
	process, output := start(t, variable, value)
	if line, readError := output.ReadString('\n'); readError != nil || line != "listening\n" {
		t.Fatalf("%s=%s does not listen: %q %v", variable, value, line, readError)
	}
	return process.Process.Pid
}

// StartServer starts, in a network namespace of its own, a server that tells each connection on the port its
// client address, and returns its process ID.
func StartServer(t *testing.T, port string) int {
	t.Helper()
	return StartListening(t, serveVariable, port)
}

// Namespace starts a process in a network namespace of its own for a test and returns its process ID.
func Namespace(t *testing.T) int {
	t.Helper()
	return StartServer(t, servePort)
}

// Run runs a command line, split at spaces; a failure ends the test.
func Run(t *testing.T, commandLine string) string {
	t.Helper()
	return RunArguments(t, strings.Fields(commandLine)...)
}

// RunArguments runs a program with its arguments and returns its output; a failure ends the test.
func RunArguments(t *testing.T, arguments ...string) string {
	t.Helper()
	output, runError := exec.Command(arguments[0], arguments[1:]...).CombinedOutput() //nolint:gosec // test setup
	if runError != nil {
		t.Fatalf("%s: %v: %s", strings.Join(arguments, " "), runError, output)
	}
	return string(output)
}

// RunIn runs command lines in the network namespace of the process.
func RunIn(t *testing.T, processID int, commandLines ...string) {
	t.Helper()
	for _, commandLine := range commandLines {
		Run(t, "nsenter -t "+strconv.Itoa(processID)+" -n "+commandLine)
	}
}
