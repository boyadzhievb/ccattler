// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/boyadzhievb/ccattler/api"
	"github.com/boyadzhievb/ccattler/types"
)

// storedInterfacePointer returns the pointer held by the interface field
// fieldName of the struct holder points to, or 0 when it is not a pointer.
func storedInterfacePointer(holder any, fieldName string) uintptr {
	fieldValue := reflect.ValueOf(holder).Elem().FieldByName(fieldName)
	if fieldValue.Kind() != reflect.Interface || fieldValue.IsNil() || fieldValue.Elem().Kind() != reflect.Pointer {
		return 0
	}
	return fieldValue.Elem().Pointer()
}

// TestServerStoreIsGuarded: spec service-ownership, "The store refuses a job
// marker delete without its mapping" (design D11). The server command's
// store refuses a direct job marker delete, and the stores built from it
// hold that same guarded store: the authorized store's inner store and the
// API server's raw owner, audit and attribution store.
func TestServerStoreIsGuarded(t *testing.T) {
	ctx := context.Background()
	serverStore, storeError := createGuardedServerStore(serverCommandConfig{storeBackend: "memory"})
	if storeError != nil {
		t.Fatal(storeError)
	}
	defer serverStore.Close()
	markerKey := types.KeyDerivedJobInstanceOwner("j1")
	if _, putError := serverStore.Put(ctx, markerKey, []byte("checkout")); putError != nil {
		t.Fatal(putError)
	}
	if deleteError := serverStore.Delete(ctx, markerKey); !errors.Is(deleteError, types.ErrJobMarkerDeleteWithoutMapping) {
		t.Errorf("the server store deleted a job marker alone (error %v); it is not guarded", deleteError)
	}

	serverStorePointer := reflect.ValueOf(serverStore).Pointer()
	_, _, authorizedStore := initializeAuthorizationLayer(serverStore)
	if storedInterfacePointer(authorizedStore, "inner") != serverStorePointer {
		t.Errorf("the authorized store does not wrap the guarded server store")
	}
	statusAPIServer := api.NewServer(authorizedStore)
	attachAPIServerLookupStores(statusAPIServer, serverStore)
	for _, fieldName := range []string{"serviceOwnerStore", "auditStore"} {
		if storedInterfacePointer(statusAPIServer, fieldName) != serverStorePointer {
			t.Errorf("the API server's %s is not the guarded server store", fieldName)
		}
	}
}
