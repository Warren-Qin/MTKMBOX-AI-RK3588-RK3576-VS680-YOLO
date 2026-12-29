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

#pragma once

#include <cstdint>
#include <functional>
#include <memory>
#include <optional>
#include <span>
#include <string>
#include <vector>

namespace aiyolo::vision {

enum class PixelFormat {
    Unknown,
    NV12,
    NV16,
    NV24,
    BGR3,
    RGB3,
    YUYV,
};

// SDR matrix and range from V4L2 G_FMT. Only the display conversion consumes
// this metadata; changing the loop-out switch must not change model inputs.
enum class YuvMatrix { Bt601, Bt709, Bt2020 };

enum class PreprocessPath {
    RgaDmabuf,
    RgaCopy,
    CpuRef,
    Simulated,
};

struct RoiConfig {
    bool full_frame = true;
    double x = 0.0;
    double y = 0.0;
    double width = 1.0;
    double height = 1.0;
    bool center_px = false;  // 固定像素居中裁剪（如 320x320，切分辨率时自动重算左上角）
    int pixel_width = 320;
    int pixel_height = 320;
};

struct RoiRect {
    int x = 0;
    int y = 0;
    int width = 0;
    int height = 0;
};

struct LetterboxTransform {
    int input_width = 640;
    int input_height = 640;
    double scale = 1.0;
    double pad_x = 0.0;
    double pad_y = 0.0;
};

struct DetectionBox {
    float x1 = 0.0F;
    float y1 = 0.0F;
    float x2 = 0.0F;
    float y2 = 0.0F;
    float score = 0.0F;
    int class_id = 0;
    std::string class_name;
    std::int64_t track_id = -1;
    float appearance_sim = -1.0F;  // [0, 1]，-1 表示未启用外观特征
    bool is_locked_target = false;
    bool is_predicted = false;     // true 表示遮挡外推预测框（COASTING）
};

struct StageTimingsMs {
    double capture_wait_ms = 0.0;
    double queue_wait_ms = 0.0;
    double preprocess_ms = 0.0;
    double infer_ms = 0.0;
    double postprocess_ms = 0.0;
    double board_total_ms = 0.0;
};

struct VideoFrame {
    std::uint64_t frame_id = 0;
    std::uint64_t signal_generation = 0;
    std::uint64_t driver_sequence = 0;
    std::uint64_t monotonic_ts_ns = 0;
    int width = 0;
    int height = 0;
    int bytes_per_line = 0;
    PixelFormat format = PixelFormat::Unknown;
    int dmabuf_fd = -1;
    // R04: 仅当 has_dmabuf_lease == true 且 buffer_lease 存活时允许零拷贝读取 dmabuf_fd
    bool has_dmabuf_lease = false;
    std::shared_ptr<void> buffer_lease;
    // 若运行期 RGA 失败或预览/外观需要 CPU 像素，可在租约存活期间按需拷贝原始 mmap 像素
    std::function<bool(std::vector<std::uint8_t>&)> materialize_cpu;
    std::vector<std::uint8_t> data;
    bool simulated = false;

    // The mapping owns the address range. The V4L2 lease prevents reuse by the driver.
    std::shared_ptr<const std::uint8_t> mapped_plane;
    std::size_t mapped_bytes = 0;
    // Capture buffers without PRIME export are already copied once. Share this
    // immutable allocation between the display worker and the inference pool.
    std::shared_ptr<const std::vector<std::uint8_t>> shared_pixels;
    bool contiguous = true;
    YuvMatrix display_matrix = YuvMatrix::Bt601;
    bool display_full_range = false;

    std::span<const std::uint8_t> cpu_pixels() const {
        if (!data.empty()) return data;
        if (shared_pixels) return *shared_pixels;
        if (!has_dmabuf_lease || !buffer_lease || !mapped_plane) return {};
        return {mapped_plane.get(), mapped_bytes};
    }
};

struct DetectionFrame {
    std::uint64_t frame_id = 0;
    std::uint64_t signal_generation = 0;
    std::uint64_t monotonic_ts_ns = 0;
    bool simulated = false;
    std::string vision_instance_id;
    int source_width = 0;
    int source_height = 0;
    std::string model_id;
    std::string model_sha256;
    std::string model_manifest_sha256;
    PreprocessPath preprocess_path = PreprocessPath::CpuRef;
    RoiRect roi_px;
    LetterboxTransform letterbox;
    std::vector<DetectionBox> boxes;
    StageTimingsMs timings_ms;
    std::uint64_t roi_changed_ns = 0;
};

struct RuntimeCounters {
    std::uint64_t captured_frames = 0;
    std::uint64_t driver_dropped_frames = 0;
    std::uint64_t infer_skipped_stale_frames = 0;
    std::uint64_t inferred_frames = 0;
    std::uint64_t infer_errors = 0;
    std::uint64_t preview_dropped_frames = 0;
    std::uint64_t signal_generation = 0;
};

}  // namespace aiyolo::vision
