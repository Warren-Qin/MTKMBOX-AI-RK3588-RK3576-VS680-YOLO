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
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

type Resources struct {
	CPUPct      *float64 `json:"cpu_pct"`
	MemUsedMB   *int     `json:"mem_used_mb"`
	MemTotalMB  *int     `json:"mem_total_mb"`
	SocTempC    *float64 `json:"soc_temp_c"`
	NpuTempC    *float64 `json:"npu_temp_c"`
	DiskUsedGB  *float64 `json:"disk_used_gb"`
	DiskTotalGB *float64 `json:"disk_total_gb"`
	LanIP       string   `json:"lan_ip"`
}

type cpuDeltaTracker struct {
	mu        sync.Mutex
	hasPrev   bool
	prevTotal uint64
	prevIdle  uint64
}

func (c *cpuDeltaTracker) update(total, idle uint64) *float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.updateLocked(total, idle)
}

func (c *cpuDeltaTracker) updateLocked(total, idle uint64) *float64 {
	if !c.hasPrev {
		c.hasPrev = true
		c.prevTotal = total
		c.prevIdle = idle
		return nil
	}
	if total <= c.prevTotal || idle < c.prevIdle {
		c.prevTotal = total
		c.prevIdle = idle
		return nil
	}
	dt := total - c.prevTotal
	di := idle - c.prevIdle
	c.prevTotal = total
	c.prevIdle = idle
	if di > dt {
		return nil
	}
	pct := (float64(dt-di) / float64(dt)) * 100.0
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	v := math.Round(pct*10.0) / 10.0
	return &v
}

// Keep the read and delta in one critical section so older reads cannot arrive late.
func (c *cpuDeltaTracker) sample() *float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil
	}
	total, idle, ok := parseProcStatCPU(string(data))
	if !ok {
		return nil
	}
	return c.updateLocked(total, idle)
}

var defaultCPUTracker cpuDeltaTracker

func parseProcStatCPU(content string) (uint64, uint64, bool) {
	for _, line := range strings.Split(content, "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			return 0, 0, false
		}
		var total, idle uint64
		// guest and guest_nice are already included in user and nice.
		for i := 1; i < len(fields) && i <= 8; i++ {
			v, err := strconv.ParseUint(fields[i], 10, 64)
			if err != nil {
				return 0, 0, false
			}
			total += v
			// fields[4]=idle, fields[5]=iowait
			if i == 4 || i == 5 {
				idle += v
			}
		}
		return total, idle, total > 0
	}
	return 0, 0, false
}

type ifaceCandidate struct {
	name string
	ip   net.IP
}

func isVirtualIfaceName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	for _, pfx := range []string{"lo", "docker", "veth", "br-", "virbr", "tun", "tap", "tailscale", "wg", "zt"} {
		if low == pfx || strings.HasPrefix(low, pfx) {
			return true
		}
	}
	return false
}

func pickPreferredLanIP(cands []ifaceCandidate) string {
	best := ""
	bestScore := -1
	for _, c := range cands {
		ip4 := c.ip.To4()
		if !ip4.IsGlobalUnicast() || isVirtualIfaceName(c.name) {
			continue
		}
		ipStr := ip4.String()
		score := 0
		if ip4.IsPrivate() {
			score += 20
		}
		// 若同时拥有路由器 DHCP IP 与直连备用别名 192.168.168.50，优先展示路由器分配的局域网 IP
		if ipStr != "192.168.168.50" {
			score += 10
		}
		if score > bestScore {
			bestScore = score
			best = ipStr
		}
	}
	if best == "" {
		return "待探测"
	}
	return best
}

func sampleLanIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "待探测"
	}
	cands := make([]ifaceCandidate, 0, len(ifaces))
	for _, ifc := range ifaces {
		if (ifc.Flags&net.FlagUp) == 0 || (ifc.Flags&net.FlagLoopback) != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip != nil {
				cands = append(cands, ifaceCandidate{name: ifc.Name, ip: ip})
			}
		}
	}
	return pickPreferredLanIP(cands)
}

// Sample 读取 Linux /proc、/sys/class/thermal、根分区磁盘与网卡 IP；非 Linux 或传感器缺失时保留 nil，不伪造读数。
func Sample() Resources {
	res := Resources{LanIP: sampleLanIP()}
	res.CPUPct = defaultCPUTracker.sample()
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		var totalKB, availKB int
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			val, err := strconv.Atoi(fields[1])
			if err != nil {
				continue
			}
			switch fields[0] {
			case "MemTotal:":
				totalKB = val
			case "MemAvailable:":
				availKB = val
			}
		}
		if totalKB > 0 {
			tMB := totalKB / 1024
			uMB := (totalKB - availKB) / 1024
			res.MemTotalMB = &tMB
			res.MemUsedMB = &uMB
		}
	}
	if zones, err := filepath.Glob("/sys/class/thermal/thermal_zone*"); err == nil {
		for _, z := range zones {
			typB, err1 := os.ReadFile(filepath.Join(z, "type"))
			tmpB, err2 := os.ReadFile(filepath.Join(z, "temp"))
			if err1 != nil || err2 != nil {
				continue
			}
			typ := strings.ToLower(strings.TrimSpace(string(typB)))
			mc, err := strconv.Atoi(strings.TrimSpace(string(tmpB)))
			if err != nil {
				continue
			}
			deg := float64(mc) / 1000.0
			if strings.Contains(typ, "npu") && res.NpuTempC == nil {
				v := deg
				res.NpuTempC = &v
			} else if (strings.Contains(typ, "soc") || strings.Contains(typ, "bigcore")) && res.SocTempC == nil {
				v := deg
				res.SocTempC = &v
			}
		}
	}
	res.DiskUsedGB, res.DiskTotalGB = sampleRootDiskGB()
	return res
}
