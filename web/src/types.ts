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

export interface RoiConfig {
  mode: 'full' | 'rect' | 'center_px'
  x: number
  y: number
  width: number
  height: number
  pixel_width?: number
  pixel_height?: number
}

export interface PresetConfig {
  name: string
  confidence_threshold: number
  nms_iou_threshold: number
  roi: RoiConfig
  enabled_class_ids: number[]
}

export type MouseButtonName = 'left' | 'right' | 'middle' | 'side1' | 'side2'
export type TriggerEdge = 'on_press' | 'on_release' | 'while_held'
export type TriggerAction =
  | 'toggle_detection'
  | 'start_detection'
  | 'stop_detection'
  | 'toggle_preview'
  | 'switch_preset'
  | 'log_event'
  | 'circle_test'
  | 'local_webhook'

export interface MtkmboxTrigger {
  id: string
  name: string
  enabled: boolean
  button: MouseButtonName
  edge: TriggerEdge
  action: TriggerAction
  target?: string
}

export interface MtkmboxConfig {
  autostart: boolean
  enabled: boolean
  protocol: 'auto' | 'makcu_ascii' | 'ferrum_ascii'
  port_path: string
  baud_rate: number
  poll_interval_ms: number
  debounce_ms: number
  triggers: MtkmboxTrigger[]
}

export interface TrackerConfig {
  enabled: boolean
  high_conf_threshold: number
  low_conf_threshold: number
  appearance_weight: number
  gmc_enabled: boolean
  max_coast_frames: number
  coast_velocity_decay: number
  reacquire_iou_min: number
}

export interface RuntimeConfig {
  schema_version: string
  config_version: number
  updated_at?: string
  vision: {
    autostart: boolean
    hdmi_loopout?: boolean
    device_discovery: 'by_capability' | 'by_driver_name'
    driver_match: string
    pixel_format_preference: string[]
    use_rga: boolean
    use_dmabuf: boolean
    buffer_count: number
    inference_mode?: 'single_core' | 'multi_core'
    worker_threads?: number
    npu_core_mask?: 'auto' | 'core0' | 'core1' | 'core2' | 'core0_1' | 'core0_1_2'
    out_of_order_policy?: 'drop_stale' | 'reorder_strict'
    native_int8_postprocess?: boolean
    target_fps_limit?: number
  }
  tracker?: TrackerConfig
  detection: {
    enabled: boolean
    active_model_id: string
    active_model_sha256?: string
    active_model_manifest_sha256?: string
    confidence_threshold: number
    nms_iou_threshold: number
    max_detections: number
    roi: RoiConfig
    enabled_class_ids: number[]
    active_preset: string
    presets: PresetConfig[]
  }
  preview: {
    enabled: boolean
    protocol: 'mjpeg' | 'webrtc'
    width: number
    height: number
    max_fps: number
    jpeg_quality: number
    idle_stop_when_no_viewer: boolean
  }
  mtkmbox: MtkmboxConfig
  mouse_bridge?: {
    autostart: boolean
    enabled: boolean
    mode: 'passthrough_auto' | 'ffs_experimental' | 'basic_5btn_compat'
    allow_basic_fallback: boolean
    udc_name: string
    report_queue_capacity: number
  }
  network: {
    interface: string
    hostname: string
    mode: 'dhcp' | 'static'
    static_ip?: string
    fallback_wired_ip?: string
    netmask_prefix?: number
    gateway?: string
    dns?: string[]
    bind_control_port: number
    rollback_timeout_sec: number
  }
  system: {
    theme: 'light' | 'dark' | 'system'
    log_level: 'debug' | 'info' | 'warn' | 'error'
    record_video: boolean
    upload_cloud: boolean
    edid_write_enabled: boolean
    require_first_boot_edid?: boolean
  }
  ota?: {
    manifest_url: string
    channel: 'stable' | 'beta'
    auto_check: boolean
    allow_downgrade: boolean
  }
  feedback?: {
    endpoint_url: string
    include_diagnostics_default: boolean
    include_logs_default: boolean
  }
}

export interface DetectionBox {
  x1: number
  y1: number
  x2: number
  y2: number
  score: number
  class_id: number
  class_name: string
  track_id?: number
  appearance_sim?: number
  is_locked_target?: boolean
  is_predicted?: boolean
}

