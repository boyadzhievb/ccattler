// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/boyadzhievb/ccattler/lang"
	"github.com/boyadzhievb/ccattler/store"
	"github.com/boyadzhievb/ccattler/types"
)

// selectDeployChecksScriptPath is the script whose DEFAULT_WORKLOADS names the
// workloads a full Deploy Testbed run deploys, relative to the project root.
const selectDeployChecksScriptPath = "test/e2e/select_deploy_checks.sh"

// deployNodeCapacityMillicores is the CPU each deploy VM advertises to the scheduler (2 vCPU).
const deployNodeCapacityMillicores = 2000

// deployNodeMemoryMiB is the memory each deploy VM advertises to the scheduler.
const deployNodeMemoryMiB = 3142

// controlPlanePlatformReserveMillicores is the CPU kept free on the control-plane
// node for the platform (etcd, API server, controllers, agent). Measured on the
// deploy VMs on 2026-12-20 (about 590m): a testbed budgeting assumption, not a
// guarantee about CCattler's platform CPU use. Never lowered to make a test pass.
const controlPlanePlatformReserveMillicores = 600

// workerPlatformReserveMillicores is the CPU kept free on each worker for the
// agent and the container runtime. Measured on the deploy VMs on 2026-12-20
// (about 180m): a testbed budgeting assumption, not a guarantee about CCattler's
// platform CPU use. Never lowered to make a test pass.
const workerPlatformReserveMillicores = 200

// maximumPlacementRounds bounds the loop that runs the scheduler until nothing more is placed.
const maximumPlacementRounds = 20

// defaultWorkloadsPattern extracts the default workload list from the selection script.
var defaultWorkloadsPattern = regexp.MustCompile(`(?m)^DEFAULT_WORKLOADS="([a-z0-9,-]+)"`)

// nodeCPUBudget is one deploy node's CPU capacity and platform reserve.
type nodeCPUBudget struct {
	nodeName        string // nodeName is the node's identity in the deploy cluster
	capacity        int64  // capacity is the CPU the node advertises, in millicores
	platformReserve int64  // platformReserve is the CPU kept free for the platform, in millicores
	workloadBudget  int64  // workloadBudget is capacity minus platformReserve, in millicores
}

// placedWorkload is one scheduled instance and its CPU request.
type placedWorkload struct {
	instanceID    string // instanceID is the instance's identity
	serviceName   string // serviceName is the service the instance belongs to
	nodeName      string // nodeName is the node the scheduler placed it on
	cpuMillicores int64  // cpuMillicores is the service's CPU request
	memoryMiB     int64  // memoryMiB is the service's memory request, in MiB
}

// unplacedInstance is one instance the scheduler left without a node, with its requests.
type unplacedInstance struct {
	instanceID    string // instanceID is the instance's identity
	cpuMillicores int64  // cpuMillicores is the service's CPU request
	memoryMiB     int64  // memoryMiB is the service's memory request, in MiB
}

// deployNodeBudgets returns the three deploy nodes in fixed order with their budgets.
func deployNodeBudgets() []nodeCPUBudget {
	nodeReserves := []struct {
		nodeName string
		reserve  int64
	}{
		{"cca-deploy-ctrl", controlPlanePlatformReserveMillicores},
		{"cca-deploy-worker-1", workerPlatformReserveMillicores},
		{"cca-deploy-worker-2", workerPlatformReserveMillicores},
	}
	budgets := make([]nodeCPUBudget, 0, len(nodeReserves))
	for _, nodeReserve := range nodeReserves {
		budgets = append(budgets, nodeCPUBudget{
			nodeName:        nodeReserve.nodeName,
			capacity:        deployNodeCapacityMillicores,
			platformReserve: nodeReserve.reserve,
			workloadBudget:  deployNodeCapacityMillicores - nodeReserve.reserve,
		})
	}
	return budgets
}

