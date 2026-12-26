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
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const officialID = "ultralytics-yolov8n-320-int8"

const officialMirror = "https://gh-proxy.com/https://github.com/ultralytics/assets/releases/download/"

type officialAsset struct {
	url, digest string
	size        int64
}

// Only reviewed release objects are accepted. Never run a user-selected URL as a PyTorch checkpoint.
var officialPT = officialAsset{
	officialMirror + "v8.3.0/yolov8n.pt",
	"f59b3d833e2ff32e194b5bb8e08d211dc7c5bdf144b90d2c8412c47ccfc83b36", 6549796,
}
var officialCOCO = officialAsset{
	officialMirror + "v0.0.0/coco128.zip",
	"61e5e3028863d8ffc3b81d6a514603954889f0edd5e4b44c4ce60b2da99aeb8e", 6983030,
}

func officialRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func (a officialAsset) fetch(client *http.Client, counter io.Writer) ([]byte, error) {
	if !strings.HasPrefix(a.url, officialMirror) {
		return nil, errors.New("模型下载地址不属于指定镜像")
	}
	resp, err := client.Get(a.url)
	// Do not propagate signed redirect URLs into job logs or browser responses.
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("连接超时（%d 秒），请检查 镜像站连接后重试", int(assetTimeout/time.Second))
		}
		return nil, errors.New("下载失败，请检查设备联网、系统时间和 镜像站访问")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载失败（HTTP %d），请稍后重试", resp.StatusCode)
	}
	data, err := io.ReadAll(io.TeeReader(io.LimitReader(resp.Body, a.size+1), counter))
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("下载超时（%d 秒），请检查网络后重试", int(assetTimeout/time.Second))
	}
	if err != nil {
		return nil, errors.New("下载中断，请检查网络后重试")
	}
	if int64(len(data)) < a.size {
		return nil, errors.New("下载不完整，文件小于预期，请重新下载")
	}
	if int64(len(data)) > a.size {
		return nil, errors.New("文件超过预期大小，已停止转换")
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != a.digest {
		return nil, errors.New("文件大小正确，但 SHA-256 校验失败，已停止转换")
	}
	return data, nil
}

func unpackCalibration(raw []byte, dir string) error {
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	count := 0
	for _, f := range z.File {
		if !strings.HasPrefix(f.Name, "coco128/images/train2017/") || !strings.HasSuffix(f.Name, ".jpg") {
			continue
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > 2<<20 || count >= 128 {
			return errors.New("unexpected calibration entry")
		}
		src, err := f.Open()
		if err != nil {
			return err
		}
		image, err := io.ReadAll(io.LimitReader(src, (2<<20)+1))
		src.Close()
		if err != nil || uint64(len(image)) != f.UncompressedSize64 || len(image) == 0 {
			return errors.New("incomplete calibration entry")
		}
		// No archive path is used as a filesystem path.
		if err = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d.jpg", count)), image, 0600); err != nil {
			return err
		}
		count++
	}
	if count != 128 {
		return errors.New("incomplete COCO128")
	}
	return nil
}

func (c *Converter) prepareOfficial(job *ConvertJob, input, dir string) error {
	client := &http.Client{Timeout: assetTimeout, CheckRedirect: officialRedirect}
	pt, err := c.fetchOfficial(job, client, officialPT, "yolov8n.pt", 0, "正在从镜像下载 YOLOv8n 权重")
	if err != nil {
		return fmt.Errorf("YOLOv8n %w", err)
	}
	if err = os.WriteFile(input, pt, 0600); err != nil {
		return errors.New("无法保存权重，请检查存储空间")
	}
	raw, err := c.fetchOfficial(job, client, officialCOCO, "coco128.zip", officialPT.size, "权重已校验，正在下载 COCO128 校准图片")
	if err != nil {
		return fmt.Errorf("COCO128 %w", err)
	}
	c.mu.Lock()
	job.meter = nil
	job.Stage = "unpack"
	job.Message = "下载校验完成，正在解压校准图片"
	c.mu.Unlock()
	if err = unpackCalibration(raw, dir); err != nil {
		return errors.New("准备校准图片失败，请检查存储空间后重试")
	}
	c.mu.Lock()
	job.convertingSince = time.Now()
	c.mu.Unlock()
	c.appendJobLine(job, `{"progress":5,"stage":"verified","message":"下载校验完成，开始在盒子上转换 RKNN"}`)
	return nil
}

func (c *Converter) SubmitOfficial() (*ConvertJob, int, error) {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return nil, http.StatusConflict, errors.New("已有模型转换任务正在运行")
	}
	c.running = true
	c.mu.Unlock()
	if _, exists := c.store.Find(officialID); exists {
		c.releaseRunning()
		return nil, http.StatusConflict, errors.New("模型库中已有同名模型，请先检查已安装模型")
	}
	dir, err := os.MkdirTemp(c.store.Dir(), ".official-")
	if err != nil {
		c.releaseRunning()
		return nil, http.StatusInternalServerError, errors.New("无法创建转换目录，请检查存储空间")
	}
	req := ConvertRequest{officialYOLOv8n: true, Filename: "yolov8n.pt", ModelID: officialID,
		Name: "YOLOv8n · COCO 80 类 · 320 INT8", Arch: "yolov8", Precision: "int8", Size: 320,
		ColorOrder: "RGB", Layout: "auto", CalibrationLabel: "COCO128"}
	job := &ConvertJob{JobID: "conv-" + randomHex(6), ModelID: req.ModelID, Filename: req.Filename,
		Arch: req.Arch, Precision: req.Precision, Size: req.Size, Status: "running", Stage: "download",
		Message: "正在从 Ultralytics 官方仓库下载 YOLOv8n…", Logs: []string{}, CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	return c.enqueue(job, dir, filepath.Join(dir, req.Filename), req)
}
