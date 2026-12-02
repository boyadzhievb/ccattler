// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package lang

import (
	"reflect"
	"slices"
	"testing"
)

// TestServiceInstanceCountsFromFacts takes the largest of instances, scale
// min and scale max per service, and ignores keys that only look like counts.
func TestServiceInstanceCountsFromFacts(t *testing.T) {
	file, parseError := Parse(`
service web {
  image nginx:1.28
  instances 3
}
service api {
  image api:1
  instances 2
  scale {
    horizontal {
      min 4
      max 700
      target cpu = 60%
    }
  }
}
`)
	if parseError != nil {
		t.Fatal(parseError)
	}
	facts, compileError := Compile(file)
	if compileError != nil {
		t.Fatal(compileError)
	}
	facts = append(facts, Fact{Key: "desired/service/web/config/instances", Value: "9999"})

	wantCounts := []ServiceInstanceCount{{ServiceName: "api", InstanceCount: 700}, {ServiceName: "web", InstanceCount: 3}}
	if gotCounts := ServiceInstanceCountsFromFacts(facts); !reflect.DeepEqual(gotCounts, wantCounts) {
		t.Errorf("counts %+v, want %+v", gotCounts, wantCounts)
	}
}

// TestServiceInstanceCountsSeeShadowedCounts: M217 security audit. A service
// named big/instances compiled its marker to the same key as big's instance
// count; the check must still see 5000 for big, whichever fact comes last.
// Since M230 the name is refused at compile, so the facts it compiled to
// before are built here, in both orders, and the count check still runs.
func TestServiceInstanceCountsSeeShadowedCounts(t *testing.T) {
	bigFacts := compileShadowTestService(t, "service big {\n  image x:1\n  instances 5000\n}\n")
	if _, compileError := Compile(&File{Services: []ServiceDecl{{Name: "big/instances", Image: "y:1", Instances: 1}}}); compileError == nil {
		t.Error("big/instances compiled; the M230 name rule must refuse it")
	}
	shadowFacts := []Fact{ // what big/instances compiled to before M230
		{Key: "desired/service/big/instances", Value: ""},
		{Key: "desired/service/big/instances/image", Value: "y:1"},
		{Key: "desired/service/big/instances/instances", Value: "1"},
	}
	for _, facts := range [][]Fact{append(slices.Clone(bigFacts), shadowFacts...), append(slices.Clone(shadowFacts), bigFacts...)} {
		largestCount := 0
		for _, serviceCount := range ServiceInstanceCountsFromFacts(facts) {
			if serviceCount.ServiceName == "big" {
				largestCount = serviceCount.InstanceCount
			}
		}
		if largestCount != 5000 {
			t.Errorf("big counted as %d, want 5000 (counts %+v)", largestCount, ServiceInstanceCountsFromFacts(facts))
		}
	}
}

// compileShadowTestService parses and compiles one configuration or fails the test.
func compileShadowTestService(t *testing.T, configuration string) []Fact {
	t.Helper()
	file, parseError := Parse(configuration)
	if parseError != nil {
		t.Fatal(parseError)
	}
	facts, compileError := Compile(file)
	if compileError != nil {
		t.Fatal(compileError)
	}
	return facts
}