// nodeCPUBudgetViolations returns one message per node whose workload requests
// plus platform reserve exceed its capacity, then one for the cluster-wide total
// when it exceeds the summed capacity. The cluster check is an addition, never a
// replacement: a cluster that fits in total can still overload one node.
func nodeCPUBudgetViolations(budgets []nodeCPUBudget, placedWorkloads []placedWorkload) []string {
	workloadsByNode := make(map[string][]placedWorkload)
	var clusterRequests, clusterReserves, clusterCapacity int64
	for _, workload := range placedWorkloads {
		workloadsByNode[workload.nodeName] = append(workloadsByNode[workload.nodeName], workload)
		clusterRequests += workload.cpuMillicores
	}
	var violations []string
	for _, budget := range budgets {
		var nodeRequests int64
		for _, workload := range workloadsByNode[budget.nodeName] {
			nodeRequests += workload.cpuMillicores
		}
		clusterReserves += budget.platformReserve
		clusterCapacity += budget.capacity
		if nodeRequests+budget.platformReserve > budget.capacity {
			violations = append(violations, fmt.Sprintf(
				"node %s: workload requests %dm + platform reserve %dm = %dm exceed capacity %dm (workload budget %dm); placed: %s",
				budget.nodeName, nodeRequests, budget.platformReserve, nodeRequests+budget.platformReserve,
				budget.capacity, budget.workloadBudget, describePlacedWorkloads(workloadsByNode[budget.nodeName])))
		}
	}
	if clusterRequests+clusterReserves > clusterCapacity {
		violations = append(violations, fmt.Sprintf(
			"cluster: workload requests %dm + platform reserves %dm = %dm exceed total capacity %dm",
			clusterRequests, clusterReserves, clusterRequests+clusterReserves, clusterCapacity))
	}
	return violations
}

// summarizeNodeRequests returns each node's summed CPU requests against its workload budget.
func summarizeNodeRequests(budgets []nodeCPUBudget, placedWorkloads []placedWorkload) string {
	requestsByNode := make(map[string]int64)
	for _, workload := range placedWorkloads {
		requestsByNode[workload.nodeName] += workload.cpuMillicores
	}
	summaries := make([]string, 0, len(budgets))
	for _, budget := range budgets {
		summaries = append(summaries, fmt.Sprintf("%s %dm/%dm", budget.nodeName, requestsByNode[budget.nodeName], budget.workloadBudget))
	}
	return strings.Join(summaries, ", ")
}

// describePlacedWorkloads lists a node's instances with their requests, sorted by instance ID.
func describePlacedWorkloads(nodeWorkloads []placedWorkload) string {
	sortedWorkloads := append([]placedWorkload(nil), nodeWorkloads...)
	sort.Slice(sortedWorkloads, func(left, right int) bool {
		return sortedWorkloads[left].instanceID < sortedWorkloads[right].instanceID
	})
	descriptions := make([]string, 0, len(sortedWorkloads))
	for _, workload := range sortedWorkloads {
		descriptions = append(descriptions, fmt.Sprintf("%s %dm", workload.instanceID, workload.cpuMillicores))
	}
	return strings.Join(descriptions, ", ")
}