export interface DetectionFrame {
  frame_id: number
  signal_generation: number
  monotonic_ts_ns: number
  simulated: boolean
  vision_instance_id?: string
  sim_scenario?: string
  lock_state?: 'unlocked' | 'locked' | 'coasting' | 'reacquire' | 'lost'
  locked_track_id?: number
  source_width: number
  source_height: number
  model_id: string
  model_sha256?: string
  model_manifest_sha256?: string
  preprocess_path: string
  roi_px: { x: number; y: number; width: number; height: number }
  letterbox: { input_width: number; input_height: number; scale: number; pad_x: number; pad_y: number }
  boxes: DetectionBox[]
  timings_ms: {
    capture_wait_ms: number
    queue_wait_ms?: number
    preprocess_ms: number
    infer_ms: number
    postprocess_ms: number
    board_total_ms: number
  }
}

export interface NetworkGuardState {
  pending: boolean
  tx_id?: string
  expires_at_unix?: number
  remaining_sec: number
  last_message: string
  last_rollback_cfg_ok?: boolean
  last_rollback_nic_ok?: boolean
  last_rollback_error?: string
}

export interface UsbProbeCheckItem {
  status: string
  summary: string
  diffs: string[]
}

export interface UsbProbeReport {
  data_source: string
  device_label: string
  host_os: string
  polling_tier_hz: number
  serial_present_direct?: boolean
  serial_present_boxed?: boolean
  serial_sha256_match?: boolean | null
  overall_status: string
  checks: Record<string, UsbProbeCheckItem>
  kernel_fhid_findings?: string[]
}

export interface BoardCapabilities {
  mjpeg_preview: boolean
  mjpeg_preview_reason?: string
  static_test_image_inference: boolean
  static_test_image_reason?: string
  debug_capture: boolean
  debug_capture_reason?: string
}

export interface ModelSwitchStatePayload {
  status: string
  op_id?: string
  target_model_id?: string
  target_sha256?: string
  target_manifest_sha256?: string
  expected_model_id?: string
  expected_sha256?: string
  expected_manifest_sha256?: string
  initial_vision_instance_id?: string
  late_success_caught?: boolean
  runtime_rollback_ok?: boolean
  reconciler_active?: boolean
  reconcile_phase?: string
  last_error?: string
  updated_at?: string
}

export interface ModelSwitchTarget {
  model_id: string
  sha256?: string
  manifest_sha256?: string
}

export interface ModelRuntimeSnapshot {
  vision_online?: boolean
  model_loaded: boolean
  active_model_id: string
  active_model_sha256?: string
  active_model_manifest_sha256?: string
  input_width?: number
  input_height?: number
  matches_confirmed?: boolean
}

export interface HdmiLoopoutStatus {
  enabled: boolean
  supported: boolean
  state: 'off' | 'starting' | 'waiting_input' | 'waiting_display' | 'active' | 'unsupported' | 'error'
  connector: string
  mode: string
  path: 'dmabuf' | 'rga' | 'cpu' | ''
  fps: number
  displayed_frames: number
  dropped_frames: number
  last_error: string
}

export interface StatusPayload {
  data_source: string
  simulated: boolean
  banner?: string
  uptime_sec: number
  config_version: number
  network_guard?: NetworkGuardState
  model_switch?: ModelSwitchStatePayload
  capabilities?: BoardCapabilities
  vision: {
    hdmi_loopout?: HdmiLoopoutStatus
    running: boolean
    signal_locked: boolean
    detection_enabled?: boolean
    signal_generation: number
    input_timing: string
    pixel_format: string
    capture_fps: number
    infer_fps: number
    preview_fps: number
    driver_dropped_frames: number
    infer_skipped_frames: number
    preview_dropped_frames: number
    board_latency_p95_ms: number | null
    e2e_latency_p95_ms: number | null
    preprocess_path: string
    inference_mode?: string
    worker_threads?: number
    desired_worker_threads?: number
    actual_worker_threads?: number
    npu_core_mask?: string
    desired_npu_core_mask?: string
    actual_npu_core_mask?: string
    core_mask_applied?: boolean
    desired_buffer_count?: number
    actual_buffer_count?: number
    out_of_order_policy?: string
    active_model_id: string
    active_model_sha256?: string
    active_model_manifest_sha256?: string
    model_loaded?: boolean
    model_input_width?: number
    model_input_height?: number
    switch_in_progress?: boolean
    last_switch_op_id?: string
    last_switch_outcome?: string
    edid_provisioned?: boolean
    edid_bound_on_disk?: boolean
    edid_verified_this_boot?: boolean
    edid_auto_rebind_paused?: boolean
    capture_allowed?: boolean
    edid_gate_state?: string
    edid_active_rev_id?: string
    edid_readback_sha256?: string
    edid_readback_bytes?: number
    edid_readback_node?: string
    vision_instance_id?: string
    edid_busy?: boolean
    edid_subprocess_stuck?: boolean
    edid_active_req_id?: number
    edid_last_error?: string
    last_error: string
  }
  mtkmbox?: {
    running: boolean
    enabled?: boolean
    connected: boolean
    handshake_ok?: boolean
    port_path: string
    baud_rate: number
    active_baud_rate?: number
    baud_fallback?: boolean
    protocol: string
    detected_protocol: string
    buttons: { left: boolean; right: boolean; middle: boolean; side1: boolean; side2: boolean; ts_ms?: number }
    circle_writes?: number
    follow_link?: {
      handshakes: number
      disconnects: number
      writes: number
      busy: number
      expired: number
      failures: number
      side1_up: number
      side2_up: number
      last_gap_us: number
      peak_per_second: number
      last_fault: string
      fault_age_ms: number
    }
    last_trigger: string
    last_error: string
  }
  mouse_bridge: {
    running: boolean
    mode: string
    device_label: string
    compat_status: string
    udc_state: string
    last_error: string
  }
  resources: {
    cpu_pct: number | null
    mem_used_mb: number | null
    mem_total_mb: number | null
    soc_temp_c: number | null
    npu_temp_c: number | null
    disk_used_gb: number | null
    disk_total_gb: number | null
    lan_ip: string
  }
}

