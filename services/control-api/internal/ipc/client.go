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

package ipc

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"
)

// QueryJSON 向本地受限 Unix Domain Socket 发送单行指令并解析返回的 JSON 对象。
func QueryJSON(socketPath, cmd string, timeout time.Duration) (map[string]any, error) {
	var out map[string]any
	if err := QueryInto(socketPath, cmd, timeout, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// QueryInto decodes directly into the caller's type, preserving integer timestamps
// and avoiding a map and a second JSON round trip for every capture.
func QueryInto(socketPath, cmd string, timeout time.Duration, out any) error {
	if strings.TrimSpace(socketPath) == "" {
		return errors.New("socket path is empty")
	}
	if timeout <= 0 {
		timeout = 400 * time.Millisecond
	}
	conn, err := net.DialTimeout("unix", socketPath, timeout)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	if _, err := conn.Write([]byte(strings.TrimSpace(cmd) + "\n")); err != nil {
		return err
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return err
	}
	return json.Unmarshal(line, out)
}

// SendCommand 向本地 Unix Domain Socket 发送控制指令并忽略响应正文（用于热重载通知）。
func SendCommand(socketPath, cmd string, timeout time.Duration) error {
	_, err := QueryJSON(socketPath, cmd, timeout)
	return err
}