// TestNodeCPUBudgetViolationsReportOvercommittedNode checks the guard's arithmetic:
// a fitting placement, one node over while the cluster fits, and a cluster over.
func TestNodeCPUBudgetViolationsReportOvercommittedNode(testContext *testing.T) {
	testContext.Parallel()
	testCases := []struct {
		name           string
		placed         []placedWorkload
		wantViolations []string // text each violation, in order, must contain
	}{
		{"every node within budget", []placedWorkload{
			{"a-1", "a", "cca-deploy-ctrl", 1400, 0}, {"b-1", "b", "cca-deploy-worker-1", 1800, 0}, {"c-1", "c", "cca-deploy-worker-2", 1800, 0},
		}, nil},
		{"one node over while the cluster fits", []placedWorkload{
			{"a-1", "a", "cca-deploy-ctrl", 1500, 0}, {"b-1", "b", "cca-deploy-worker-1", 500, 0}, {"c-1", "c", "cca-deploy-worker-2", 500, 0},
		}, []string{"node cca-deploy-ctrl: workload requests 1500m + platform reserve 600m = 2100m exceed capacity 2000m (workload budget 1400m); placed: a-1 1500m"}},
		{"cluster over, every node over", []placedWorkload{
			{"a-1", "a", "cca-deploy-ctrl", 1500, 0}, {"b-1", "b", "cca-deploy-worker-1", 1900, 0}, {"c-1", "c", "cca-deploy-worker-2", 1900, 0},
		}, []string{"node cca-deploy-ctrl", "node cca-deploy-worker-1", "node cca-deploy-worker-2", "cluster: workload requests 5300m + platform reserves 1000m = 6300m exceed total capacity 6000m"}},
		{"cluster over with every node at its budget plus surge elsewhere", []placedWorkload{
			{"a-1", "a", "cca-deploy-ctrl", 1400, 0}, {"b-1", "b", "cca-deploy-worker-1", 1800, 0}, {"c-1", "c", "cca-deploy-worker-2", 1800, 0}, {"d-1", "d", "cca-deploy-worker-2", 1, 0},
		}, []string{"node cca-deploy-worker-2", "cluster: workload requests 5001m"}},
	}
	for _, testCase := range testCases {
		violations := nodeCPUBudgetViolations(deployNodeBudgets(), testCase.placed)
		if len(violations) != len(testCase.wantViolations) {
			testContext.Errorf("%s: want %d violations, got %v", testCase.name, len(testCase.wantViolations), violations)
			continue
		}
		for index, wantText := range testCase.wantViolations {
			if !strings.Contains(violations[index], wantText) {
				testContext.Errorf("%s: violation %q does not contain %q", testCase.name, violations[index], wantText)
			}
		}
	}
}

// defaultDeployWorkloadFiles returns the .cca file of each default workload the
// Deploy Testbed deploys, named by DEFAULT_WORKLOADS in the selection script.
func defaultDeployWorkloadFiles(testContext *testing.T) []string {
	testContext.Helper()
	scriptContent, readError := os.ReadFile(filepath.Join(projectRoot, selectDeployChecksScriptPath)) //nolint:gosec // fixed project script path
	if readError != nil {
		testContext.Fatalf("read %s: %v", selectDeployChecksScriptPath, readError)
	}
	listMatch := defaultWorkloadsPattern.FindStringSubmatch(string(scriptContent))
	if listMatch == nil {
		testContext.Fatalf("DEFAULT_WORKLOADS is not set in %s", selectDeployChecksScriptPath)
	}
	var workloadFiles []string
	for _, workloadName := range strings.Split(listMatch[1], ",") {
		workloadFiles = append(workloadFiles, filepath.Join(projectRoot, testWorkloadsDirectory, workloadName+".cca"))
	}
	return workloadFiles
}

// compiledWorkloads is the default deploy workloads after parsing and compilation.
type compiledWorkloads struct {
	desiredFacts   []store.Fact                // desiredFacts are the compiled desired/ facts of every workload
	applyOrder     []lang.ServiceDecl          // applyOrder lists the services in the order the testbed applies them
	servicesByName map[string]lang.ServiceDecl // servicesByName indexes the same services by name
}

