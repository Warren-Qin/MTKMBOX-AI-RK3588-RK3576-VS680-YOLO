//go:build linux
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


package sysinfo

import (
	"math"
	"syscall"
)

func sampleRootDiskGB() (*float64, *float64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil || st.Blocks == 0 || st.Bsize <= 0 {
		return nil, nil
	}
	bsize := uint64(st.Bsize)
	totalBytes := st.Blocks * bsize
	freeBytes := st.Bfree * bsize
	var usedBytes uint64
	if totalBytes > freeBytes {
		usedBytes = totalBytes - freeBytes
	}
	const gib = 1024.0 * 1024.0 * 1024.0
	tGB := math.Round((float64(totalBytes)/gib)*10.0) / 10.0
	uGB := math.Round((float64(usedBytes)/gib)*10.0) / 10.0
	return &uGB, &tGB
}
