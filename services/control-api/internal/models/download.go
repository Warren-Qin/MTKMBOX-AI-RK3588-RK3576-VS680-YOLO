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

package models

import (
	"net/http"
	"time"
)

const assetTimeout = 120 * time.Second

// DownloadProgress describes network transfer only. Conversion has its own stage progress.
type DownloadProgress struct {
	File            string `json:"file"`
	Received        int64  `json:"received"`
	Total           int64  `json:"total"`
	BytesPerSecond  int64  `json:"bytes_per_second"`
	ElapsedSeconds  int    `json:"elapsed_seconds"`
	IdleSeconds     int    `json:"idle_seconds"`
	FileSecondsLeft int    `json:"file_seconds_left"`
	FileBytesLeft   int64  `json:"file_bytes_left"`
}

type downloadMeter struct {
	file                                      string
	offset, size, received, sampleBytes, rate int64
	started, last, sample                     time.Time
}

func (m *downloadMeter) add(n int64, now time.Time) {
	if n <= 0 {
		return
	}
	if now.Sub(m.last) >= 3*time.Second {
		m.rate, m.sample = 0, time.Time{}
	}
	m.last = now
	m.received += n
	// Start measuring after connection setup, never average across two servers/files.
	if m.sample.IsZero() {
		m.sampleBytes, m.sample = m.received, now
	} else if dt := now.Sub(m.sample); dt >= time.Second {
		r := int64(float64(m.received-m.sampleBytes) / dt.Seconds())
		if m.rate == 0 {
			m.rate = r
		} else {
			m.rate = (m.rate + r) / 2
		}
		m.sampleBytes, m.sample = m.received, now
	}
}

func (m *downloadMeter) progress(now time.Time) *DownloadProgress {
	elapsed := int(now.Sub(m.started) / time.Second)
	idle := int(now.Sub(m.last) / time.Second)
	rate := m.rate
	if idle >= 3 || m.received >= m.size {
		rate = 0
	}
	return &DownloadProgress{
		File:            m.file,
		Received:        m.offset + min(m.size, m.received),
		Total:           officialPT.size + officialCOCO.size,
		BytesPerSecond:  rate,
		ElapsedSeconds:  elapsed,
		IdleSeconds:     idle,
		FileSecondsLeft: max(0, int(assetTimeout/time.Second)-elapsed),
		FileBytesLeft:   max(0, m.size-m.received),
	}
}

// Never return a live meter or shared log slice to the API encoder. Caller holds c.mu.
func (j *ConvertJob) snapshot(now time.Time) ConvertJob {
	cp := *j
	cp.Logs = append([]string(nil), j.Logs...)
	cp.meter = nil
	if j.meter != nil {
		cp.Download = j.meter.progress(now)
	}
	if j.Status == "running" && !j.convertingSince.IsZero() {
		cp.ConversionSeconds = int(now.Sub(j.convertingSince) / time.Second)
	}
	return cp
}

type downloadCounter struct {
	c     *Converter
	meter *downloadMeter
}

func (w downloadCounter) Write(p []byte) (int, error) {
	w.c.mu.Lock()
	w.meter.add(int64(len(p)), time.Now())
	w.c.mu.Unlock()
	return len(p), nil
}

func (c *Converter) fetchOfficial(job *ConvertJob, client *http.Client, a officialAsset, file string, offset int64, message string) ([]byte, error) {
	c.mu.Lock()
	now := time.Now()
	meter := &downloadMeter{file: file, offset: offset, size: a.size, started: now, last: now}
	job.meter = meter
	job.Message = message
	job.Logs = append(job.Logs, message)
	c.mu.Unlock()
	return a.fetch(client, downloadCounter{c, meter})
}