// compileDefaultWorkloads parses and compiles every default workload to desired
// facts the way the apply path does, after replacing the CPU request of each
// service named in cpuOverrides. Workloads are taken in DEFAULT_WORKLOADS
// order, services in file order: the order the testbed applies them.
func compileDefaultWorkloads(testContext *testing.T, cpuOverrides map[string]string) compiledWorkloads {
	testContext.Helper()
	compiled := compiledWorkloads{servicesByName: make(map[string]lang.ServiceDecl)}
	for _, workloadFile := range defaultDeployWorkloadFiles(testContext) {
		parsedFile := parseTestWorkloadFileAST(testContext, workloadFile)
		for serviceIndex := range parsedFile.Services {
			serviceDecl := &parsedFile.Services[serviceIndex]
			if overrideCPU, overridden := cpuOverrides[serviceDecl.Name]; overridden {
				serviceDecl.Resources.CPU = overrideCPU
			}
			compiled.servicesByName[serviceDecl.Name] = *serviceDecl
			compiled.applyOrder = append(compiled.applyOrder, *serviceDecl)
		}
		// Gates reference certificate files the testbed generates at run time and carry no CPU request.
		parsedFile.Routes = nil
		workloadFacts, compileError := lang.Compile(parsedFile)
		if compileError != nil {
			testContext.Fatalf("compile %s: %v", workloadFile, compileError)
		}
		for _, workloadFact := range workloadFacts {
			compiled.desiredFacts = append(compiled.desiredFacts, store.Fact{Key: workloadFact.Key, Value: []byte(workloadFact.Value)})
		}
	}
	return compiled
}

// deployNodeFacts returns the observed facts of the alive deploy nodes, no labels or restrictions.
func deployNodeFacts() []store.Fact {
	var nodeFacts []store.Fact
	for _, budget := range deployNodeBudgets() {
		nodeFacts = append(nodeFacts,
			store.Fact{Key: types.KeyObservedNodeState(budget.nodeName), Value: []byte(types.NodeAlive)},
			store.Fact{Key: types.KeyObservedNodeAvailableCPU(budget.nodeName), Value: []byte(strconv.Itoa(deployNodeCapacityMillicores))},
			store.Fact{Key: types.KeyObservedNodeAvailableMemory(budget.nodeName), Value: []byte(strconv.Itoa(deployNodeMemoryMiB))})
	}
	return nodeFacts
}

// pendingInstanceFacts returns the facts of count pending instances of a service,
// named {service}-{prefix}{n}, as the instance controller would create them.
func pendingInstanceFacts(serviceName string, idPrefix string, count int) []store.Fact {
	var instanceFacts []store.Fact
	for ordinal := 1; ordinal <= count; ordinal++ {
		instanceID := fmt.Sprintf("%s-%s%d", serviceName, idPrefix, ordinal)
		instanceFacts = append(instanceFacts,
			store.Fact{Key: types.KeyObservedInstanceService(instanceID), Value: []byte(serviceName)},
			store.Fact{Key: types.KeyObservedInstanceState(instanceID), Value: []byte(types.InstancePending)})
	}
	return instanceFacts
}

// sortedFacts returns the facts sorted by key, as the store scan delivers them.
func sortedFacts(facts []store.Fact) []store.Fact {
	ordered := append([]store.Fact(nil), facts...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left].Key < ordered[right].Key })
	return ordered
}

// placeWithProductionScheduler runs the real scheduler (initial-placement hold
// disabled, as in newTestScheduler) over the facts until a round places nothing
// new, and returns the facts with the placements added. A placement write for an
// instance that is already placed (a rebalance move) is not applied.
func placeWithProductionScheduler(testContext *testing.T, facts []store.Fact) []store.Fact {
	testContext.Helper()
	placementScheduler := newTestScheduler()
	placementPrefix := types.ScanPlacements
	currentFacts := append([]store.Fact(nil), facts...)
	for round := 0; round < maximumPlacementRounds; round++ {
		alreadyPlaced := make(map[string]bool)
		for _, fact := range store.FactsWithPrefix(sortedFacts(currentFacts), placementPrefix) {
			alreadyPlaced[strings.TrimPrefix(fact.Key, placementPrefix)] = true
		}
		changes, reconcileError := placementScheduler.Reconcile(context.Background(), sortedFacts(currentFacts))
		if reconcileError != nil {
			testContext.Fatalf("scheduler reconcile: %v", reconcileError)
		}
		placedThisRound := 0
		for _, change := range changes {
			instanceID := strings.TrimPrefix(change.Key, placementPrefix)
			if !strings.HasPrefix(change.Key, placementPrefix) || change.Type != store.OpPut || alreadyPlaced[instanceID] {
				continue
			}
			currentFacts = append(currentFacts, store.Fact{Key: change.Key, Value: change.Value})
			placedThisRound++
		}
		if placedThisRound == 0 {
			return currentFacts
		}
	}
	testContext.Fatalf("scheduler still placing after %d rounds", maximumPlacementRounds)
	return nil
}

