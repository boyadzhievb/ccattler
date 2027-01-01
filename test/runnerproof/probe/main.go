// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Command probe is the workload of M385's runner proof: it says who it is and calls what it is told to call.
package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

// callTimeout limits one call that the container makes.
const callTimeout = 2 * time.Second

// answerIdentity answers with the host name of the container.
func answerIdentity(writer http.ResponseWriter, _ *http.Request) {
	hostName, _ := os.Hostname()
	_, _ = fmt.Fprintf(writer, "I am %s\n", hostName)
}

// answerInterfaces lists the interfaces as the container sees them.
func answerInterfaces(writer http.ResponseWriter, _ *http.Request) {
	interfaces, listError := net.Interfaces()
	if listError != nil {
		http.Error(writer, listError.Error(), http.StatusInternalServerError)
		return
	}
	for _, networkInterface := range interfaces {
		addresses, _ := networkInterface.Addrs()
		_, _ = fmt.Fprintf(writer, "%s %s %v\n", networkInterface.Name, networkInterface.Flags, addresses)
	}
}

// answerCall calls the address in the query from inside the container and returns what it got.
func answerCall(writer http.ResponseWriter, request *http.Request) {
	client := http.Client{Timeout: callTimeout, Transport: &http.Transport{DisableKeepAlives: true}}
	response, callError := client.Get("http://" + request.URL.Query().Get("to") + "/") //nolint:gosec // the proof's own address
	if callError != nil {
		_, _ = fmt.Fprintf(writer, "no answer: %v\n", callError)
		return
	}
	defer func() { _ = response.Body.Close() }()
	_, _ = io.Copy(writer, response.Body)
}

// main serves the three questions.
func main() {
	http.HandleFunc("/", answerIdentity)
	http.HandleFunc("/interfaces", answerInterfaces)
	http.HandleFunc("/call", answerCall)
	server := http.Server{Addr: ":8181", ReadHeaderTimeout: callTimeout}
	fmt.Println(server.ListenAndServe())
}
