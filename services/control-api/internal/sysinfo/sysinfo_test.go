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

package sysinfo

import (
	"net"
	"sync"
	"testing"
)

func TestParseProcStatCPUAndDelta(t *testing.T) {
	s1 := "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 100 0 50 800 50 0 0 0 0 0\n"
	tot1, idle1, ok1 := parseProcStatCPU(s1)
	if !ok1 || tot1 != 1000 || idle1 != 850 {
		t.Fatalf("unexpected sample 1: ok=%v tot=%d idle=%d", ok1, tot1, idle1)
	}

	var tr cpuDeltaTracker
	if p := tr.update(tot1, idle1); p != nil {
		t.Fatalf("first sample should return nil, got %v", *p)
	}

	// Delta total = 200, delta idle = 150 -> busy = 50 -> 25.0%
	s2 := "cpu  140 0 60 950 50 0 0 0 0 0\n"
	tot2, idle2, ok2 := parseProcStatCPU(s2)
	if !ok2 || tot2 != 1200 || idle2 != 1000 {
		t.Fatalf("unexpected sample 2: ok=%v tot=%d idle=%d", ok2, tot2, idle2)
	}
	p2 := tr.update(tot2, idle2)
	if p2 == nil || *p2 != 25.0 {
		t.Fatalf("expected 25.0%%, got %v", p2)
	}

	// Non-increasing total must safely return nil
	if p3 := tr.update(tot2, idle2); p3 != nil {
		t.Fatalf("expected nil on non-increasing total, got %v", *p3)
	}
}

func TestPickPreferredLanIP(t *testing.T) {
	got := pickPreferredLanIP([]ifaceCandidate{
		{name: "lo", ip: net.ParseIP("127.0.0.1")},
		{name: "docker0", ip: net.ParseIP("172.17.0.1")},
		{name: "enP4p65s0", ip: net.ParseIP("192.168.168.50")},
		{name: "enP4p65s0", ip: net.ParseIP("192.168.1.88")},
		{name: "enP3p49s0", ip: net.ParseIP("169.254.12.3")},
	})
	if got != "192.168.1.88" {
		t.Fatalf("expected DHCP LAN IP 192.168.1.88, got %s", got)
	}

	onlyFallback := pickPreferredLanIP([]ifaceCandidate{
		{name: "enP4p65s0", ip: net.ParseIP("192.168.168.50")},
	})
	if onlyFallback != "192.168.168.50" {
		t.Fatalf("expected fallback 192.168.168.50, got %s", onlyFallback)
	}

	none := pickPreferredLanIP([]ifaceCandidate{
		{name: "lo", ip: net.ParseIP("127.0.0.1")},
		{name: "enP4p65s0", ip: net.ParseIP("169.254.1.2")},
	})
	if none != "待探测" {
		t.Fatalf("expected 待探测, got %s", none)
	}
}

func TestCPUAccountingAndConcurrentSample(t *testing.T) {
	total, idle, ok := parseProcStatCPU("cpu 100 10 30 200 5 3 1 1 20 5")
	if !ok || total != 350 || idle != 205 {
		t.Fatal(total, idle, ok)
	}
	var tr cpuDeltaTracker
	tr.update(200, 100)
	if tr.update(250, 99) != nil || tr.update(260, 120) != nil {
		t.Fatal("invalid delta accepted")
	}
	if got := pickPreferredLanIP([]ifaceCandidate{{name: "docker0", ip: net.ParseIP("172.17.0.1")}}); got != "待探测" {
		t.Fatal(got)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); tr.update(300, 125); Sample() }()
	}
	wg.Wait()
}
