// SPDX-License-Identifier: CPAL-1.0
// The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
// “License”); you may not use this file except in compliance with the License. You may obtain a copy
// of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
// Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
// computer network and provide for limited attribution for the Original Developer. In addition,
// Exhibit A has been modified to be consistent with Exhibit B.
// Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
// KIND, either express or implied. See the License for the specific language governing rights and
// limitations under the License.
// The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
// The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
// Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newLoopoutTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "deploy", "config", "default.json"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return store, path
}

func TestHDMILoopoutSurvivesRestart(t *testing.T) {
	store, path := newLoopoutTestStore(t)
	for _, enabled := range []bool{true, false} {
		saved, err := store.UpdateHDMILoopout(enabled)
		if err != nil {
			t.Fatal(err)
		}
		store, err = NewStore(path)
		if err != nil {
			t.Fatal(err)
		}
		// Compare the wire format because empty optional slices (e.g. DNS)
		// are omitted on save and decode as nil.
		got := store.Get()
		wantJSON, err := json.Marshal(saved)
		if err != nil {
			t.Fatal(err)
		}
		gotJSON, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if bool(got.Vision.HDMILoopout) != enabled || !bytes.Equal(gotJSON, wantJSON) {
			t.Fatal("persisted config differs from isolated write")
		}
	}
}

func TestHDMILoopoutConcurrentModelCommit(t *testing.T) {
	store, path := newLoopoutTestStore(t)
	const model = "test-model"
	sha, manifest := strings.Repeat("b", 64), strings.Repeat("c", 64)
	initial := store.Get()
	start := make(chan struct{})
	errs := make(chan error, 2)
	go func() {
		<-start
		_, err := store.UpdateActiveModel(model, sha, manifest)
		errs <- err
	}()
	go func() {
		<-start
		_, err := store.UpdateHDMILoopout(true)
		errs <- err
	}()
	close(start)
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range []Config{store.Get(), reopened.Get()} {
		if !got.Vision.HDMILoopout || got.ConfigVersion != initial.ConfigVersion+2 ||
			got.Detection.ActiveModelID != model || got.Detection.ActiveModelSHA256 != sha ||
			got.Detection.ActiveModelManifestSHA256 != manifest {
			t.Fatal("concurrent switch lost a model or loop-out setting")
		}
	}
}

func TestStaleLoopoutLeavesFilesUntouched(t *testing.T) {
	store, path := newLoopoutTestStore(t)
	stale := store.Get()
	if _, err := store.UpdateHDMILoopout(true); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	current, previous := read(path), read(path+".prev")
	if _, err := store.UpdateFromClient(stale, true); err != ErrStaleLoopout {
		t.Fatalf("expected conflict, got %v", err)
	}
	if !bytes.Equal(current, read(path)) || !bytes.Equal(previous, read(path+".prev")) {
		t.Fatal("conflicting request modified config or backup")
	}
}
