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

// Package sshaccess defines the deliberately small local SSH provisioning protocol.
package sshaccess

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"time"
)

const Socket = "/run/mtbox-access.sock"

type Command struct {
	Op  string
	Key string
}
type State struct {
	PairedSudo  bool   `json:"paired_sudo"`
	Host        string `json:"host_key"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Enabled     bool   `json:"enabled"`
}

// Accept exactly an OpenSSH Ed25519 wire blob, never options or extra lines.
// Usernames and hostnames in trailing comments are discarded.
func Public(raw string) (string, string) {
	if len(raw) > 512 || strings.ContainsAny(raw, "\r\n\x00") {
		return "", ""
	}
	parts := strings.Fields(raw)
	if len(parts) < 2 || parts[0] != "ssh-ed25519" {
		return "", ""
	}
	data, err := base64.StdEncoding.Strict().DecodeString(parts[1])
	if err != nil || len(data) != 51 || !bytes.Equal(data[:19], []byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20")) {
		return "", ""
	}
	h := sha256.Sum256(data)
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(data), "SHA256:" + base64.RawStdEncoding.EncodeToString(h[:])
}

func Call(cmd Command) (s State, err error) {
	conn, err := net.DialTimeout("unix", Socket, time.Second)
	if err != nil {
		return s, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(18 * time.Second))
	if err = json.NewEncoder(conn).Encode(cmd); err != nil {
		return s, err
	}
	if err = json.NewDecoder(io.LimitReader(conn, 2048)).Decode(&s); err != nil {
		return s, err
	}
	if key, _ := Public(s.Host); key == "" || key != s.Host {
		return State{}, errors.New("invalid host identity")
	}
	return s, nil
}
