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

package auth

import (
	"path/filepath"
	"testing"
)

func TestSetupLoginChangePassword(t *testing.T) {
	m, err := NewManager(filepath.Join(t.TempDir(), "cred.json"))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	if err := m.SetupPassword("InitPass!123"); err != nil {
		t.Fatalf("SetupPassword: %v", err)
	}
	tok, err := m.Login("InitPass!123")
	if err != nil || !m.ValidateToken(tok) {
		t.Fatalf("expected valid session token")
	}
	if err := m.ChangePassword("InitPass!123", "NewPass!456"); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if m.ValidateToken(tok) {
		t.Fatalf("old token should be invalidated after password change")
	}
	if _, err := m.Login("NewPass!456"); err != nil {
		t.Fatalf("expected login with new password")
	}
}
