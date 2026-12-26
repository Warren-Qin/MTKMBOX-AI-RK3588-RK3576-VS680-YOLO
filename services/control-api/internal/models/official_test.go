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
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type officialTransport func(*http.Request) (*http.Response, error)

func (f officialTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOfficialFileValidation(t *testing.T) {
	a := officialAsset{officialPT.url, fmt.Sprintf("%x", sha256.Sum256([]byte("abc"))), 3}
	for _, tc := range []struct {
		content string
		code    int
		ok      bool
	}{{"abc", 200, true}, {"abd", 200, false}, {"abcd", 200, false}, {"a", 200, false}, {"abc", 404, false}} {
		client := &http.Client{Transport: officialTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "GET" || r.URL.String() != a.url || r.Body != nil {
				t.Fatal("unexpected request")
			}
			return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.content))}, nil
		})}
		data, err := a.fetch(client, io.Discard)
		if (err == nil) != tc.ok || (tc.ok && string(data) != "abc") {
			t.Fatal(tc, err)
		}
	}
}

func TestOfficialMirrorOnly(t *testing.T) {
	for _, asset := range []officialAsset{officialPT, officialCOCO} {
		for _, dest := range []string{asset.url, "https://github.com/path", "https://release-assets.githubusercontent.com/path"} {
			calls := 0
			client := &http.Client{CheckRedirect: officialRedirect, Transport: officialTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls != 1 || r.URL.Scheme != "https" || r.URL.Host != "gh-proxy.com" {
					t.Fatal("unexpected download", r.URL)
				}
				return &http.Response{StatusCode: 302, Header: http.Header{"Location": {dest}}, Body: http.NoBody}, nil
			})}
			if _, err := asset.fetch(client, io.Discard); err == nil || calls != 1 {
				t.Fatal("redirect accepted", dest)
			}
			bad := asset
			bad.url = "https://github.com/path"
			if _, err := bad.fetch(client, io.Discard); err == nil || calls != 1 {
				t.Fatal("direct download allowed")
			}
		}
	}
}

func TestOfficialCalibration(t *testing.T) {
	for _, n := range []int{127, 128, 129} {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for i := 0; i < n; i++ {
			f, err := w.Create(fmt.Sprintf("coco128/images/train2017/img%d.jpg", i))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write([]byte("image")); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := w.Create("../outside.jpg"); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(t.TempDir(), "images")
		if err := unpackCalibration(b.Bytes(), dir); (err == nil) != (n == 128) {
			t.Fatal(n, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "..", "outside.jpg")); !os.IsNotExist(err) {
			t.Fatal("archive path escaped")
		}
		if n == 128 {
			if _, err := os.Stat(filepath.Join(dir, "127.jpg")); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestOfficialFailureAndRetry(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := NewConverter(s, "", "", nil)
	c.SetPauseInferenceHook(func() (func(), bool) { t.Error("download failure interrupted inference"); return nil, false })
	c.SetAutoCalibProvider(func(string, int) (int, string, error) { t.Error("unexpected HDMI sampling"); return 0, "", nil })
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = officialTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != officialPT.url {
			t.Error("unexpected request")
		}
		return nil, fmt.Errorf("signed-url-private-token")
	})
	if _, code, _ := c.Submit(ConvertRequest{Filename: "custom.pt", Arch: "yolov8", ModelID: officialID}, strings.NewReader("foo")); code != 400 {
		t.Fatal(code)
	}
	c.running = true
	if _, code, _ := c.SubmitOfficial(); code != 409 {
		t.Fatal(code)
	}
	c.releaseRunning()
	for i := 0; i < 2; i++ {
		j, code, e := c.SubmitOfficial()
		if e != nil || code != 202 || j.Stage != "download" || j.Size != 320 || j.Precision != "int8" {
			t.Fatal(j, code, e)
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			running, jobs := c.ListJobs()
			if !running {
				if jobs[0].Status != "failed" || strings.Contains(jobs[0].Message, "private-token") {
					t.Fatal(jobs[0])
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("queue not released")
			}
			time.Sleep(time.Millisecond)
		}
		dirs, err := filepath.Glob(filepath.Join(s.Dir(), ".official-*"))
		if err != nil || len(dirs) != 0 || len(s.List()) != 0 {
			t.Fatal("download not cleaned up")
		}
	}
	s.items = []Manifest{{ID: officialID}}
	if _, code, _ := c.SubmitOfficial(); code != 409 {
		t.Fatal(code)
	}
}

func TestDownloadSnapshot(t *testing.T) {
	start := time.Unix(100, 0)
	m := &downloadMeter{file: "coco128.zip", offset: officialPT.size, size: officialCOCO.size, started: start, last: start}
	job := &ConvertJob{meter: m, Status: "running", Stage: "download"}
	wait := job.snapshot(start.Add(8 * time.Second)).Download
	if wait.Received != officialPT.size || wait.IdleSeconds != 8 || wait.BytesPerSecond != 0 || wait.FileSecondsLeft != 112 {
		t.Fatal(wait)
	}
	m.add(100, start.Add(9*time.Second))
	m.add(1024, start.Add(10*time.Second))
	sample := job.snapshot(start.Add(10 * time.Second))
	if sample.meter != nil || sample.Download.BytesPerSecond != 1024 || sample.Download.Received != officialPT.size+1124 || sample.Download.Total != officialPT.size+officialCOCO.size {
		t.Fatal(sample.Download)
	}
	stale := job.snapshot(start.Add(14 * time.Second)).Download
	if stale.BytesPerSecond != 0 || stale.IdleSeconds != 4 {
		t.Fatal(stale)
	}
	m.add(999, start.Add(15*time.Second))
	if m.rate != 0 || sample.Download.BytesPerSecond != 1024 {
		t.Fatal("stale or mutated snapshot")
	}
	m.add(officialCOCO.size, start.Add(16*time.Second))
	full := job.snapshot(start.Add(16 * time.Second)).Download
	if full.Received != full.Total || full.BytesPerSecond != 0 {
		t.Fatal(full)
	}
}

func TestDownloadBeforeEOF(t *testing.T) {
	reader, writer := io.Pipe()
	client := &http.Client{Transport: officialTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: reader}, nil
	})}
	j := &ConvertJob{Stage: "download", Status: "running"}
	c := &Converter{jobs: []*ConvertJob{j}, running: true}
	done := make(chan error, 1)
	go func() {
		_, err := c.fetchOfficial(j, client, officialPT, "yolov8n.pt", 0, "正在下载")
		done <- err
	}()
	defer writer.Close()
	if _, err := writer.Write([]byte("partial")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		_, jobs := c.ListJobs()
		if d := jobs[0].Download; d != nil && d.Received == 7 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no progress before EOF")
		}
		time.Sleep(time.Millisecond)
	}
	writer.CloseWithError(context.DeadlineExceeded)
	err := <-done
	if err == nil || !strings.Contains(err.Error(), "下载超时") {
		t.Fatal(err)
	}
	c.failJob(j, err.Error())
	_, jobs := c.ListJobs()
	if jobs[0].Download.Received != 7 || jobs[0].Download.BytesPerSecond != 0 {
		t.Fatal(jobs[0])
	}
}