// collectPlacedWorkloads returns every placed instance with its node and CPU
// and memory request, sorted by instance ID, and the instances left unplaced.
func collectPlacedWorkloads(testContext *testing.T, facts []store.Fact, servicesByName map[string]lang.ServiceDecl) ([]placedWorkload, []unplacedInstance) {
	testContext.Helper()
	serviceOfInstance := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(sortedFacts(facts), types.ScanObservedInstances) {
		if instanceID, isService := strings.CutSuffix(strings.TrimPrefix(fact.Key, types.ScanObservedInstances), "/service"); isService {
			serviceOfInstance[instanceID] = string(fact.Value)
		}
	}
	nodeOfInstance := make(map[string]string)
	for _, fact := range store.FactsWithPrefix(sortedFacts(facts), types.ScanPlacements) {
		nodeOfInstance[strings.TrimPrefix(fact.Key, types.ScanPlacements)] = string(fact.Value)
	}
	var placedWorkloads []placedWorkload
	var unplacedInstances []unplacedInstance
	for instanceID, serviceName := range serviceOfInstance {
		cpuMillicores, memoryMiB := serviceRequests(testContext, servicesByName[serviceName])
		nodeName, isPlaced := nodeOfInstance[instanceID]
		if !isPlaced {
			unplacedInstances = append(unplacedInstances, unplacedInstance{instanceID, cpuMillicores, memoryMiB})
			continue
		}
		placedWorkloads = append(placedWorkloads, placedWorkload{instanceID, serviceName, nodeName, cpuMillicores, memoryMiB})
	}
	sort.Slice(placedWorkloads, func(left, right int) bool {
		return placedWorkloads[left].instanceID < placedWorkloads[right].instanceID
	})
	sort.Slice(unplacedInstances, func(left, right int) bool {
		return unplacedInstances[left].instanceID < unplacedInstances[right].instanceID
	})
	return placedWorkloads, unplacedInstances
}

// serviceRequests returns a service's CPU request in millicores and memory
// request in MiB (rounded up, as the scheduler compares them with node capacity).
func serviceRequests(testContext *testing.T, serviceDecl lang.ServiceDecl) (int64, int64) {
	testContext.Helper()
	cpuMillicores, cpuError := types.ParseCPUMillicores(serviceDecl.Resources.CPU)
	if cpuError != nil {
		testContext.Fatalf("service %s: cpu %q: %v", serviceDecl.Name, serviceDecl.Resources.CPU, cpuError)
	}
	memoryBytes, memoryError := types.ParseMemoryBytes(serviceDecl.Resources.Memory)
	if memoryError != nil {
		testContext.Fatalf("service %s: memory %q: %v", serviceDecl.Name, serviceDecl.Resources.Memory, memoryError)
	}
	return cpuMillicores, types.MemoryBytesToMiBRoundedUp(memoryBytes)
}

