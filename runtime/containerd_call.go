// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// containerd_call.go bounds every containerd call of stop, status, list, mount report and remove: with a frozen
// shim such a call never returns (M358). A call that runs out of time is an unanswered question, never "gone".
package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	containerd "github.com/containerd/containerd/v2/client"
)

// containerdCallTimeout is how long one containerd call, or the questions about one container, may take.
const containerdCallTimeout = 5 * time.Second

// askContainerd runs one containerd call within limit; running out of time is named in the error.
func askContainerd[answer any](ctx context.Context, limit time.Duration,
	call func(context.Context) (answer, error)) (answer, error) {
	callContext, cancelCall := context.WithTimeout(ctx, limit)
	defer cancelCall()
	result, callError := call(callContext)
	if callError != nil && ctx.Err() == nil && errors.Is(callContext.Err(), context.DeadlineExceeded) {
		callError = fmt.Errorf("containerd did not answer within %s: %w", limit, callError)
	}
	return result, callError
}

// tellContainerd is askContainerd for a call that returns only an error.
func tellContainerd(ctx context.Context, limit time.Duration, call func(context.Context) error) error {
	_, callError := askContainerd(ctx, limit, func(callContext context.Context) (struct{}, error) {
		return struct{}{}, call(callContext)
	})
	return callError
}

// queryEachContainer runs the query for every container at once, each with one limit for all its questions, so
// that stuck containers neither hide the others nor add up. The query writes only to its own index.
func queryEachContainer(ctx context.Context, limit time.Duration, containers []containerd.Container,
	query func(containerContext context.Context, index int, container containerd.Container)) {
	var queries sync.WaitGroup
	for index, container := range containers {
		queries.Add(1)
		go func() {
			defer queries.Done()
			containerContext, cancelContainer := context.WithTimeout(ctx, limit)
			defer cancelContainer()
			query(containerContext, index, container)
		}()
	}
	queries.Wait()
}
