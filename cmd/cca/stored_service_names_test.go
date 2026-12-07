// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/logging"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// seedLegacyServiceNameCollision writes what applying web and web/image left
// in a store before M230, in the given order: the later write wins the shared
// key desired/service/web/image.
func seedLegacyServiceNameCollision(t *testing.T, factStore store.StateStore, invalidServiceFirst bool) {
	t.Helper()
	webFacts := [][2]string{
		{types.KeyDesiredService("web"), ""}, {types.KeyDesiredServiceImage("web"), "nginx:1.28"},
	}
	invalidServiceFacts := [][2]string{
		{types.KeyDesiredService("web/image"), ""}, {types.KeyDesiredServiceImage("web/image"), "evil:1"},
	}
	writeOrder := append(slices.Clone(webFacts), invalidServiceFacts...)
	if invalidServiceFirst {
		writeOrder = append(slices.Clone(invalidServiceFacts), webFacts...)
	}
	for _, keyAndValue := range writeOrder {
		if _, putError := factStore.Put(context.Background(), keyAndValue[0], []byte(keyAndValue[1])); putError != nil {
			t.Fatal(putError)
		}
	}
}

// seedStoredServiceFacts writes the marker and image of each named service in
// the given order, as releases before M230 applied them: a later write wins a
// shared key.
func seedStoredServiceFacts(t *testing.T, factStore store.StateStore, serviceNamesInWriteOrder ...string) {
	t.Helper()
	for _, serviceName := range serviceNamesInWriteOrder {
		for factKey, factValue := range map[string]string{
			types.KeyDesiredService(serviceName): "", types.KeyDesiredServiceImage(serviceName): "nginx:1.28",
		} {
			if _, putError := factStore.Put(context.Background(), factKey, []byte(factValue)); putError != nil {
				t.Fatal(putError)
			}
		}
	}
}

// reportedLogLine is one JSON log line of the startup report.
type reportedLogLine struct {
	message     string          // message is the line's msg
	fieldValues map[string]bool // fieldValues holds every structured field value of the line
}

// logLineFieldValues returns the message and field values of every JSON log
// line, so a test can look for one line naming several values.
func logLineFieldValues(t *testing.T, logOutput []byte) []reportedLogLine {
	t.Helper()
	var reportedLines []reportedLogLine
	lineScanner := bufio.NewScanner(bytes.NewReader(logOutput))
	for lineScanner.Scan() {
		var logLine struct {
			Message string            `json:"msg"`    // the line's message
			Fields  map[string]string `json:"fields"` // structured key/value fields of the line
		}
		if decodeError := json.Unmarshal(lineScanner.Bytes(), &logLine); decodeError != nil {
			t.Fatalf("log line %q is not JSON: %v", lineScanner.Text(), decodeError)
		}
		lineValues := make(map[string]bool, len(logLine.Fields))
		for _, fieldValue := range logLine.Fields {
			lineValues[fieldValue] = true
		}
		reportedLines = append(reportedLines, reportedLogLine{message: logLine.Message, fieldValues: lineValues})
	}
	return reportedLines
}

// undeterminableOwnerText is what the report says about a shared key.
const undeterminableOwnerText = "cannot be determined"

// TestServerReportsStoredInvalidServiceNames: spec service-naming, "Startup
// report for a colliding name, either declaration order", "A shared key
// whose owner cannot be reconstructed" and "Startup report for a nested name
// that collides with nothing". The report returns, so the server keeps running.
func TestServerReportsStoredInvalidServiceNames(t *testing.T) {
	collidingKey := types.KeyDesiredServiceImage("web")
	for _, invalidServiceFirst := range []bool{false, true} {
		factStore := store.NewMemoryStore()
		seedLegacyServiceNameCollision(t, factStore, invalidServiceFirst)
		var logOutput bytes.Buffer
		reportStoredInvalidServiceNames(context.Background(), factStore, logging.New(&logOutput, logging.LevelInfo, logging.FormatJSON))
		_ = factStore.Close()
		reported := false
		for _, reportedLine := range logLineFieldValues(t, logOutput.Bytes()) {
			lineValues := reportedLine.fieldValues
			reported = reported || (lineValues["web/image"] && lineValues[collidingKey] && lineValues["web"])
		}
		if !reported {
			t.Errorf("web/image first=%v: no log line names web/image, %s and the damaged service web; log:\n%s",
				invalidServiceFirst, collidingKey, logOutput.String())
		}
	}
	sharedKey := types.KeyDesiredServiceImage("payments")
	for _, writeOrder := range [][]string{{"payments", "payments/image", "payments/checkout"}, {"payments/image", "payments", "payments/checkout"}} {
		factStore := store.NewMemoryStore()
		seedStoredServiceFacts(t, factStore, writeOrder...)
		var logOutput bytes.Buffer
		reportStoredInvalidServiceNames(context.Background(), factStore, logging.New(&logOutput, logging.LevelInfo, logging.FormatJSON))
		_ = factStore.Close()
		ambiguousReported, nestedReported := false, false
		for _, reportedLine := range logLineFieldValues(t, logOutput.Bytes()) {
			lineValues := reportedLine.fieldValues
			ambiguousReported = ambiguousReported || (lineValues["payments/image"] && lineValues[sharedKey] &&
				lineValues["payments"] && strings.Contains(reportedLine.message, undeterminableOwnerText))
			nestedReported = nestedReported || (lineValues["payments/checkout"] && !lineValues[sharedKey] &&
				!lineValues["payments"])
		}
		if !ambiguousReported {
			t.Errorf("write order %v: no log line names payments/image, %s, payments and says the owner %s; log:\n%s",
				writeOrder, sharedKey, undeterminableOwnerText, logOutput.String())
		}
		if !nestedReported {
			t.Errorf("write order %v: no log line names payments/checkout as no longer valid without a shared key; log:\n%s",
				writeOrder, logOutput.String())
		}
	}
}
