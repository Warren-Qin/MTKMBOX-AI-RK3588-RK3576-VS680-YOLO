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

// Socket-activated broker. Only the control service group can reach its Unix socket.
// No request supplies a path, account, service name, shell fragment or command line.
package main

import (
	"aiyolo/control-api/internal/sshaccess"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	dir        = "/var/lib/mtbox-ssh"
	authorized = dir + "/authorized_keys"
	service    = "mtbox-sshd.service"
	options    = "restrict,pty "
)

func unit(action string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/systemctl", action, service).Run() == nil
}
func run() bool {
	var req sshaccess.Command
	if json.NewDecoder(io.LimitReader(os.Stdin, 1024)).Decode(&req) != nil {
		return false
	}
	lock, err := os.OpenFile(dir+"/lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return false
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return false
	}
	pub, err := os.ReadFile(dir + "/host.pub")
	if err != nil {
		return false
	}
	host, _ := sshaccess.Public(strings.TrimSpace(string(pub)))
	if host == "" {
		return false
	}
	// An application-only OTA on older images keeps the old broker and ordinary SSH.
	state := sshaccess.State{Host: host, PairedSudo: true}
	switch req.Op {
	case "enable":
		key, fp := sshaccess.Public(req.Key)
		if key == "" || key != req.Key {
			return false
		}
		tmp, err := os.CreateTemp(dir, ".key-")
		if err != nil {
			return false
		}
		defer os.Remove(tmp.Name())
		_, err = tmp.WriteString(options + key + "\n")
		if err != nil || tmp.Chmod(0644) != nil || tmp.Sync() != nil || tmp.Close() != nil {
			return false
		}
		if os.Link(tmp.Name(), authorized) != nil {
			return false
		}
		if !unit("restart") {
			os.Remove(authorized)
			unit("stop")
			return false
		}
		state.Fingerprint = fp
		state.Enabled = true
	case "disable":
		if err := os.Remove(authorized); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
		if !unit("stop") {
			return false
		}
	case "status":
		b, err := os.ReadFile(authorized)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false
		}
		if err == nil {
			_, state.Fingerprint = sshaccess.Public(strings.TrimPrefix(strings.TrimSpace(string(b)), options))
			if state.Fingerprint == "" {
				return false
			}
		}
		state.Enabled = unit("is-active")
	default:
		return false
	}
	return json.NewEncoder(os.Stdout).Encode(state) == nil
}
func main() {
	if !run() {
		os.Exit(1)
	}
}
