// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"slices"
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

// logLineFieldValues returns the field values of every JSON log line, one
// set per line, so a test can look for one line naming several values.
func logLineFieldValues(t *testing.T, logOutput []byte) []map[string]bool {
	t.Helper()
	var lineValueSets []map[string]bool
	lineScanner := bufio.NewScanner(bytes.NewReader(logOutput))
	for lineScanner.Scan() {
		var logLine struct {
			Fields map[string]string `json:"fields"` // structured key/value fields of the line
		}
		if decodeError := json.Unmarshal(lineScanner.Bytes(), &logLine); decodeError != nil {
			t.Fatalf("log line %q is not JSON: %v", lineScanner.Text(), decodeError)
		}
		lineValues := make(map[string]bool, len(logLine.Fields))
		for _, fieldValue := range logLine.Fields {
			lineValues[fieldValue] = true
		}
		lineValueSets = append(lineValueSets, lineValues)
	}
	return lineValueSets
}

// TestServerReportsStoredInvalidServiceNames: spec service-naming, "Startup
// report, either declaration order". One log line must name the invalid
// service web/image, the colliding key and the possibly damaged service web;
// the report returns, so the server keeps running.
func TestServerReportsStoredInvalidServiceNames(t *testing.T) {
	collidingKey := types.KeyDesiredServiceImage("web")
	for _, invalidServiceFirst := range []bool{false, true} {
		factStore := store.NewMemoryStore()
		seedLegacyServiceNameCollision(t, factStore, invalidServiceFirst)
		var logOutput bytes.Buffer
		reportStoredInvalidServiceNames(context.Background(), factStore, logging.New(&logOutput, logging.LevelInfo, logging.FormatJSON))
		_ = factStore.Close()
		reported := false
		for _, lineValues := range logLineFieldValues(t, logOutput.Bytes()) {
			reported = reported || (lineValues["web/image"] && lineValues[collidingKey] && lineValues["web"])
		}
		if !reported {
			t.Errorf("web/image first=%v: no log line names web/image, %s and the damaged service web; log:\n%s",
				invalidServiceFirst, collidingKey, logOutput.String())
		}
	}
}
