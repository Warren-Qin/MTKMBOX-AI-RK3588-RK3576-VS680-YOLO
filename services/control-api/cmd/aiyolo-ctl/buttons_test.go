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

package main

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestButtonFeedShared(t *testing.T) {
	var feed buttonFeed
	var calls atomic.Int32
	sample := buttonSnapshot{Connected: true, Mask: 2, Presses: [5]uint32{0, 2}}
	var group sync.WaitGroup
	for i := 0; i < 12; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			got := feed.sample(func() buttonSnapshot { calls.Add(1); return sample })
			if got != sample {
				t.Error("inconsistent snapshot")
			}
		}()
	}
	group.Wait()
	if calls.Load() != 1 {
		t.Errorf("read count %d", calls.Load())
	}
	feed.next = time.Time{}
	if feed.sample(func() buttonSnapshot { return buttonSnapshot{} }).Mask != 0 {
		t.Fatal("stale press after disconnect")
	}
}

func TestButtonStreamPressAndRelease(t *testing.T) {
	s := &Server{}
	s.buttonFeed.next = time.Now().Add(time.Minute)
	s.buttonFeed.value = buttonSnapshot{Connected: true, Mask: 2, Presses: [5]uint32{0, 1}}
	ts := httptest.NewServer(http.HandlerFunc(s.handleButtonStream))
	defer ts.Close()
	defer s.Close()
	client := ts.Client()
	client.Timeout = 3 * time.Second
	resp, err := client.Get(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("stream must not be cached")
	}
	rd := bufio.NewReader(resp.Body)
	check := func(mask string) {
		t.Helper()
		line, err := rd.ReadString('\n')
		if err != nil || !strings.Contains(line, mask) || !strings.Contains(line, `"presses":[0,1,0,0,0]`) {
			t.Fatalf("unexpected frame %s %v", line, err)
		}
		if gap, _ := rd.ReadString('\n'); gap != "\n" {
			t.Fatal("SSE missing separator")
		}
	}
	check(`"mask":2`)
	s.buttonFeed.mu.Lock()
	s.buttonFeed.value.Mask = 0
	s.buttonFeed.mu.Unlock()
	check(`"mask":0`)
}
