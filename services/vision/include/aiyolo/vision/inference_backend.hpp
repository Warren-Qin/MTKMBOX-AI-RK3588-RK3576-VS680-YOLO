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

#include <cstddef>
#include <cstdint>
#include <memory>
#include <string>
#include <vector>

#include "aiyolo/vision/types.hpp"

namespace aiyolo::vision {

enum class NpuCoreMode {
    Auto,
    Core0,
    Core1,
    Core2,
    Core01,
    Core012,
};

struct TensorShapeInfo {
    std::vector<int> dims;
    bool is_nhwc = true;
    bool is_int8 = false;
    float scale = 0.0F;
    int zp = 0;
    std::size_t size_bytes = 0;
};

struct ModelSpec {
    std::string id;
    std::string model_path;
    std::string sha256;
    std::string manifest_sha256;
    int input_width = 640;
    int input_height = 640;
    std::string color_order = "RGB";
    std::string output_layout = "yolov8_dfl_3branch";
    std::string decoder_version = "yolov8_dfl_v1";
    std::vector<std::string> classes;
    std::vector<std::vector<float>> anchors;         // 仅 yolov5_anchor_3branch 可选自定义锚框 [[w0,h0,...], ...]
    NpuCoreMode npu_core_mode = NpuCoreMode::Core0;  // YOLOv8n/YOLO26n 低延迟默认建议先对比 Core0 与 Core012
    bool native_int8_postprocess = true;             // want_float=0 + 阈值预量化剪枝
};

struct InferenceParams {
    float conf_threshold = 0.25F;
    float nms_iou_threshold = 0.45F;
    int max_detections = 100;
    bool use_rga = true;  // R04: 显式控制推理阶段是否允许走 RGA DMA-BUF 零拷贝
    RoiConfig roi;
    std::vector<int> enabled_class_ids;
};

// R06: 核对模型清单与真实 RKNN 输入/输出张量属性（宽高、通道、输出路数、布局、全路 INT8 量化参数），不一致立即拒绝加载。
bool validate_rknn_tensor_contract(
    const ModelSpec& spec,
    const TensorShapeInfo& input,
    const std::vector<TensorShapeInfo>& outputs,
    bool& out_all_i8_ready,
    std::string& err);

class IInferenceBackend {
public:
    virtual ~IInferenceBackend() = default;
    virtual bool load(const ModelSpec& spec, std::string& err) = 0;
    virtual void unload() = 0;
    virtual bool infer(const VideoFrame& frame, const InferenceParams& params, DetectionFrame& out, std::string& err) = 0;
    virtual std::string backend_name() const = 0;
    virtual NpuCoreMode actual_core_mask() const { return NpuCoreMode::Auto; }
    virtual bool core_mask_applied() const { return false; }
};

std::string npu_core_mode_to_string(NpuCoreMode mode);

std::unique_ptr<IInferenceBackend> create_rknn_inference_backend();

}  // namespace aiyolo::vision