// describeUnplacedInstance explains why an instance has no node: its CPU and
// memory requests, then per node what the scheduler sees free (capacity minus
// placed requests, advertised memory minus placed requests), which of the two
// falls short of the instance's requests, and the CPU still free within the
// workload budget (after the platform reserve), which the scheduler does not see.
func describeUnplacedInstance(unplaced unplacedInstance, budgets []nodeCPUBudget, placedWorkloads []placedWorkload) string {
	requestsByNode := make(map[string][2]int64)
	for _, workload := range placedWorkloads {
		nodeRequests := requestsByNode[workload.nodeName]
		requestsByNode[workload.nodeName] = [2]int64{nodeRequests[0] + workload.cpuMillicores, nodeRequests[1] + workload.memoryMiB}
	}
	nodeDescriptions := make([]string, 0, len(budgets))
	for _, budget := range budgets {
		nodeRequests := requestsByNode[budget.nodeName]
		schedulerFreeCPU := budget.capacity - nodeRequests[0]
		schedulerFreeMemory := deployNodeMemoryMiB - nodeRequests[1]
		var shortResources []string
		if schedulerFreeCPU < unplaced.cpuMillicores {
			shortResources = append(shortResources, "cpu")
		}
		if schedulerFreeMemory < unplaced.memoryMiB {
			shortResources = append(shortResources, "memory")
		}
		shortText := "none"
		if len(shortResources) > 0 {
			shortText = strings.Join(shortResources, " and ")
		}
		nodeDescriptions = append(nodeDescriptions, fmt.Sprintf("%s: scheduler sees %dm / %d MiB free (short: %s), workload budget free %dm",
			budget.nodeName, schedulerFreeCPU, schedulerFreeMemory, shortText, budget.workloadBudget-nodeRequests[0]))
	}
	return fmt.Sprintf("instance %s was not placed by the scheduler: requests %dm CPU, %d MiB memory; per node after placed instances: %s",
		unplaced.instanceID, unplaced.cpuMillicores, unplaced.memoryMiB, strings.Join(nodeDescriptions, "; "))
}

// rolloutSurgeInstanceCount returns how many extra instances a rollout of the
// service creates at its peak: the production pacing (types.ResolveRolloutPacing,
// the function the rollout controller calls) for the service's kind, instance
// count and explicit update { max_extra }. Stateful and per-node services get 0.
func rolloutSurgeInstanceCount(serviceDecl lang.ServiceDecl) int {
	placementMode := types.PlacementMode("")
	if serviceDecl.Placement != nil {
		placementMode = types.PlacementMode(serviceDecl.Placement.Mode)
	}
	var explicitMaxExtra *int
	if serviceDecl.Update != nil {
		explicitMaxExtra = serviceDecl.Update.MaxExtra
	}
	workloadKind := types.WorkloadKindOf(serviceDecl.Stateful, placementMode)
	return types.ResolveRolloutPacing(workloadKind, serviceDecl.Instances, nil, explicitMaxExtra).MaxExtra
}

// expectedPlacementViolations places every default workload's instances with
// the production scheduler, service by service in apply order (as the running
// scheduler sees them arrive), then checks the per-node budgets (surgeService ""),
// or, for a rollout of surgeService, the peak with its surge instances placed
// on top of the old ones. cpuOverrides replaces CPU requests, to test variants.
func expectedPlacementViolations(testContext *testing.T, cpuOverrides map[string]string, surgeService string) []string {
	testContext.Helper()
	compiled := compileDefaultWorkloads(testContext, cpuOverrides)
	clusterFacts := append(append([]store.Fact(nil), compiled.desiredFacts...), deployNodeFacts()...)
	for _, serviceDecl := range compiled.applyOrder {
		clusterFacts = append(clusterFacts, pendingInstanceFacts(serviceDecl.Name, "", serviceDecl.Instances)...)
		clusterFacts = placeWithProductionScheduler(testContext, clusterFacts)
	}
	if surgeService != "" {
		surgeCount := rolloutSurgeInstanceCount(compiled.servicesByName[surgeService])
		clusterFacts = append(clusterFacts, pendingInstanceFacts(surgeService, "surge-", surgeCount)...)
		clusterFacts = placeWithProductionScheduler(testContext, clusterFacts)
	}
	servicesByName := compiled.servicesByName
	placedWorkloads, unplacedInstances := collectPlacedWorkloads(testContext, clusterFacts, servicesByName)
	testContext.Logf("rollout of %q: %s", surgeService, summarizeNodeRequests(deployNodeBudgets(), placedWorkloads))
	var violations []string
	for _, unplacedInstance := range unplacedInstances {
		violations = append(violations, describeUnplacedInstance(unplacedInstance, deployNodeBudgets(), placedWorkloads))
	}
	return append(violations, nodeCPUBudgetViolations(deployNodeBudgets(), placedWorkloads)...)
}

