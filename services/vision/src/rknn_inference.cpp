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

#include "aiyolo/vision/inference_backend.hpp"

#include <algorithm>
#include <chrono>
#include <cmath>
#include <cstring>
#include <fstream>
#include <sstream>
#include <vector>

#include "aiyolo/vision/coord_mapper.hpp"
#include "aiyolo/vision/preprocess.hpp"
#include "aiyolo/vision/yolov8_decoder.hpp"

#ifdef AIYOLO_WITH_RKNN
#include "rknn_api.h"
#endif
#ifdef AIYOLO_WITH_RGA
#include "im2d.h"
#include "rga.h"
#endif

namespace aiyolo::vision {

std::string npu_core_mode_to_string(NpuCoreMode mode) {
    switch (mode) {
        case NpuCoreMode::Core0: return "core0";
        case NpuCoreMode::Core1: return "core1";
        case NpuCoreMode::Core2: return "core2";
        case NpuCoreMode::Core01: return "core0_1";
        case NpuCoreMode::Core012: return "core0_1_2";
        case NpuCoreMode::Auto: return "auto";
    }
    return "auto";
}

namespace {

bool calc_tensor_elems_safe(const std::vector<int>& dims, std::size_t& out_elems) {
    if (dims.empty()) return false;
    std::size_t total = 1;
    for (int d : dims) {
        if (d <= 0) return false;
        const std::size_t ud = static_cast<std::size_t>(d);
        if (total > (static_cast<std::size_t>(-1) / ud)) return false;
        total *= ud;
    }
    out_elems = total;
    return true;
}

bool check_tensor_bytes_min(const TensorShapeInfo& t, const std::string& label, std::string& err) {
    std::size_t elems = 0;
    if (!calc_tensor_elems_safe(t.dims, elems)) {
        err = label + " has invalid non-positive or overflowing dims";
        return false;
    }
    // 任意张量元素至少占 1 字节；size_bytes 小于元素总数时加载期即拒绝，避免运行时越界或错误声明
    if (t.size_bytes < elems) {
        std::ostringstream oss;
        oss << label << " size_bytes (" << t.size_bytes << ") < minimum required elements (" << elems << ")";
        err = oss.str();
        return false;
    }
    return true;
}

}  // namespace

bool validate_rknn_tensor_contract(
    const ModelSpec& spec,
    const TensorShapeInfo& input,
    const std::vector<TensorShapeInfo>& outputs,
    bool& out_all_i8_ready,
    std::string& err) {
    out_all_i8_ready = false;

    if (spec.classes.empty()) {
        err = "model spec classes list is empty";
        return false;
    }
    if (spec.input_width <= 0 || spec.input_height <= 0) {
        err = "model spec input dimensions must be positive";
        return false;
    }
    // R06: 严格限定单输入 4D 且单批次 (batch == 1)
    if (input.dims.size() != 4) {
        err = "RKNN input tensor rank must be exactly 4, got " + std::to_string(input.dims.size());
        return false;
    }
    if (input.dims[0] != 1) {
        err = "RKNN input tensor batch must be 1, got " + std::to_string(input.dims[0]);
        return false;
    }
    if (!check_tensor_bytes_min(input, "RKNN input tensor", err)) {
        return false;
    }
    const int in_h = input.is_nhwc ? input.dims[1] : input.dims[2];
    const int in_w = input.is_nhwc ? input.dims[2] : input.dims[3];
    const int in_c = input.is_nhwc ? input.dims[3] : input.dims[1];
    if (in_w != spec.input_width || in_h != spec.input_height || in_c != 3) {
        std::ostringstream oss;
        oss << "RKNN input tensor mismatch: model expects " << in_w << "x" << in_h << "x" << in_c
            << " but manifest specifies " << spec.input_width << "x" << spec.input_height << "x3";
        err = oss.str();
        return false;
    }

    const int num_cls = static_cast<int>(spec.classes.size());
    const int strides[3] = {8, 16, 32};

    auto check_4d_nchw_output = [&](const TensorShapeInfo& t, const std::string& label, int expect_c, int expect_h, int expect_w) -> bool {
        if (t.dims.size() != 4) {
            err = label + " tensor rank must be exactly 4, got " + std::to_string(t.dims.size());
            return false;
        }
        if (t.dims[0] != 1) {
            err = label + " tensor batch must be 1, got " + std::to_string(t.dims[0]);
            return false;
        }
        if (t.is_nhwc) {
            err = label + " tensor axis layout must be NCHW, got NHWC";
            return false;
        }
        if (t.dims[1] != expect_c || t.dims[2] != expect_h || t.dims[3] != expect_w) {
            std::ostringstream oss;
            oss << label << " tensor mismatch: got ["
                << t.dims[0] << "," << t.dims[1] << "," << t.dims[2] << "," << t.dims[3]
                << "] expected [1," << expect_c << "," << expect_h << "," << expect_w << "]";
            err = oss.str();
            return false;
        }
        return check_tensor_bytes_min(t, label, err);
    };

    auto check_3branch = [&](int step, int expect_box_ch) -> bool {
        const std::size_t need_out = static_cast<std::size_t>(3 * step);
        if (outputs.size() != need_out) {
            std::ostringstream oss;
            oss << "layout " << spec.output_layout << " requires exactly " << need_out
                << " outputs, got " << outputs.size();
            err = oss.str();
            return false;
        }
        bool all_i8 = true;
        for (int b = 0; b < 3; ++b) {
            const auto& box_t = outputs[static_cast<std::size_t>(b * step)];
            const auto& cls_t = outputs[static_cast<std::size_t>(b * step + 1)];
            const int expect_gh = spec.input_height / strides[b];
            const int expect_gw = spec.input_width / strides[b];
            if (expect_gh <= 0 || expect_gw <= 0) {
                err = "invalid input dimensions for 3-branch stride " + std::to_string(strides[b]);
                return false;
            }
            if (!check_4d_nchw_output(box_t, "branch " + std::to_string(b) + " box", expect_box_ch, expect_gh, expect_gw)) {
                return false;
            }
            if (!check_4d_nchw_output(cls_t, "branch " + std::to_string(b) + " cls", num_cls, expect_gh, expect_gw)) {
                return false;
            }
            if (!box_t.is_int8 || box_t.scale <= 0.0F || !cls_t.is_int8 || cls_t.scale <= 0.0F) {
                all_i8 = false;
            }
            if (step == 3) {
                const auto& sum_t = outputs[static_cast<std::size_t>(b * step + 2)];
                if (!check_4d_nchw_output(sum_t, "branch " + std::to_string(b) + " score_sum", 1, expect_gh, expect_gw)) {
                    return false;
                }
                if (!sum_t.is_int8 || sum_t.scale <= 0.0F) {
                    all_i8 = false;
                }
            }
        }
        out_all_i8_ready = all_i8;
        return true;
    };

    if (spec.output_layout == "yolov8_dfl_3branch") {
        return check_3branch(2, 64);
    }
    if (spec.output_layout == "yolov8_dfl_3branch_score_sum") {
        return check_3branch(3, 64);
    }
    if (spec.output_layout == "yolo26_direct_3branch") {
        return check_3branch(2, 4);
    }
    if (spec.output_layout == "yolo26_direct_3branch_score_sum") {
        return check_3branch(3, 4);
    }
    if (spec.output_layout == "yolov8_xywh_cls_flat") {
        if (outputs.size() != 1) {
            err = "yolov8_xywh_cls_flat requires exactly 1 output tensor, got " + std::to_string(outputs.size());
            return false;
        }
        const auto& d = outputs[0].dims;
        if (d.size() != 2 && d.size() != 3) {
            err = "yolov8_xywh_cls_flat output rank must be 2 or 3, got " + std::to_string(d.size());
            return false;
        }
        if (d.size() == 3 && d[0] != 1) {
            err = "yolov8_xywh_cls_flat batch must be 1, got " + std::to_string(d[0]);
            return false;
        }
        if (outputs[0].is_nhwc) {
            err = "yolov8_xywh_cls_flat output layout must not be NHWC";
            return false;
        }
        if (!check_tensor_bytes_min(outputs[0], "yolov8_xywh_cls_flat output", err)) {
            return false;
        }
        const int d1 = (d.size() == 3) ? d[1] : d[0];
        const int d2 = (d.size() == 3) ? d[2] : d[1];
        const int expect_ch = 4 + num_cls;
        if (d1 != expect_ch && d2 != expect_ch) {
            err = "yolov8_xywh_cls_flat channel mismatch: expected 4+classes=" + std::to_string(expect_ch);
            return false;
        }
        return true;
    }
    if (spec.output_layout == "yolov5_xywh_obj_cls_flat") {
        if (outputs.size() != 1) {
            err = "yolov5_xywh_obj_cls_flat requires exactly 1 output tensor, got " + std::to_string(outputs.size());
            return false;
        }
        const auto& d = outputs[0].dims;
        if (d.size() != 2 && d.size() != 3) {
            err = "yolov5_xywh_obj_cls_flat output rank must be 2 or 3, got " + std::to_string(d.size());
            return false;
        }
        if (d.size() == 3 && d[0] != 1) {
            err = "yolov5_xywh_obj_cls_flat batch must be 1, got " + std::to_string(d[0]);
            return false;
        }
        if (outputs[0].is_nhwc) {
            err = "yolov5_xywh_obj_cls_flat output layout must not be NHWC";
            return false;
        }
        if (!check_tensor_bytes_min(outputs[0], "yolov5_xywh_obj_cls_flat output", err)) {
            return false;
        }
        const int d2 = (d.size() == 3) ? d[2] : d[1];
        const int expect_ch = 5 + num_cls;
        if (d2 != expect_ch) {
            err = "yolov5_xywh_obj_cls_flat channel mismatch: expected 5+classes=" + std::to_string(expect_ch);
            return false;
        }
        return true;
    }
    if (spec.output_layout == "yolov5_anchor_3branch") {
        if (outputs.size() != 3) {
            err = "yolov5_anchor_3branch requires exactly 3 outputs, got " + std::to_string(outputs.size());
            return false;
        }
        const int anchor_pairs = (!spec.anchors.empty() && spec.anchors.size() >= 3 && !spec.anchors[0].empty())
                                     ? static_cast<int>(spec.anchors[0].size() / 2)
                                     : 3;
        const int expect_ch = anchor_pairs * (5 + num_cls);
        for (int b = 0; b < 3; ++b) {
            const auto& t = outputs[static_cast<std::size_t>(b)];
            const int expect_gh = spec.input_height / strides[b];
            const int expect_gw = spec.input_width / strides[b];
            if (!check_4d_nchw_output(t, "yolov5_anchor_3branch branch " + std::to_string(b), expect_ch, expect_gh, expect_gw)) {
                return false;
            }
        }
        return true;
    }
    if (spec.output_layout == "yolo26_end2end_xyxy") {
        if (outputs.size() != 1) {
            err = "yolo26_end2end_xyxy requires exactly 1 output tensor, got " + std::to_string(outputs.size());
            return false;
        }
        const auto& d = outputs[0].dims;
        if (d.size() != 2 && d.size() != 3) {
            err = "yolo26_end2end_xyxy output rank must be 2 or 3, got " + std::to_string(d.size());
            return false;
        }
        if (d.size() == 3 && d[0] != 1) {
            err = "yolo26_end2end_xyxy batch must be 1, got " + std::to_string(d[0]);
            return false;
        }
        if (outputs[0].is_nhwc) {
            err = "yolo26_end2end_xyxy output layout must not be NHWC";
            return false;
        }
        if (!check_tensor_bytes_min(outputs[0], "yolo26_end2end_xyxy output", err)) {
            return false;
        }
        const int last_dim = d.back();
        if (last_dim != 6) {
            err = "yolo26_end2end_xyxy expects trailing dim 6, got " + std::to_string(last_dim);
            return false;
        }
        return true;
    }

    err = "unsupported output_layout: " + spec.output_layout;
    return false;
}

namespace {

#ifdef AIYOLO_WITH_RKNN
double elapsed_ms(std::chrono::steady_clock::time_point a, std::chrono::steady_clock::time_point b) {
    return std::chrono::duration<double, std::milli>(b - a).count();
}

TensorShapeInfo to_shape_info(const rknn_tensor_attr& attr) {
    TensorShapeInfo info;
    info.dims.reserve(attr.n_dims);
    for (uint32_t i = 0; i < attr.n_dims; ++i) {
        info.dims.push_back(static_cast<int>(attr.dims[i]));
    }
    info.is_nhwc = (attr.fmt == RKNN_TENSOR_NHWC);
    info.is_int8 = (attr.type == RKNN_TENSOR_INT8);
    info.scale = attr.scale;
    info.zp = attr.zp;
    info.size_bytes = attr.size;
    return info;
}

std::size_t expected_tensor_elems(const rknn_tensor_attr& attr) {
    if (attr.n_dims == 0) return 0;
    std::size_t elems = 1;
    for (uint32_t i = 0; i < attr.n_dims; ++i) {
        elems *= static_cast<std::size_t>(attr.dims[i]);
    }
    return elems;
}

class RknnRuntimeBackend final : public IInferenceBackend {
public:
    ~RknnRuntimeBackend() override { unload(); }