export interface ModelItem {
  id: string
  name: string
  version?: string
  arch: string
  model_file: string
  sha256: string
  manifest_sha256?: string
  target_platform: string
  input: {
    width: number
    height: number
    channels: number
    color_order: string
    dtype: string
  }
  quantization: {
    mode: string
    calibration_dataset: string
  }
  output_layout: string
  decoder_version: string
  classes: string[]
  valid?: boolean
  is_active_version?: boolean
  errors?: string[]
  simulated_weights?: boolean
  trial_status?: string
  notes?: string
}

export interface LogEntry {
  timestamp: string
  level: string
  source: string
  message: string
}

export interface HardwareDiagnostics {
  simulated: boolean
  hdmi: {
    state: string
    node: string
    timing: string
    edid_backup_available: boolean
    edid_write_supported_v1: boolean
  }
  mtkmbox?: {
    port_path: string
    baud_rate: number
    protocol: string
    ch343_ports: Array<{
      device: string
      description: string
      vid: string | null
      pid: string | null
      is_ch343_candidate: boolean
    }>
    note: string
  }
  usb: {
    udc_state: string
    f_hid_warning: string
    matrix_rows: Array<Record<string, string>>
    last_report?: UsbProbeReport | null
  }
}

export type YoloArch =
  | 'yolo26'
  | 'yolov8'
  | 'yolov5'
  | 'yolov6'
  | 'yolov7'
  | 'yolov9'
  | 'yolov10'
  | 'yolo11'
  | 'yolo12'
  | 'yolox'

export interface ConvertJob {
  download?: {
    file: string
    received: number
    total: number
    bytes_per_second: number
    elapsed_seconds: number
    idle_seconds: number
    file_seconds_left: number
    file_bytes_left: number
  }
  conversion_seconds?: number
  job_id: string
  model_id: string
  filename: string
  arch: string
  precision: string
  size: number
  status: 'running' | 'succeeded' | 'failed'
  progress: number
  stage: string
  message: string
  simulated: boolean
  created_at: string
  finished_at?: string
  logs: string[]
}

export interface ConvertUploadParams {
  file: File
  id?: string
  name?: string
  arch: YoloArch
  precision: 'fp16' | 'int8'
  size: number
  color_order: 'RGB' | 'BGR'
  layout: string
  classes: string
  end2end: boolean
  calibration_dir?: string
  calibration_label?: string
}

export interface OtaSnapshot {
  snapshot: string
  from_version: string
  to_version: string
  created_at: string
}

export interface OtaPlan {
  has_update: boolean
  not_modified?: boolean
  current_version: string
  target_version: string
  channel?: string
  released_at?: string
  release_notes?: string
  unchanged_count: number
  patch_count: number
  full_count: number
  raw_total_bytes: number
  full_package_bytes: number
  incremental_download_bytes: number
  saved_bytes: number
  saved_pct: number
  services_to_restart: string[]
}

export interface OtaState {
  simulated?: boolean
  current_version: string
  running: boolean
  status: 'idle' | 'checking' | 'updating' | 'succeeded' | 'failed'
  progress: number
  stage: string
  message: string
  last_checked_at?: string
  etag?: string
  plan?: OtaPlan | null
  snapshots: OtaSnapshot[]
  logs: string[]
  pubkey_enabled?: boolean
}

