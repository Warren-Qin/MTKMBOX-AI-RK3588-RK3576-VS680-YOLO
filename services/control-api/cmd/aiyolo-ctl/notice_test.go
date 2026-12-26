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
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func signTestNotice(t *testing.T, priv ed25519.PrivateKey, p noticePayload) []byte {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, append([]byte(noticeDomain), data...))
	raw, err := json.Marshal(map[string]any{"payload": json.RawMessage(data), "signature": hex.EncodeToString(sig)})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func TestNoticeValidation(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(time.Hour)
	input := noticePayload{Enabled: true, Title: "公告", Body: "Hello", Versions: []string{"1.0.1"}, Starts: &now, Ends: &end}
	raw := signTestNotice(t, priv, input)
	p, n := verifiedNotice(raw, pub)
	if n == nil || !p.visible("1.0.1", now) || p.visible("1.0.0-rc2", now) || p.visible("1.0.1", end) || p.visible("1.0.1", now.Add(-time.Second)) {
		t.Fatal("audience or time limits")
	}
	if p, _ := verifiedNotice(bytes.Replace(raw, []byte("Hello"), []byte("world"), 1), pub); p != nil {
		t.Fatal("forged announcement")
	}
	if p, _ := verifiedNotice(raw, nil); p != nil {
		t.Fatal("missing key")
	}
	input.Body = "Changed"
	_, newer := verifiedNotice(signTestNotice(t, priv, input), pub)
	if newer == nil || newer.Revision == n.Revision {
		t.Fatal("stale revision")
	}
	input.Image = []byte("<svg></svg>")
	if p, _ := verifiedNotice(signTestNotice(t, priv, input), pub); p != nil {
		t.Fatal("SVG")
	}
	input.Enabled = false
	if p, n := verifiedNotice(signTestNotice(t, priv, input), pub); p == nil || n != nil {
		t.Fatal("withdrawal")
	}
}

type noticeTransport func(*http.Request) (*http.Response, error)

func (nt noticeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return nt(r) }
func TestNoticeDelivery(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	raw := signTestNotice(t, priv, noticePayload{Enabled: true, Title: "公告", Body: "Hello"})
	f := newNoticeFeed(hex.EncodeToString(pub))
	calls := 0
	f.client.Transport = noticeTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != noticeOrigins[calls%2] || r.Body != nil || len(r.Header) != 1 || r.UserAgent() != "MTKMBOX-Notice" {
			t.Fatal("unexpected outgoing request")
		}
		calls++
		if calls == 1 {
			return nil, io.EOF
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw)), Header: http.Header{}}, nil
	})
	for i := 0; i < 2; i++ {
		if n := f.current(context.Background(), "1.0.1"); n == nil || n.Body != "Hello" || calls != 2 {
			t.Fatal("fallback/cache")
		}
	}
	f.until = time.Time{}
	raw = []byte(strings.Repeat("A", noticeLimit+1))
	if f.current(context.Background(), "1.0.1") != nil || calls != 3 {
		t.Fatal("untrusted notice")
	}
}
