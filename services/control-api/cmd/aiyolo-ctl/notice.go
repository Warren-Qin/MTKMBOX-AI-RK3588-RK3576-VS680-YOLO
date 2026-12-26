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
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const noticeDomain = "MTKMBOX-NOTICE-V1\x00"
const noticeLimit = 384 << 10

// No user-controlled URL, client headers, device ID or installed version is sent upstream.
var noticeOrigins = []string{
	"https://aiyolo-ota.pages.dev/opi5plus/v2/notice.json",
	"https://mtkmbox-mtbloody.github.io/aiyolo-ota/opi5plus/v2/notice.json",
}

type noticePayload struct {
	Enabled  bool       `json:"enabled"`
	Title    string     `json:"title"`
	Body     string     `json:"body"`
	Website  bool       `json:"website"`
	Starts   *time.Time `json:"starts,omitempty"`
	Ends     *time.Time `json:"ends,omitempty"`
	Versions []string   `json:"versions,omitempty"`
	Image    []byte     `json:"image,omitempty"`
}

type publicNotice struct {
	Revision string `json:"revision"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Website  bool   `json:"website"`
	Image    []byte `json:"image,omitempty"`
	Format   string `json:"format,omitempty"`
}

func (p noticePayload) visible(version string, now time.Time) bool {
	if !p.Enabled || p.Starts != nil && now.Before(*p.Starts) || p.Ends != nil && !now.Before(*p.Ends) {
		return false
	}
	for _, v := range p.Versions {
		if v == version {
			return true
		}
	}
	return len(p.Versions) == 0
}

func verifiedNotice(raw []byte, key ed25519.PublicKey) (*noticePayload, *publicNotice) {
	var env struct {
		Payload   json.RawMessage `json:"payload"`
		Signature string          `json:"signature"`
	}
	if len(key) != ed25519.PublicKeySize || len(raw) > noticeLimit || json.Unmarshal(raw, &env) != nil {
		return nil, nil
	}
	sig, err := hex.DecodeString(env.Signature)
	if err != nil || !ed25519.Verify(key, append([]byte(noticeDomain), env.Payload...), sig) {
		return nil, nil
	}
	var p noticePayload
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil {
		return nil, nil
	}
	if !p.Enabled {
		return &p, nil
	}
	if strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Body) == "" ||
		utf8.RuneCountInString(p.Title) > 64 || utf8.RuneCountInString(p.Body) > 1200 ||
		(p.Starts != nil && p.Ends != nil && !p.Starts.Before(*p.Ends)) {
		return nil, nil
	}
	n := &publicNotice{Revision: fmt.Sprintf("%x", sha256.Sum256(env.Payload)), Title: p.Title, Body: p.Body, Website: p.Website}
	if len(p.Image) > 0 {
		cfg, format, err := image.DecodeConfig(bytes.NewReader(p.Image))
		if err != nil || (format != "png" && format != "jpeg") || cfg.Width > 1600 || cfg.Height > 1200 || cfg.Width <= 0 || cfg.Height <= 0 {
			return nil, nil
		}
		n.Format = format
		n.Image = p.Image
	}
	return &p, n
}

type noticeFeed struct {
	mu      sync.Mutex
	key     ed25519.PublicKey
	client  *http.Client
	until   time.Time
	payload *noticePayload
	view    *publicNotice
}

func newNoticeFeed(keyHex string) *noticeFeed {
	key, _ := hex.DecodeString(keyHex)
	return &noticeFeed{key: key, client: &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (f *noticeFeed) download(ctx context.Context, source string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MTKMBOX-Notice")
	res, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, noticeLimit+1))
}

// Cache only in memory. Expiry and audience are evaluated on every visit.
func (f *noticeFeed) current(ctx context.Context, version string) *publicNotice {
	if len(f.key) != ed25519.PublicKeySize {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !time.Now().Before(f.until) {
		f.payload, f.view = nil, nil
		for _, source := range noticeOrigins {
			raw, err := f.download(ctx, source)
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				continue
			}
			f.payload, f.view = verifiedNotice(raw, f.key)
			break // An invalid or withdrawn notice must not be replaced by a stale mirror.
		}
		ttl := 5 * time.Minute
		if f.payload == nil {
			ttl = 30 * time.Second
		}
		f.until = time.Now().Add(ttl)
	}
	if f.payload == nil || !f.payload.visible(version, time.Now()) {
		return nil
	}
	return f.view
}

func (s *Server) noticeHandler() http.HandlerFunc {
	feed := newNoticeFeed(s.otaPubKeyHex)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		var result *publicNotice
		if s.otaMgr != nil {
			result = feed.current(r.Context(), s.otaMgr.Status().CurrentVersion)
		}
		writeJSON(w, http.StatusOK, map[string]any{"notice": result})
	}
}
