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
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type credentials struct {
	SaltHex string `json:"salt_hex"`
	HashHex string `json:"hash_hex"`
}

type session struct {
	ExpiresAt time.Time
}

// Manager 负责首次管理员密码配对、加盐哈希校验及内存会话令牌（脱敏不落盘明文）。
type Manager struct {
	mu       sync.Mutex
	credPath string
	cred     *credentials
	sessions map[string]session
}

func NewManager(credPath string) (*Manager, error) {
	m := &Manager{
		credPath: credPath,
		sessions: make(map[string]session),
	}
	data, err := os.ReadFile(credPath)
	if err == nil {
		var c credentials
		if jerr := json.Unmarshal(data, &c); jerr == nil && c.SaltHex != "" && c.HashHex != "" {
			m.cred = &c
		}
	}
	return m, nil
}

func (m *Manager) IsInitialized() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cred != nil
}

func deriveHash(password string, salt []byte) []byte {
	// 轻量纯标准库迭代加盐摘要（板端部署前可升级为 argon2id/scrypt）。
	buf := append(append([]byte{}, salt...), []byte(password)...)
	sum := sha256.Sum256(buf)
	for i := 0; i < 12000; i++ {
		h := sha256.New()
		h.Write(sum[:])
		h.Write(salt)
		copy(sum[:], h.Sum(nil))
	}
	return sum[:]
}

func (m *Manager) SetupPassword(password string) error {
	if len(password) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cred != nil {
		return errors.New("admin password already initialized")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	hash := deriveHash(password, salt)
	c := &credentials{
		SaltHex: hex.EncodeToString(salt),
		HashHex: hex.EncodeToString(hash),
	}
	if err := os.MkdirAll(filepath.Dir(m.credPath), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(m.credPath, raw, 0o600); err != nil {
		return err
	}
	m.cred = c
	return nil
}

func (m *Manager) Login(password string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cred == nil {
		return "", errors.New("not initialized")
	}
	salt, err := hex.DecodeString(m.cred.SaltHex)
	if err != nil {
		return "", err
	}
	want, err := hex.DecodeString(m.cred.HashHex)
	if err != nil {
		return "", err
	}
	got := deriveHash(password, salt)
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return "", errors.New("invalid credentials")
	}
	tokBytes := make([]byte, 24)
	if _, err := rand.Read(tokBytes); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(tokBytes)
	now := time.Now()
	// 定期清理已过期会话，避免 24 小时长期运行后 sessions map 无界增长
	for k, s := range m.sessions {
		if now.After(s.ExpiresAt) {
			delete(m.sessions, k)
		}
	}
	m.sessions[tok] = session{ExpiresAt: now.Add(12 * time.Hour)}
	return tok, nil
}

func (m *Manager) ValidateToken(tok string) bool {
	if tok == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[tok]
	if !ok {
		return false
	}
	if time.Now().After(s.ExpiresAt) {
		delete(m.sessions, tok)
		return false
	}
	return true
}

func (m *Manager) RevokeToken(tok string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, tok)
}

func (m *Manager) ChangePassword(oldPassword, newPassword string) error {
	if len(newPassword) < 8 {
		return errors.New("new password must be at least 8 characters")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cred == nil {
		return errors.New("not initialized")
	}
	salt, err := hex.DecodeString(m.cred.SaltHex)
	if err != nil {
		return err
	}
	want, err := hex.DecodeString(m.cred.HashHex)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(deriveHash(oldPassword, salt), want) != 1 {
		return errors.New("current password is incorrect")
	}
	newSalt := make([]byte, 16)
	if _, err := rand.Read(newSalt); err != nil {
		return err
	}
	c := &credentials{
		SaltHex: hex.EncodeToString(newSalt),
		HashHex: hex.EncodeToString(deriveHash(newPassword, newSalt)),
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(m.credPath, raw, 0o600); err != nil {
		return err
	}
	m.cred = c
	// 修改密码后吊销全部旧会话，强制重新登录
	m.sessions = make(map[string]session)
	return nil
}
