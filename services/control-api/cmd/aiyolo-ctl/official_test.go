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
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOfficialEndpointGuards(t *testing.T) {
	s, mux := newTestServer(t, true, "", "", "")
	const path = "/api/v1/models/official-yolov8n"
	const origin = "http://mtbox.local"
	for _, tc := range []struct {
		method, origin, query, body string
		protected                   bool
		want                        int
	}{
		{"POST", origin, "", "", true, 401},
		{"GET", origin, "", "", false, 405},
		{"POST", "", "", "", false, 403},
		{"POST", "https://example.org", "", "", false, 403},
		{"POST", origin, "?url=forbidden", "", false, 400},
		{"POST", origin, "", "{}", false, 400},
	} {
		s.protectWrites = tc.protected
		r := httptest.NewRequest(tc.method, origin+path+tc.query, strings.NewReader(tc.body))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%+v: %d", tc, w.Code)
		}
	}
	if running, jobs := s.converter.ListJobs(); running || len(jobs) != 0 {
		t.Fatal("invalid request scheduled a download")
	}
}