export interface CalibrationUploadResult {
  ok: boolean
  simulated?: boolean
  calibration_label: string
  calibration_dir: string
  image_count: number
  total_bytes: number
}

export interface StaticTestImageResult {
  ok: boolean
  simulated?: boolean
  image_format: string
  image_width: number
  image_height: number
  model: {
    active_model_id: string
    active_model_sha256?: string
    active_model_manifest_sha256?: string
    arch?: string
    input?: string
    output_layout?: string
    decoder_version?: string
    classes?: string[]
  }
  boxes: DetectionBox[]
  preview_data_url?: string
  note: string
}

export interface SelfCheckItem {
  id: string
  label: string
  status: 'ok' | 'warn' | 'error'
  detail: string
}

export interface SelfCheckReport {
  simulated?: boolean
  checked_at: string
  platform: string
  overall: 'ok' | 'warn' | 'error'
  items: SelfCheckItem[]
}

export interface WifiNetwork {
  ssid: string
  signal: number
  security: string
  band: string
  connected: boolean
}

export interface WifiSavedProfile {
  name: string
  autoconnect: boolean
}

export interface WifiStatus {
  simulated?: boolean
  fixed_url: string
  alt_port_url?: string
  fallback_wired_ip: string
  hostname: string
  eth_iface: string
  eth_ips: string[]
  nmcli_available: boolean
  wifi_hardware_present: boolean
  wifi_iface: string
  wifi_connected: boolean
  wifi_ssid: string
  wifi_signal: number
  wifi_ips: string[]
  saved_profiles: WifiSavedProfile[]
  hardware_note: string
}

export type FeedbackCategory =
  | 'yolo_model'
  | 'tracking'
  | 'hdmi_capture'
  | 'mtkmbox_serial'
  | 'wifi_network'
  | 'ota_update'
  | 'web_ui'
  | 'other'

export type FeedbackSeverity = 'low' | 'medium' | 'high' | 'blocking'

export interface FeedbackReport {
  schema_version: string
  report_id: string
  created_at: string
  category: FeedbackCategory
  severity: FeedbackSeverity
  quarantined: boolean
  risk_flags: string[]
  untrusted_user_fields: {
    title: string
    steps: string
    expected: string
    actual: string
    contact?: string
  }
  diagnostics?: Record<string, unknown>
  recent_logs?: LogEntry[]
  copyable_text?: string
}

export interface FeedbackPreview {
  report_id: string
  category: FeedbackCategory
  severity: FeedbackSeverity
  title: string
  actual: string
  steps?: string
  expected?: string
  diagnostics?: { hdmi_locked?: boolean; mtkmbox_baud_rate?: number }
}

export interface FeedbackListPayload {
  email_preview?: boolean
  simulated?: boolean
  reports: FeedbackReport[]
  inbox_count: number
  quarantined_count: number
  diagnostics_preview: Record<string, unknown>
  recent_logs_count: number
}

export interface FeedbackSubmitInput {
  category: FeedbackCategory
  severity: FeedbackSeverity
  title: string
  actual: string
  steps: string
  expected: string
  contact: string
  include_diagnostics: boolean
  include_logs: boolean
}

export interface DebugCaptureKeyframe {
  index: number
  frame_id: number
  elapsed_sec: number
  box_count: number
  near_miss_count: number
  raw_file: string
  overlay_file: string
  events: string[]
}

export interface DebugCaptureSessionSummary {
  schema_version: string
  session_id: string
  mode: 'single' | 'window_10s'
  created_at: string
  duration_sec: number
  frames_analyzed: number
  keyframe_pairs_saved: number
  image_mode: string
  simulated?: boolean
  zip_size_bytes: number
  anomaly_counts: Record<string, number>
  root_cause_hints: string[]
  diagnostics?: Record<string, unknown>
  keyframes: DebugCaptureKeyframe[]
  copyable_summary?: string
}

export interface DebugCaptureStatus {
  simulated?: boolean
  recording: boolean
  mode: string
  elapsed_sec: number
  duration_sec: number
  frames_analyzed: number
  keyframes_saved: number
  max_keyframes: number
  image_mode: string
  sessions: DebugCaptureSessionSummary[]
}

export interface EdidTiming {
  width: number
  height: number
  refresh_hz: number
  pixel_clock_mhz: number
  interlaced: boolean
}

export interface EdidParsedSummary {
  valid: boolean
  errors: string[]
  byte_length: number
  block_count: number
  sha256: string
  manufacturer_id: string
  product_code_hex: string
  monitor_name: string
  serial_text: string
  color_depth_bpc: number | null
  timings: EdidTiming[]
  cea_features: string[]
}

