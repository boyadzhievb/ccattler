// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_judgement.go decides whether the address of a placed instance may be released: its controller stopped
// it for good, shown by two readings and again just before the release (M360 D16). Uncertainty keeps it.
package runtime

import (
	"context"
	"time"
)

// InstanceVerdict says whether an instance may run on this node again.
type InstanceVerdict int

// The three verdicts; the zero value keeps everything.
const (
	InstanceUnknown  InstanceVerdict = iota // InstanceUnknown means a fact could not be read or understood.
	InstanceMayRun                          // InstanceMayRun means it may run here again.
	InstanceFinished                        // InstanceFinished means it is stopped for good or not placed here.
)

// InstanceJudgement is one reading of one instance's facts.
type InstanceJudgement struct {
	Verdict     InstanceVerdict // Verdict says whether it may run again.
	Incarnation int64           // Incarnation changes whenever the ID is created again, 0 before the first time.
}

// InstanceJudge reads an instance's facts now and judges them.
type InstanceJudge func(ctx context.Context, instanceID string) InstanceJudgement

// networkJudgementTimeout is the time limit of one judgement.
const networkJudgementTimeout = 2 * time.Second

// judgeWithin asks once, with a time limit; an answer that comes after it is none, and so is one without a judge.
func judgeWithin(ctx context.Context, judge InstanceJudge, instanceID string) InstanceJudgement {
	if judge == nil {
		return InstanceJudgement{}
	}
	limited, cancel := context.WithTimeout(ctx, networkJudgementTimeout)
	defer cancel()
	judgement := judge(limited, instanceID)
	if limited.Err() != nil {
		return InstanceJudgement{}
	}
	return judgement
}

// instanceReading is what one reading of the machine and the store found of one ID.
type instanceReading struct {
	stale     bool              // stale is true when there is something to release.
	judgement InstanceJudgement // judgement was made from the facts read then.
}

// compareReadings queues what both readings show as releasable, and confirms as finished what both judge so for
// the same incarnation. The caller holds the mutex.
func (sweeper *networkSweeper) compareReadings(previous map[string]instanceReading) {
	sweeper.confirmed = make(map[string]int64)
	for instanceID, current := range sweeper.lastReading {
		earlier, read := previous[instanceID]
		if !read {
			continue
		}
		if earlier.stale && current.stale {
			sweeper.queueRelease(instanceID)
		}
		if earlier.judgement.Verdict == InstanceFinished && earlier.judgement == current.judgement {
			sweeper.confirmed[instanceID] = current.judgement.Incarnation
		}
	}
}

// startOver forgets the readings of an ID: two new ones are needed.
func (sweeper *networkSweeper) startOver(instanceID string) {
	sweeper.mutex.Lock()
	defer sweeper.mutex.Unlock()
	delete(sweeper.confirmed, instanceID)
	delete(sweeper.lastReading, instanceID)
}

// sweepExtent is what the sweep releases of the ID: everything only for a confirmed finished one, or when the
// record proves that its container never ran.
func (containerdRuntime *ContainerdRuntime) sweepExtent(instanceID string) releaseExtent {
	sweeper := &containerdRuntime.sweeper
	sweeper.mutex.Lock()
	_, confirmed := sweeper.confirmed[instanceID]
	sweeper.mutex.Unlock()
	if confirmed {
		return releaseEverything
	}
	return containerdRuntime.failedStartExtent(instanceID)
}

// failedStartExtent is everything when the record proves that no container of the ID ever had its address.
func (containerdRuntime *ContainerdRuntime) failedStartExtent(instanceID string) releaseExtent {
	record, recorded, readError := containerdRuntime.readRecord(instanceID)
	if readError == nil && recorded && record.NeverRan {
		return releaseEverything
	}
	return releaseNetworkOnly
}

// stillFinished reads the facts again, just before a release: the two readings' verdict and incarnation must
// hold. Its time counts towards the cycle's budget. The caller holds the address lock.
func (containerdRuntime *ContainerdRuntime) stillFinished(ctx context.Context, instanceID string) bool {
	sweeper := &containerdRuntime.sweeper
	sweeper.mutex.Lock()
	incarnation, confirmed := sweeper.confirmed[instanceID]
	judge := sweeper.judge
	sweeper.mutex.Unlock()
	if !confirmed {
		return false
	}
	started := time.Now()
	defer func() { sweeper.charge(time.Since(started), containerdRuntime.host.now()) }()
	return judgeWithin(ctx, judge, instanceID) == InstanceJudgement{Verdict: InstanceFinished, Incarnation: incarnation}
}