// TestNodeMemoryShortfallReportsFreeMemoryPerNode checks the message for an
// instance no node has memory for: its requests and every node's free CPU and memory.
func TestNodeMemoryShortfallReportsFreeMemoryPerNode(testContext *testing.T) {
	testContext.Parallel()
	placed := []placedWorkload{
		{"a-1", "a", "cca-deploy-ctrl", 400, 2000},
		{"b-1", "b", "cca-deploy-worker-1", 1000, 1500},
		{"b-2", "b", "cca-deploy-worker-1", 500, 1000},
	}
	message := describeUnplacedInstance(unplacedInstance{"worker-surge-1", 1000, 2560}, deployNodeBudgets(), placed)
	wantTexts := []string{
		"instance worker-surge-1 was not placed", "requests 1000m CPU, 2560 MiB memory",
		"cca-deploy-ctrl: scheduler sees 1600m / 1142 MiB free (short: memory), workload budget free 1000m",
		"cca-deploy-worker-1: scheduler sees 500m / 642 MiB free (short: cpu and memory), workload budget free 300m",
		"cca-deploy-worker-2: scheduler sees 2000m / 3142 MiB free (short: none), workload budget free 1800m",
	}
	for _, wantText := range wantTexts {
		if !strings.Contains(message, wantText) {
			testContext.Errorf("message %q does not contain %q", message, wantText)
		}
	}
}

// TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve places the default
// deploy workloads with the production scheduler on the three deploy nodes and
// fails when a node's requests plus its platform reserve exceed 2000m, in the
// steady state or at the peak of any one service's rollout (old instances stay
// while max_extra replacements start). The 1000m webserver case is the red
// evidence of M336 D5: it must be reported until task 3.4 corrects allocation
// or placement; the reserves are never lowered.
func TestE2EDefaultWorkloadsFitNodeCPUAfterPlatformReserve(testContext *testing.T) {
	testContext.Parallel()
	testCases := []struct {
		name         string
		cpuOverrides map[string]string
		wantFit      bool
	}{
		{"workload files as committed", nil, true},
		{"webserver at 1000m (D1, red until 3.4)", map[string]string{"webserver": "1000m"}, false},
	}
	for _, testCase := range testCases {
		servicesByName := compileDefaultWorkloads(testContext, testCase.cpuOverrides).servicesByName
		scenarios := []string{""}
		for serviceName := range servicesByName {
			if rolloutSurgeInstanceCount(servicesByName[serviceName]) > 0 {
				scenarios = append(scenarios, serviceName)
			}
		}
		sort.Strings(scenarios)
		var caseViolations []string
		for _, surgeService := range scenarios {
			for _, violation := range expectedPlacementViolations(testContext, testCase.cpuOverrides, surgeService) {
				caseViolations = append(caseViolations, fmt.Sprintf("[rollout of %q] %s", surgeService, violation))
			}
		}
		for _, violation := range caseViolations {
			testContext.Logf("%s: %s", testCase.name, violation)
		}
		if testCase.wantFit && len(caseViolations) != 0 {
			testContext.Errorf("%s: placement does not fit the node budgets: %d violations (see log)", testCase.name, len(caseViolations))
		}
		if !testCase.wantFit && len(caseViolations) == 0 {
			testContext.Errorf("%s: the guard did not report an overcommitted node", testCase.name)
		}
	}
}