export interface EdidCandidateSnapshot {
  candidate_id?: string
  connector?: string
  source_kind?: string
  source_origin?: string
  clone_mode?: 'exact' | 'safe_clamp' | string
  byte_exact_match?: boolean
  deviated_from_exact?: boolean
  exceeds_driver_capacity?: boolean
  sha256?: string
  source_sha256?: string
  byte_length?: number
  source_byte_length?: number
  block_count?: number
  captured_at?: string
  report?: {
    mode?: string
    max_driver_blocks?: number
    exceeds_driver_capacity?: boolean
    profile?: string
    blocks?: number
    byte_exact_match?: boolean
    source?: EdidParsedSummary
    cloned?: EdidParsedSummary
    stripped_features?: string[]
    advisories?: string[]
  } | null
}

export interface EdidActiveBinding {
  schema_version?: string
  revision_id: string
  sha256: string
  source_sha256: string
  byte_length: number
  block_count: number
  clone_mode: string
  byte_exact_match: boolean
  deviated_from_exact: boolean
  first_boot_bound: boolean
  source_kind: string
  source_origin: string
  applied_node: string
  readback_sha256: string
  readback_bytes?: number
  readback_verified_at?: string
  committed_at: string
  report?: {
    mode?: string
    profile?: string
    blocks?: number
    source?: EdidParsedSummary
    cloned?: EdidParsedSummary
  } | null
}

export interface EdidFactoryBackup {
  sha256: string
  byte_length: number
  block_count?: number
  captured_from_node?: string
  captured_at?: string
}

export interface EdidApplyRequest {
  candidate_id: string
  sha256: string
  connector?: string
  mode?: string
  byte_length?: number
}

export interface EdidRuntimeReadback {
  verified: boolean
  state?: string
  disk_only?: boolean
  vision_online?: boolean
  vision_instance_id?: string
  revision_id?: string
  sha256?: string
  byte_length?: number
  node?: string
  verified_at?: string
}

export interface EdidStatusPayload {
  max_driver_blocks?: 2 | 4
  driver_capacity_reported?: boolean
  simulated?: boolean
  vision_online?: boolean
  vision_instance_id?: string
  store_state?: string
  has_confirmed_binding?: boolean
  factory_backup_valid?: boolean
  factory_backup_error?: string
  recoverable_via_factory_restore?: boolean
  edid_provisioned?: boolean
  edid_bound_on_disk?: boolean
  edid_verified_this_boot?: boolean
  edid_auto_rebind_paused?: boolean
  capture_allowed?: boolean
  edid_gate_state?: string
  edid_active_rev_id?: string
  edid_readback_sha256?: string
  edid_readback_bytes?: number
  edid_readback_node?: string
  edid_busy?: boolean
  edid_subprocess_stuck?: boolean
  edid_active_req_id?: number
  edid_last_error?: string
  require_first_boot_edid?: boolean
  has_captured_source: boolean
  has_cloned_edid: boolean
  has_default_backup: boolean
  applied_to_hdmirx: boolean
  readback_verified?: boolean
  write_enabled?: boolean
  clone_mode?: 'exact' | 'safe_clamp' | string
  byte_exact_match?: boolean
  deviated_from_exact?: boolean
  source_origin?: string
  active_profile: 'exact_passthrough' | '1080p60' | '1080p120' | string
  active_blocks: number
  hdmirx_node?: string
  v4l2_ctl_available?: boolean
  tools?: {
    python3_present?: boolean
    v4l2_ctl_present?: boolean
  }
  source_pc_verified?: boolean
  last_updated_at?: string
  candidate?: EdidCandidateSnapshot | null
  active_binding?: EdidActiveBinding | null
  factory_backup?: EdidFactoryBackup | null
  runtime_readback?: EdidRuntimeReadback | null
  historical_readback?: EdidRuntimeReadback | null
  hdmi_outputs?: Array<{
    connector: string
    status: string
    connected?: boolean
    stable_read?: boolean
    edid_valid?: boolean
    eligible_for_first_boot?: boolean
    edid_present: boolean
    edid_bytes: number
    edid_blocks?: number
    monitor_name: string
    manufacturer_id: string
    product_code_hex: string
  }>
  report?: {
    mode?: 'exact' | 'safe_clamp' | string
    byte_exact_match?: boolean
    profile: string
    blocks: number
    source: EdidParsedSummary
    cloned: EdidParsedSummary
    stripped_features: string[]
    advisories?: string[]
  } | null
}

export type NavTab = 'plugins' | 'automation' | 'overview' | 'detection' | 'models' | 'hardware' | 'system' | 'feedback'