    bool load(const ModelSpec& spec, std::string& err) override {
        unload();
        std::ifstream ifs(spec.model_path, std::ios::binary | std::ios::ate);
        if (!ifs.is_open()) {
            err = "Failed to open RKNN model file: " + spec.model_path;
            return false;
        }
        const auto size = ifs.tellg();
        if (size <= 0) {
            err = "Empty RKNN model file: " + spec.model_path;
            return false;
        }
        std::vector<char> model_buf(static_cast<std::size_t>(size));
        ifs.seekg(0, std::ios::beg);
        ifs.read(model_buf.data(), size);

        int ret = rknn_init(&ctx_, model_buf.data(), static_cast<uint32_t>(model_buf.size()), 0, nullptr);
        if (ret < 0) {
            err = "rknn_init failed with code " + std::to_string(ret);
            ctx_ = 0;
            return false;
        }

        // R12: 核绑定策略（支持单核 / 双核 / 三核 / 自动），严格检查 rknn_set_core_mask 返回值并记录真实生效状态
        rknn_core_mask mask = RKNN_NPU_CORE_AUTO;
        switch (spec.npu_core_mode) {
            case NpuCoreMode::Core0: mask = RKNN_NPU_CORE_0; break;
            case NpuCoreMode::Core1: mask = RKNN_NPU_CORE_1; break;
            case NpuCoreMode::Core2: mask = RKNN_NPU_CORE_2; break;
            case NpuCoreMode::Core01: mask = RKNN_NPU_CORE_0_1; break;
            case NpuCoreMode::Core012: mask = RKNN_NPU_CORE_0_1_2; break;
            case NpuCoreMode::Auto: mask = RKNN_NPU_CORE_AUTO; break;
        }
        if (rknn_set_core_mask(ctx_, mask) == 0) {
            actual_core_mode_ = spec.npu_core_mode;
            core_mask_applied_ = true;
        } else {
            actual_core_mode_ = NpuCoreMode::Auto;
            core_mask_applied_ = false;
        }

        ret = rknn_query(ctx_, RKNN_QUERY_IN_OUT_NUM, &io_num_, sizeof(io_num_));
        if (ret < 0 || io_num_.n_input != 1 || io_num_.n_output < 1) {
            err = "rknn_query(IN_OUT_NUM) failed or unsupported IO count (require n_input == 1, n_output >= 1)";
            unload();
            return false;
        }

        in_attr_ = {};
        in_attr_.index = 0;
        if (rknn_query(ctx_, RKNN_QUERY_INPUT_ATTR, &in_attr_, sizeof(in_attr_)) < 0) {
            err = "rknn_query(INPUT_ATTR) failed";
            unload();
            return false;
        }

        out_attrs_.resize(io_num_.n_output);
        std::vector<TensorShapeInfo> out_shapes;
        out_shapes.reserve(io_num_.n_output);
        for (uint32_t i = 0; i < io_num_.n_output; ++i) {
            out_attrs_[i] = {};
            out_attrs_[i].index = i;
            ret = rknn_query(ctx_, RKNN_QUERY_OUTPUT_ATTR, &out_attrs_[i], sizeof(rknn_tensor_attr));
            if (ret < 0) {
                err = "rknn_query(OUTPUT_ATTR) failed for index " + std::to_string(i);
                unload();
                return false;
            }
            out_shapes.push_back(to_shape_info(out_attrs_[i]));
        }

        // R06: 严格核对真实输入/输出张量与 manifest 一致性，不一致立即拒绝加载
        bool all_i8 = false;
        if (!validate_rknn_tensor_contract(spec, to_shape_info(in_attr_), out_shapes, all_i8, err)) {
            unload();
            return false;
        }
        all_outputs_i8_ready_ = all_i8;

        in_attr_.type = RKNN_TENSOR_UINT8;
        in_attr_.fmt = RKNN_TENSOR_NHWC;
#ifdef AIYOLO_WITH_RGA
        const uint32_t req_mem = (in_attr_.size_with_stride > 0) ? in_attr_.size_with_stride : in_attr_.size;
        // Only bind a packed NHWC buffer. A padded tensor must use rknn_inputs_set.
        const auto packed_size = static_cast<uint64_t>(spec.input_width) * spec.input_height * 3U;
        if ((in_attr_.w_stride == 0 || in_attr_.w_stride == static_cast<uint32_t>(spec.input_width)) &&
            req_mem >= packed_size) {
            in_attr_.h_stride = 0;
            input_mem_ = rknn_create_mem(ctx_, req_mem);
        }
        if (input_mem_ != nullptr) {
            if (input_mem_->fd >= 0 && input_mem_->offset == 0 && input_mem_->virt_addr != nullptr &&
                input_mem_->size >= packed_size &&
                rknn_set_io_mem(ctx_, input_mem_, &in_attr_) == 0) {
                zero_copy_input_ready_ = true;
            } else {
                rknn_destroy_mem(ctx_, input_mem_);
                input_mem_ = nullptr;
            }
        }
#endif
        outputs_buf_.resize(io_num_.n_output);
        spec_ = spec;
        loaded_ = true;
        return true;
    }

    void unload() override {
        if (ctx_ != 0) {
            if (input_mem_ != nullptr) {
                rknn_destroy_mem(ctx_, input_mem_);
                input_mem_ = nullptr;
            }
            rknn_destroy(ctx_);
            ctx_ = 0;
        }
        zero_copy_input_ready_ = false;
        all_outputs_i8_ready_ = false;
        core_mask_applied_ = false;
        actual_core_mode_ = NpuCoreMode::Auto;
        out_attrs_.clear();
        outputs_buf_.clear();
        loaded_ = false;
    }

    bool infer(const VideoFrame& frame, const InferenceParams& params, DetectionFrame& out, std::string& err) override {
        if (!loaded_) {
            err = "RKNN model is not loaded";
            return false;
        }
        const auto t0 = std::chrono::steady_clock::now();
        PreprocessPath used_path = PreprocessPath::CpuRef;
        RoiRect roi_px = compute_roi_px(frame.width, frame.height, params.roi);
        LetterboxTransform lb = compute_letterbox(roi_px.width, roi_px.height, spec_.input_width, spec_.input_height);

        bool ran_rga = false;
#ifdef AIYOLO_WITH_RGA
        // R04 + PC HDMI BGR3/RGB3/NV16 零拷贝：严格核验租约、像素 stride（非字节 stride）与对齐后执行 RGA；
        // 任何格式/对齐/硬件调用不满足时，在租约存活期间物化 CPU 像素无缝回退 preprocess_cpu_reference。
        if (params.use_rga && zero_copy_input_ready_ && frame.has_dmabuf_lease && frame.dmabuf_fd >= 0) {
            int rga_src_fmt = 0;
            bool fmt_ok = true;
            switch (frame.format) {
                case PixelFormat::NV12:
                    rga_src_fmt = RK_FORMAT_YCbCr_420_SP;
                    break;
                case PixelFormat::BGR3:
                    rga_src_fmt = RK_FORMAT_BGR_888;
                    break;
                case PixelFormat::RGB3:
                    rga_src_fmt = RK_FORMAT_RGB_888;
                    break;
                case PixelFormat::NV16:
                    rga_src_fmt = RK_FORMAT_YCbCr_422_SP;
                    break;
                default:
                    fmt_ok = false;
                    break;
            }
            RgaSourceLayout rga_layout;
            if (fmt_ok && compute_rga_source_layout(
                              frame.format, frame.width, frame.height, frame.bytes_per_line, roi_px, rga_layout)) {
                const int dst_fmt = (spec_.color_order == "BGR") ? RK_FORMAT_BGR_888 : RK_FORMAT_RGB_888;
                rga_buffer_t src = wrapbuffer_fd(
                    frame.dmabuf_fd, frame.width, frame.height, rga_src_fmt, rga_layout.wstride_px, rga_layout.hstride_px);
                rga_buffer_t dst = wrapbuffer_fd(
                    input_mem_->fd, spec_.input_width, spec_.input_height, dst_fmt, spec_.input_width, spec_.input_height);
                im_rect srect{roi_px.x, roi_px.y, roi_px.width, roi_px.height};
                const int new_w = std::max(1, static_cast<int>(std::llround(static_cast<double>(roi_px.width) * lb.scale)));
                const int new_h = std::max(1, static_cast<int>(std::llround(static_cast<double>(roi_px.height) * lb.scale)));
                im_rect drect{static_cast<int>(std::floor(lb.pad_x)), static_cast<int>(std::floor(lb.pad_y)), new_w, new_h};
                // 320x320 等尺寸居中裁剪完全覆盖目标张量时跳过冗余 imfill 清屏，节省一次 RGA 提交
                const bool full_dst_covered = (drect.x == 0 && drect.y == 0 &&
                                               drect.width == spec_.input_width &&
                                               drect.height == spec_.input_height);
                const im_rect full_rect{0, 0, spec_.input_width, spec_.input_height};
                const bool fill_ok = full_dst_covered ||
                    (imfill(dst, full_rect, 0x00727272) == IM_STATUS_SUCCESS);
                if (fill_ok && improcess(src, dst, {}, srect, drect, {}, IM_SYNC) == IM_STATUS_SUCCESS) {
                    ran_rga = true;
                    used_path = PreprocessPath::RgaDmabuf;
                }
            }
        }
#endif
        if (!ran_rga) {
            // R04: 若走 CPU 回退但帧采用零拷贝租约尚未物化 CPU 像素，在租约存活期间按需拷贝 mmap 像素
            const VideoFrame* cpu_src = &frame;
            VideoFrame materialized;
            if (frame.cpu_pixels().empty() && frame.materialize_cpu) {
                materialized = frame;
                if (!frame.materialize_cpu(materialized.data) || materialized.data.empty()) {
                    err = "RGA fallback failed: unable to materialize CPU pixels from leased buffer";
                    return false;
                }
                cpu_src = &materialized;
            }
            if (!preprocess_cpu_reference(
                    *cpu_src, params.roi, spec_.input_width, spec_.input_height, spec_.color_order, prep_buf_, err)) {
                return false;
            }
            roi_px = prep_buf_.roi_px;
            lb = prep_buf_.letterbox;
        }
        const auto t1 = std::chrono::steady_clock::now();

        int ret = 0;
        if (!ran_rga && zero_copy_input_ready_) {
            // Keep the existing RKNN binding intact if RGA fails on an individual frame.
            if (!input_mem_->virt_addr || prep_buf_.hwc_u8.size() > input_mem_->size) {
                err = "RKNN input memory unavailable for CPU fallback";
                return false;
            }
            std::copy(prep_buf_.hwc_u8.begin(), prep_buf_.hwc_u8.end(),
                      static_cast<uint8_t*>(input_mem_->virt_addr));
        } else if (!ran_rga) {
            rknn_input inputs[1]{};
            inputs[0].index = 0;
            inputs[0].type = RKNN_TENSOR_UINT8;
            inputs[0].fmt = RKNN_TENSOR_NHWC;
            inputs[0].size = static_cast<uint32_t>(prep_buf_.hwc_u8.size());
            inputs[0].buf = prep_buf_.hwc_u8.data();
            ret = rknn_inputs_set(ctx_, 1, inputs);
            if (ret < 0) {
                err = "rknn_inputs_set failed with code " + std::to_string(ret);
                return false;
            }
        }
        ret = rknn_run(ctx_, nullptr);
        if (ret < 0) {
            err = "rknn_run failed with code " + std::to_string(ret);
            return false;
        }

        const bool is_3branch =
            (spec_.output_layout == "yolov8_dfl_3branch" ||
             spec_.output_layout == "yolov8_dfl_3branch_score_sum" ||
             spec_.output_layout == "yolo26_direct_3branch" ||
             spec_.output_layout == "yolo26_direct_3branch_score_sum");
        // R06: 必须全部输出路均为有效 INT8 才开启 want_float=0
        const bool use_i8_native = spec_.native_int8_postprocess && all_outputs_i8_ready_ && is_3branch;

        for (uint32_t i = 0; i < io_num_.n_output; ++i) {
            outputs_buf_[i] = {};
            outputs_buf_[i].index = i;
            outputs_buf_[i].want_float = use_i8_native ? 0 : 1;
        }
        ret = rknn_outputs_get(ctx_, io_num_.n_output, outputs_buf_.data(), nullptr);
        if (ret < 0) {
            err = "rknn_outputs_get failed with code " + std::to_string(ret);
            return false;
        }
        const auto t2 = std::chrono::steady_clock::now();

        // R06: 访问指针前核验每一路输出实际字节长度，杜绝越界读
        const std::size_t elem_size = use_i8_native ? sizeof(std::int8_t) : sizeof(float);
        for (uint32_t i = 0; i < io_num_.n_output; ++i) {
            const std::size_t need_bytes = expected_tensor_elems(out_attrs_[i]) * elem_size;
            if (outputs_buf_[i].buf == nullptr || outputs_buf_[i].size < need_bytes) {
                rknn_outputs_release(ctx_, io_num_.n_output, outputs_buf_.data());
                err = "RKNN output[" + std::to_string(i) + "] buffer smaller than tensor dims";
                return false;
            }
        }

        out.frame_id = frame.frame_id;
        out.signal_generation = frame.signal_generation;
        out.monotonic_ts_ns = frame.monotonic_ts_ns;
        out.simulated = false;
        out.source_width = frame.width;
        out.source_height = frame.height;
        out.model_id = spec_.id;
        out.preprocess_path = used_path;
        out.roi_px = roi_px;
        out.letterbox = lb;

        auto& outputs = outputs_buf_;
        const auto& prep_roi = roi_px;
        const auto& prep_lb = lb;

        bool decoded = false;
        if (use_i8_native && spec_.output_layout == "yolov8_dfl_3branch" && io_num_.n_output == 6) {
            std::vector<DflBranchTensorI8> branches;
            const int strides[3] = {8, 16, 32};
            for (int b = 0; b < 3; ++b) {
                const auto& box_attr = out_attrs_[static_cast<std::size_t>(b * 2)];
                const auto& cls_attr = out_attrs_[static_cast<std::size_t>(b * 2 + 1)];
                DflBranchTensorI8 t;
                t.box_nchw = static_cast<const std::int8_t*>(outputs[static_cast<std::size_t>(b * 2)].buf);
                t.box_zp = box_attr.zp;
                t.box_scale = box_attr.scale;
                t.cls_nchw = static_cast<const std::int8_t*>(outputs[static_cast<std::size_t>(b * 2 + 1)].buf);
                t.cls_zp = cls_attr.zp;
                t.cls_scale = cls_attr.scale;
                t.grid_h = static_cast<int>(box_attr.dims[2]);
                t.grid_w = static_cast<int>(box_attr.dims[3]);
                t.stride = strides[b];
                t.reg_max = 16;
                branches.push_back(t);
            }
            out.boxes = decode_yolov8_dfl_3branch_i8(
                branches, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                prep_roi, prep_lb, frame.width, frame.height,
                params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
            decoded = true;
        } else if (use_i8_native && spec_.output_layout == "yolov8_dfl_3branch_score_sum" && io_num_.n_output == 9) {
            std::vector<DflBranchTensorI8> branches;
            const int strides[3] = {8, 16, 32};
            for (int b = 0; b < 3; ++b) {
                const auto& box_attr = out_attrs_[static_cast<std::size_t>(b * 3)];
                const auto& cls_attr = out_attrs_[static_cast<std::size_t>(b * 3 + 1)];
                const auto& sum_attr = out_attrs_[static_cast<std::size_t>(b * 3 + 2)];
                DflBranchTensorI8 t;
                t.box_nchw = static_cast<const std::int8_t*>(outputs[static_cast<std::size_t>(b * 3)].buf);
                t.box_zp = box_attr.zp;
                t.box_scale = box_attr.scale;
                t.cls_nchw = static_cast<const std::int8_t*>(outputs[static_cast<std::size_t>(b * 3 + 1)].buf);
                t.cls_zp = cls_attr.zp;
                t.cls_scale = cls_attr.scale;
                t.score_sum_nchw = static_cast<const std::int8_t*>(outputs[static_cast<std::size_t>(b * 3 + 2)].buf);
                t.sum_zp = sum_attr.zp;
                t.sum_scale = sum_attr.scale;
                t.grid_h = static_cast<int>(box_attr.dims[2]);
                t.grid_w = static_cast<int>(box_attr.dims[3]);
                t.stride = strides[b];
                t.reg_max = 16;
                branches.push_back(t);
            }
            out.boxes = decode_yolov8_dfl_3branch_i8(
                branches, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                prep_roi, prep_lb, frame.width, frame.height,
                params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
            decoded = true;
        } else if (spec_.output_layout == "yolov8_dfl_3branch" && io_num_.n_output == 6) {
            std::vector<DflBranchTensor> branches;
            const int strides[3] = {8, 16, 32};
            for (int b = 0; b < 3; ++b) {
                const auto& box_attr = out_attrs_[static_cast<std::size_t>(b * 2)];
                DflBranchTensor t;
                t.box_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b * 2)].buf);
                t.cls_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b * 2 + 1)].buf);
                t.grid_h = static_cast<int>(box_attr.dims[2]);
                t.grid_w = static_cast<int>(box_attr.dims[3]);
                t.stride = strides[b];
                t.reg_max = 16;
                branches.push_back(t);
            }
            out.boxes = decode_yolov8_dfl_3branch(
                branches, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                prep_roi, prep_lb, frame.width, frame.height,
                params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
            decoded = true;
        } else if (spec_.output_layout == "yolov8_dfl_3branch_score_sum" && io_num_.n_output == 9) {
            std::vector<DflBranchTensor> branches;
            const int strides[3] = {8, 16, 32};
            for (int b = 0; b < 3; ++b) {
                const auto& box_attr = out_attrs_[static_cast<std::size_t>(b * 3)];
                DflBranchTensor t;
                t.box_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b * 3)].buf);
                t.cls_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b * 3 + 1)].buf);
                t.score_sum_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b * 3 + 2)].buf);
                t.grid_h = static_cast<int>(box_attr.dims[2]);
                t.grid_w = static_cast<int>(box_attr.dims[3]);
                t.stride = strides[b];
                t.reg_max = 16;
                branches.push_back(t);
            }
            out.boxes = decode_yolov8_dfl_3branch(
                branches, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                prep_roi, prep_lb, frame.width, frame.height,
                params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
            decoded = true;
        } else if ((spec_.output_layout == "yolo26_direct_3branch" && io_num_.n_output == 6) ||
                   (spec_.output_layout == "yolo26_direct_3branch_score_sum" && io_num_.n_output == 9)) {
            const int step = (spec_.output_layout == "yolo26_direct_3branch_score_sum") ? 3 : 2;
            const int strides[3] = {8, 16, 32};
            if (use_i8_native) {
                std::vector<DflBranchTensorI8> branches;
                for (int b = 0; b < 3; ++b) {
                    const auto& box_attr = out_attrs_[static_cast<std::size_t>(b * step)];
                    const auto& cls_attr = out_attrs_[static_cast<std::size_t>(b * step + 1)];
                    DflBranchTensorI8 t;
                    t.box_nchw = static_cast<const std::int8_t*>(outputs[static_cast<std::size_t>(b * step)].buf);
                    t.box_zp = box_attr.zp;
                    t.box_scale = box_attr.scale;
                    t.cls_nchw = static_cast<const std::int8_t*>(outputs[static_cast<std::size_t>(b * step + 1)].buf);
                    t.cls_zp = cls_attr.zp;
                    t.cls_scale = cls_attr.scale;
                    if (step == 3) {
                        const auto& sum_attr = out_attrs_[static_cast<std::size_t>(b * step + 2)];
                        t.score_sum_nchw = static_cast<const std::int8_t*>(outputs[static_cast<std::size_t>(b * step + 2)].buf);
                        t.sum_zp = sum_attr.zp;
                        t.sum_scale = sum_attr.scale;
                    }
                    t.grid_h = static_cast<int>(box_attr.dims[2]);
                    t.grid_w = static_cast<int>(box_attr.dims[3]);
                    t.stride = strides[b];
                    branches.push_back(t);
                }
                out.boxes = decode_yolo26_direct_3branch_i8(
                    branches, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                    prep_roi, prep_lb, frame.width, frame.height,
                    params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
            } else {
                std::vector<DflBranchTensor> branches;
                for (int b = 0; b < 3; ++b) {
                    const auto& box_attr = out_attrs_[static_cast<std::size_t>(b * step)];
                    DflBranchTensor t;
                    t.box_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b * step)].buf);
                    t.cls_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b * step + 1)].buf);
                    if (step == 3) {
                        t.score_sum_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b * step + 2)].buf);
                    }
                    t.grid_h = static_cast<int>(box_attr.dims[2]);
                    t.grid_w = static_cast<int>(box_attr.dims[3]);
                    t.stride = strides[b];
                    branches.push_back(t);
                }
                out.boxes = decode_yolo26_direct_3branch(
                    branches, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                    prep_roi, prep_lb, frame.width, frame.height,
                    params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
            }
            decoded = true;
        } else if (spec_.output_layout == "yolo26_end2end_xyxy" && io_num_.n_output >= 1) {
            const auto& attr0 = out_attrs_[0];
            const std::size_t num_rows = (attr0.n_dims >= 3) ? static_cast<std::size_t>(attr0.dims[1]) : static_cast<std::size_t>(attr0.dims[0]);
            out.boxes = decode_yolo26_end2end_xyxy(
                static_cast<const float*>(outputs[0].buf), num_rows, spec_.classes, params.conf_threshold,
                prep_roi, prep_lb, frame.width, frame.height,
                params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
            decoded = true;
        } else if (spec_.output_layout == "yolov8_xywh_cls_flat" && io_num_.n_output >= 1) {
            const auto& attr0 = out_attrs_[0];
            const std::size_t expected_ch = 4U + spec_.classes.size();
            const std::size_t d1 = (attr0.n_dims >= 3) ? static_cast<std::size_t>(attr0.dims[1]) : static_cast<std::size_t>(attr0.dims[0]);
            const std::size_t d2 = (attr0.n_dims >= 3) ? static_cast<std::size_t>(attr0.dims[2]) : static_cast<std::size_t>(attr0.dims[1]);
            const float* ptr = static_cast<const float*>(outputs[0].buf);
            if (d2 == expected_ch) {
                out.boxes = decode_yolov8_flat(
                    ptr, d1, d2, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                    prep_roi, prep_lb, frame.width, frame.height,
                    params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
                decoded = true;
            } else if (d1 == expected_ch) {
                out.boxes = decode_yolov8_flat_chw(
                    ptr, d1, d2, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                    prep_roi, prep_lb, frame.width, frame.height,
                    params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
                decoded = true;
            }
        } else if (spec_.output_layout == "yolov5_xywh_obj_cls_flat" && io_num_.n_output >= 1) {
            const auto& attr0 = out_attrs_[0];
            const std::size_t expected_ch = 5U + spec_.classes.size();
            const std::size_t d1 = (attr0.n_dims >= 3) ? static_cast<std::size_t>(attr0.dims[1]) : static_cast<std::size_t>(attr0.dims[0]);
            const std::size_t d2 = (attr0.n_dims >= 3) ? static_cast<std::size_t>(attr0.dims[2]) : static_cast<std::size_t>(attr0.dims[1]);
            if (d2 == expected_ch) {
                out.boxes = decode_yolov5_flat(
                    static_cast<const float*>(outputs[0].buf), d1, d2, spec_.classes,
                    params.conf_threshold, params.nms_iou_threshold,
                    prep_roi, prep_lb, frame.width, frame.height,
                    params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
                decoded = true;
            }
        } else if (spec_.output_layout == "yolov5_anchor_3branch" && io_num_.n_output == 3) {
            static const std::vector<std::vector<float>> kDefaultYoloV5Anchors = {
                {10.0F, 13.0F, 16.0F, 30.0F, 33.0F, 23.0F},
                {30.0F, 61.0F, 62.0F, 45.0F, 59.0F, 119.0F},
                {116.0F, 90.0F, 156.0F, 198.0F, 373.0F, 326.0F},
            };
            const auto& anchors_ref = (spec_.anchors.size() >= 3U) ? spec_.anchors : kDefaultYoloV5Anchors;
            const int strides[3] = {8, 16, 32};
            std::vector<YoloV5AnchorBranch> branches;
            branches.reserve(3);
            for (int b = 0; b < 3; ++b) {
                const auto& attr = out_attrs_[static_cast<std::size_t>(b)];
                YoloV5AnchorBranch br;
                br.tensor_nchw = static_cast<const float*>(outputs[static_cast<std::size_t>(b)].buf);
                br.grid_h = static_cast<int>(attr.dims[2]);
                br.grid_w = static_cast<int>(attr.dims[3]);
                br.stride = strides[b];
                br.anchors = anchors_ref[static_cast<std::size_t>(b)];
                br.apply_sigmoid = false;
                branches.push_back(std::move(br));
            }
            out.boxes = decode_yolov5_anchor_3branch(
                branches, spec_.classes, params.conf_threshold, params.nms_iou_threshold,
                prep_roi, prep_lb, frame.width, frame.height,
                params.enabled_class_ids, static_cast<std::size_t>(params.max_detections));
            decoded = true;
        }

        rknn_outputs_release(ctx_, io_num_.n_output, outputs.data());
        const auto t3 = std::chrono::steady_clock::now();

        out.timings_ms.preprocess_ms = elapsed_ms(t0, t1);
        out.timings_ms.infer_ms = elapsed_ms(t1, t2);
        out.timings_ms.postprocess_ms = elapsed_ms(t2, t3);
        out.timings_ms.board_total_ms = elapsed_ms(t0, t3);

        if (!decoded) {
            err = "Model output_layout/n_output mismatch: layout=" + spec_.output_layout +
                  " n_output=" + std::to_string(io_num_.n_output);
            return false;
        }
        return true;
    }

    std::string backend_name() const override { return "rknnrt_rk3588"; }
    NpuCoreMode actual_core_mask() const override { return actual_core_mode_; }
    bool core_mask_applied() const override { return core_mask_applied_; }

private:
    rknn_context ctx_ = 0;
    rknn_input_output_num io_num_{};
    rknn_tensor_attr in_attr_{};
    rknn_tensor_mem* input_mem_ = nullptr;
    bool zero_copy_input_ready_ = false;
    bool all_outputs_i8_ready_ = false;
    NpuCoreMode actual_core_mode_ = NpuCoreMode::Auto;
    bool core_mask_applied_ = false;
    std::vector<rknn_tensor_attr> out_attrs_;
    std::vector<rknn_output> outputs_buf_;
    PreprocessedImage prep_buf_;
    ModelSpec spec_;
    bool loaded_ = false;
};
#else
class NoRknnCompiledBackend final : public IInferenceBackend {
public:
    bool load(const ModelSpec&, std::string& err) override {
        err = "aiyolo-vision built without AIYOLO_WITH_RKNN=ON; real NPU inference unavailable";
        return false;
    }
    void unload() override {}
    bool infer(const VideoFrame&, const InferenceParams&, DetectionFrame&, std::string& err) override {
        err = "RKNN backend not compiled";
        return false;
    }
    std::string backend_name() const override { return "disabled_no_rknn"; }
};
#endif

}  // namespace

std::unique_ptr<IInferenceBackend> create_rknn_inference_backend() {
#ifdef AIYOLO_WITH_RKNN
    return std::make_unique<RknnRuntimeBackend>();
#else
    return std::make_unique<NoRknnCompiledBackend>();
#endif
}

}  // namespace aiyolo::vision
