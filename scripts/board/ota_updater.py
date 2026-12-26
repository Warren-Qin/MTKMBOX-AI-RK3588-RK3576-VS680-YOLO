#!/usr/bin/env python3
# SPDX-License-Identifier: CPAL-1.0
# The contents of this file are subject to the Common Public Attribution License Version 1.0 (the
# “License”); you may not use this file except in compliance with the License. You may obtain a copy
# of the License at https://opensource.org/license/cpal-1-0. The License is based on the Mozilla
# Public License Version 1.1 but Sections 14 and 15 have been added to cover use of software over a
# computer network and provide for limited attribution for the Original Developer. In addition,
# Exhibit A has been modified to be consistent with Exhibit B.
# Software distributed under the License is distributed on an “AS IS” basis, WITHOUT WARRANTY OF ANY
# KIND, either express or implied. See the License for the specific language governing rights and
# limitations under the License.
# The Original Code is the original software of the MTKMBOX AIyolo edge computing system.
# The Initial Developer and Original Developer is MT血手哥 (MTKMBOX).
# Portions created by the Initial Developer are Copyright (c) MT血手哥. All Rights Reserved.

"""Mt血手算力盒子系统 省流在线增量更新（OTA）发布与板端执行引擎。

设计目标（针对服务器流量受限场景）：
1. 默认不后台轮询，仅手动触发检查，支持 HTTP ETag / If-None-Match (304 Not Modified)。
2. 两级增量省流：
   - 文件级去重：逐文件比对本地 SHA256，未变动文件 0 字节跳过（例如仅更新前端网页时仅需 ~50-60 KB）。
   - 二进制块级差分 (`chunk_delta_v1`)：基于内容定义分块（CDC）+ zlib，即使二进制中间插入字节导致偏移整体移动，
     仍可精确复用未改动块；仅当补丁体积 < 压缩全量体积 75% 时才发布补丁，否则自动回落单文件 gzip 下载。
3. 安全原子切换与回滚：
   - 所有路径严格校验防目录穿越，所有下载块与重建目标文件均核验完整 SHA256。
   - 先在暂存目录全部重建并验签通过，再自动备份旧文件快照，最后原子替换；支持一键回滚。
   - 按变更文件所属服务精准重启（例如仅更新 web/dist 时零中断视觉与 mtkmbox 串口服务）。

纯 Python 3 标准库实现（零外部依赖），可用于 PC 发布增量包及香橙派 5 Plus 板端执行。
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import os
import re
import shutil
import struct
import subprocess
import sys
import time
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple
from urllib.error import HTTPError
from urllib.parse import urljoin, urlparse
from urllib.request import Request, HTTPRedirectHandler, build_opener
from urllib.error import URLError
import zlib


DELTA_MAGIC = b"AIYDELTA1"
OP_COPY = 1
OP_INSERT = 2
BIN_SPLIT_RE = re.compile(rb"[\x00-\x0f]\x00")
TEXT_SPLIT_RE = re.compile(rb"[;\n]")
ALLOWED_URL_SCHEMES = {"http", "https", "file", ""}
DEFAULT_SERVICE_MAP = (
    ("bin/aiyolo-vision", "aiyolo-vision"),
    ("bin/aiyolo-mtkmbox", "aiyolo-mtkmbox"),
    ("bin/aiyolo-ctl", "aiyolo-control"),
    ("bin/aiyolo-helper", "aiyolo-control"),
    ("runtime/lib", "aiyolo-vision"),
    ("runtime/python", "aiyolo-control"),
)

# --- 纯标准库 RFC 8032 Ed25519（用于公网/CDN OTA 更新清单公钥验签，零外部依赖） ---
_ED_B = 256
_ED_Q = (1 << 255) - 19
_ED_L = (1 << 252) + 27742317777372353535851937790883648493
_ED_D = (-121665 * pow(121666, _ED_Q - 2, _ED_Q)) % _ED_Q
_ED_I = pow(2, (_ED_Q - 1) // 4, _ED_Q)


def _ed_xrecover(y: int) -> int:
    xx = (y * y - 1) * pow(_ED_D * y * y + 1, _ED_Q - 2, _ED_Q) % _ED_Q
    x = pow(xx, (_ED_Q + 3) // 8, _ED_Q)
    if (x * x - xx) % _ED_Q != 0:
        x = (x * _ED_I) % _ED_Q
    if x % 2 != 0:
        x = _ED_Q - x
    return x


_ED_BY = (4 * pow(5, _ED_Q - 2, _ED_Q)) % _ED_Q
_ED_BX = _ed_xrecover(_ED_BY)
_ED_BASE = (_ED_BX % _ED_Q, _ED_BY % _ED_Q, 1, (_ED_BX * _ED_BY) % _ED_Q)
_ED_IDENT = (0, 1, 1, 0)


def _ed_add(p: Tuple[int, int, int, int], q: Tuple[int, int, int, int]) -> Tuple[int, int, int, int]:
    x1, y1, z1, t1 = p
    x2, y2, z2, t2 = q
    a = ((y1 - x1) * (y2 - x2)) % _ED_Q
    b = ((y1 + x1) * (y2 + x2)) % _ED_Q
    c = (2 * t1 * t2 * _ED_D) % _ED_Q
    d = (2 * z1 * z2) % _ED_Q
    e = (b - a) % _ED_Q
    f = (d - c) % _ED_Q
    g = (d + c) % _ED_Q
    h = (b + a) % _ED_Q
    return ((e * f) % _ED_Q, (g * h) % _ED_Q, (f * g) % _ED_Q, (e * h) % _ED_Q)


def _ed_scalarmult(p: Tuple[int, int, int, int], e: int) -> Tuple[int, int, int, int]:
    res = _ED_IDENT
    addend = p
    while e > 0:
        if e & 1:
            res = _ed_add(res, addend)
        addend = _ed_add(addend, addend)
        e >>= 1
    return res


def _ed_encodepoint(p: Tuple[int, int, int, int]) -> bytes:
    x, y, z, _ = p
    zi = pow(z, _ED_Q - 2, _ED_Q)
    x = (x * zi) % _ED_Q
    y = (y * zi) % _ED_Q
    val = y | ((x & 1) << 255)
    return val.to_bytes(32, "little")


def _ed_decodepoint(raw: bytes) -> Tuple[int, int, int, int]:
    if len(raw) != 32:
        raise ValueError("Ed25519 点长度必须为 32 字节")
    val = int.from_bytes(raw, "little")
    y = val & ((1 << 255) - 1)
    if y >= _ED_Q:
        raise ValueError("Ed25519 y 坐标越界")
    sign = (val >> 255) & 1
    x = _ed_xrecover(y)
    if (x == 0 and sign == 1) or (((x * x) % _ED_Q) != ((y * y - 1) * pow(_ED_D * y * y + 1, _ED_Q - 2, _ED_Q)) % _ED_Q):
        raise ValueError("Ed25519 点不在曲线上")
    if (x & 1) != sign:
        x = _ED_Q - x
    return (x, y, 1, (x * y) % _ED_Q)


def ed25519_public_key(seed: bytes) -> bytes:
    if len(seed) != 32:
        raise ValueError("Ed25519 私钥种子必须为 32 字节")
    h = hashlib.sha512(seed).digest()
    a = int.from_bytes(h[:32], "little")
    a &= (1 << 254) - 8
    a |= 1 << 254
    return _ed_encodepoint(_ed_scalarmult(_ED_BASE, a))


def ed25519_sign(seed: bytes, message: bytes) -> bytes:
    if len(seed) != 32:
        raise ValueError("Ed25519 私钥种子必须为 32 字节")
    h = hashlib.sha512(seed).digest()
    a = int.from_bytes(h[:32], "little")
    a &= (1 << 254) - 8
    a |= 1 << 254
    pk = _ed_encodepoint(_ed_scalarmult(_ED_BASE, a))
    r = int.from_bytes(hashlib.sha512(h[32:] + message).digest(), "little") % _ED_L
    r_pt = _ed_encodepoint(_ed_scalarmult(_ED_BASE, r))
    k = int.from_bytes(hashlib.sha512(r_pt + pk + message).digest(), "little") % _ED_L
    s = (r + k * a) % _ED_L
    return r_pt + s.to_bytes(32, "little")


def ed25519_verify(public_key: bytes, message: bytes, signature: bytes) -> bool:
    if len(public_key) != 32 or len(signature) != 64:
        return False
    try:
        a_pt = _ed_decodepoint(public_key)
        r_pt = _ed_decodepoint(signature[:32])
        s = int.from_bytes(signature[32:], "little")
        if s >= _ED_L:
            return False
        k = int.from_bytes(hashlib.sha512(signature[:32] + public_key + message).digest(), "little") % _ED_L
        lhs = _ed_scalarmult(_ED_BASE, s)
        rhs = _ed_add(r_pt, _ed_scalarmult(a_pt, k))
        return _ed_encodepoint(lhs) == _ed_encodepoint(rhs)
    except Exception:
        return False


def load_hex_key(raw_or_path: str, expected_bytes: int) -> bytes:
    s = raw_or_path.strip()
    if not s:
        return b""
    p = Path(s)
    if p.is_file():
        s = p.read_text(encoding="utf-8").strip()
    raw = bytes.fromhex(s)
    if len(raw) != expected_bytes:
        raise ValueError(f"密钥长度应为 {expected_bytes} 字节（{expected_bytes * 2} 位十六进制）")
    return raw


def canonical_manifest_bytes(manifest: Dict[str, Any]) -> bytes:
    unsigned = {k: v for k, v in manifest.items() if k not in ("signature", "signature_alg")}
    return json.dumps(unsigned, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode("utf-8")


def verify_manifest_signature_if_configured(manifest: Dict[str, Any], pubkey_arg: str) -> bool:
    """若提供了公钥，强制校验证明清单未被篡改；未提供公钥时返回 False 表示未启用验签。"""
    if not pubkey_arg or not pubkey_arg.strip():
        return False
    pub = load_hex_key(pubkey_arg, 32)
    alg = str(manifest.get("signature_alg", "")).lower()
    sig_hex = str(manifest.get("signature", "")).strip()
    if alg != "ed25519" or not sig_hex:
        raise ValueError("远端更新清单缺少 Ed25519 数字签名（signature / signature_alg）")
    try:
        sig = bytes.fromhex(sig_hex)
    except ValueError as exc:
        raise ValueError("远端更新清单签名格式非法") from exc
    if not ed25519_verify(pub, canonical_manifest_bytes(manifest), sig):
        raise ValueError("远端更新清单 Ed25519 签名验证失败（疑似被篡改或密钥不匹配）")
    return True


def order_services_for_restart(services: List[str]) -> List[str]:
    """安全服务重启顺序：先重启 vision / mtkmbox，最后再重启 control（防止自杀中断其他服务重启）。"""
    uniq = sorted({s for s in services if s})
    non_ctrl = [s for s in uniq if s != "aiyolo-control"]
    ctrl = [s for s in uniq if s == "aiyolo-control"]
    return non_ctrl + ctrl


def trigger_safe_service_restarts(services: List[str], emit_fn: Any = None) -> List[str]:
    ordered = order_services_for_restart(services)
    restarted: List[str] = []
    if os.name == "nt" or not shutil.which("systemctl"):
        return ordered
    for svc in ordered:
        if svc == "aiyolo-control":
            continue
        if emit_fn:
            emit_fn(95, "restart_service", f"正在重启受影响服务: {svc}")
        subprocess.run(["systemctl", "restart", svc], check=True, timeout=60)
        restarted.append(svc)
    if "aiyolo-control" in ordered:
        restarted.append("aiyolo-control")
    return restarted


def schedule_control_self_restart(services: List[str]) -> None:
    """在 100% 完成事件发出后异步重启 aiyolo-control，避免提前 SIGTERM 杀死子进程。"""
    if os.name == "nt" or not shutil.which("systemctl") or "aiyolo-control" not in services:
        return
    try:
        subprocess.Popen(
            ["sh", "-c", "sleep 1 && systemctl restart --no-block aiyolo-control"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            start_new_session=True,
        )
    except Exception:
        pass


def emit_event(progress: int, stage: str, message: str, **extra: Any) -> None:
    payload: Dict[str, Any] = {"progress": progress, "stage": stage, "message": message}
    payload.update(extra)
    print(json.dumps(payload, ensure_ascii=False), flush=True)


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while True:
            chunk = f.read(65536)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def safe_rel_path(rel: str) -> Path:
    norm = rel.replace("\\", "/").strip()
    if not norm or norm.startswith("/") or ".." in norm.split("/"):
        raise ValueError(f"非法更新目标路径（疑似路径穿越）: {rel}")
    p = Path(norm)
    if p.is_absolute():
        raise ValueError(f"禁止绝对路径: {rel}")
    return p


def infer_service_for_path(rel_posix: str) -> str:
    for prefix, svc in DEFAULT_SERVICE_MAP:
        if rel_posix == prefix or rel_posix.startswith(prefix + "/"):
            return svc
    return ""


def split_cdc_chunks(data: bytes, min_chunk: int = 1024, max_chunk: int = 16384) -> List[Tuple[int, int]]:
    """内容定义分块（CDC）：返回 [(offset, length), ...]，抗字节位移。"""
    n = len(data)
    if n == 0:
        return []
    if n <= min_chunk:
        return [(0, n)]

    is_binary = b"\x00" in data[: min(n, 4096)]
    pattern = BIN_SPLIT_RE if is_binary else TEXT_SPLIT_RE
    chunks: List[Tuple[int, int]] = []
    start = 0
    while start < n:
        remaining = n - start
        if remaining <= min_chunk:
            chunks.append((start, remaining))
            break
        search_from = start + min_chunk
        search_end = min(n, start + max_chunk)
        m = pattern.search(data, search_from, search_end)
        end = m.end() if m is not None else search_end
        chunks.append((start, end - start))
        start = end
    return chunks


def create_chunk_delta(old_bytes: bytes, new_bytes: bytes) -> bytes:
    """生成 chunk_delta_v1 二进制差分补丁（zlib 压缩）。"""
    old_index: Dict[bytes, Tuple[int, int]] = {}
    for off, length in split_cdc_chunks(old_bytes):
        digest = hashlib.sha256(old_bytes[off : off + length]).digest()
        if digest not in old_index:
            old_index[digest] = (off, length)

    ops: List[Tuple[int, Any]] = []

    def push_copy(old_off: int, length: int) -> None:
        if length <= 0:
            return
        if ops and ops[-1][0] == OP_COPY:
            prev_off, prev_len = ops[-1][1]
            if prev_off + prev_len == old_off:
                ops[-1] = (OP_COPY, (prev_off, prev_len + length))
                return
        ops.append((OP_COPY, (old_off, length)))

    def push_insert(lit: bytes) -> None:
        if not lit:
            return
        if ops and ops[-1][0] == OP_INSERT:
            ops[-1][1].extend(lit)
        else:
            ops.append((OP_INSERT, bytearray(lit)))

    for off, length in split_cdc_chunks(new_bytes):
        piece = new_bytes[off : off + length]
        digest = hashlib.sha256(piece).digest()
        hit = old_index.get(digest)
        if hit is not None:
            push_copy(hit[0], hit[1])
        else:
            push_insert(piece)

    body = bytearray()
    body.extend(hashlib.sha256(old_bytes).digest())
    body.extend(hashlib.sha256(new_bytes).digest())
    body.extend(struct.pack("<QI", len(new_bytes), len(ops)))
    for op_type, payload in ops:
        if op_type == OP_COPY:
            old_off, length = payload
            body.extend(struct.pack("<BQQ", OP_COPY, old_off, length))
        else:
            lit_bytes = bytes(payload)
            body.extend(struct.pack("<BQ", OP_INSERT, len(lit_bytes)))
            body.extend(lit_bytes)

    return DELTA_MAGIC + zlib.compress(bytes(body), level=9)


def apply_chunk_delta(old_bytes: bytes, patch_bytes: bytes) -> bytes:
    """应用 chunk_delta_v1 补丁并严格校验前后 SHA256。"""
    if not patch_bytes.startswith(DELTA_MAGIC):
        raise ValueError("差分补丁头魔数不合法")
    body = zlib.decompress(patch_bytes[len(DELTA_MAGIC) :])
    if len(body) < 76:
        raise ValueError("差分补丁长度异常")

    want_old_sha = body[0:32]
    want_new_sha = body[32:64]
    new_size, op_count = struct.unpack("<QI", body[64:76])

    if hashlib.sha256(old_bytes).digest() != want_old_sha:
        raise ValueError("本地旧文件 SHA256 与补丁基线不匹配")

    pos = 76
    out = bytearray()
    old_len = len(old_bytes)
    for _ in range(op_count):
        if pos >= len(body):
            raise ValueError("差分补丁指令意外截断")
        op_type = body[pos]
        pos += 1
        if op_type == OP_COPY:
            if pos + 16 > len(body):
                raise ValueError("COPY 指令参数截断")
            old_off, length = struct.unpack("<QQ", body[pos : pos + 16])
            pos += 16
            if old_off + length > old_len:
                raise ValueError("COPY 偏移超出旧文件范围")
            out.extend(old_bytes[old_off : old_off + length])
        elif op_type == OP_INSERT:
            if pos + 8 > len(body):
                raise ValueError("INSERT 指令长度截断")
            (length,) = struct.unpack("<Q", body[pos : pos + 8])
            pos += 8
            if pos + length > len(body):
                raise ValueError("INSERT 数据段截断")
            out.extend(body[pos : pos + length])
            pos += length
        else:
            raise ValueError(f"未知差分操作码: {op_type}")

    result = bytes(out)
    if len(result) != new_size:
        raise ValueError(f"重建长度不匹配: 期望 {new_size} 实际 {len(result)}")
    if hashlib.sha256(result).digest() != want_new_sha:
        raise ValueError("差分重建后目标文件 SHA256 校验失败")
    return result


CUSTOMER_TARGET = "mtkmbox-opi5plus-bookworm-v2"
ORIGINS = ("https://mtkmbox-mtbloody.github.io/aiyolo-ota/opi5plus/v2/",
           "https://aiyolo-ota.pages.dev/opi5plus/v2/")


def customer_version(value):
    m = re.fullmatch(r"(0|[1-9][0-9]{0,7})[.](0|[1-9][0-9]{0,7})[.](0|[1-9][0-9]{0,7})(?:-rc([1-9][0-9]{0,7}))?", value)
    if not m:
        raise ValueError("无法识别客户版版本号")
    return (int(m[1]), int(m[2]), int(m[3]), int(m[4] or 100000000))


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise ValueError("更新源不接受重定向")


def fetch_resource(url: str, etag: str = "", timeout: int = 20) -> Tuple[int, bytes, str]:
    for origin in ORIGINS:
        if url.startswith(origin):
            other = ORIGINS[1] if origin == ORIGINS[0] else ORIGINS[0]
            try:
                return fetch_once(url, etag, min(timeout, 7))
            except (URLError, TimeoutError, ConnectionError):
                # A mirror has its own cache. Never retry a failed signature or hash.
                return fetch_once(other + url[len(origin):], "", timeout)
    return fetch_once(url, etag, timeout)


def fetch_once(url: str, etag: str, timeout: int) -> Tuple[int, bytes, str]:
    """支持本地路径、file:// 与 http(s):// 下载，支持 If-None-Match 返回 304。"""
    parsed = urlparse(url)
    is_win_drive = os.name == "nt" and len(parsed.scheme) == 1 and parsed.scheme.isalpha()
    if not is_win_drive and parsed.scheme not in ALLOWED_URL_SCHEMES:
        raise ValueError(f"不支持的 URL 协议: {parsed.scheme}")

    if parsed.scheme == "" or is_win_drive:
        p = Path(url)
        return 200, p.read_bytes(), f'"{sha256_file(p)[:16]}"'

    if parsed.scheme == "file":
        raw_path = parsed.path
        if os.name == "nt" and raw_path.startswith("/") and len(raw_path) > 2 and raw_path[2] == ":":
            raw_path = raw_path[1:]
        p = Path(raw_path)
        return 200, p.read_bytes(), f'"{sha256_file(p)[:16]}"'

    headers = {"User-Agent": "MtBox-OTA/1.0", "Accept-Encoding": "identity"}
    if etag:
        headers["If-None-Match"] = etag
    req = Request(url, headers=headers, method="GET")
    try:
        with build_opener(NoRedirect).open(req, timeout=timeout) as resp:
            limit = 2 << 20 if url.endswith(".json") else 64 << 20
            data = resp.read(limit + 1)
            if len(data) > limit:
                raise ValueError("更新文件超过限制")
            if resp.headers.get("Content-Encoding", "").lower() == "gzip":
                data = gzip.decompress(data)
            if len(data) > limit:
                raise ValueError("更新文件超过限制")
            return resp.status, data, resp.headers.get("ETag", "")
    except HTTPError as exc:
        if exc.code == 304:
            return 304, b"", etag
        raise


def resolve_asset_url(manifest_url: str, asset_url: str) -> str:
    parsed = urlparse(asset_url)
    if manifest_url.startswith("https://"):
        if parsed.scheme or parsed.netloc or not re.fullmatch(r"(?:blobs/[0-9a-f]{64}[.]gz|patches/[0-9a-f]{12}_to_[0-9a-f]{12}[.]cdelta)", asset_url):
            raise ValueError("仅接受同一更新目录的相对资源路径")
    if parsed.scheme in ("http", "https", "file"):
        return asset_url
    m_parsed = urlparse(manifest_url)
    if m_parsed.scheme in ("http", "https"):
        return urljoin(manifest_url, asset_url)
    if m_parsed.scheme == "file":
        raw_path = m_parsed.path
        if os.name == "nt" and raw_path.startswith("/") and len(raw_path) > 2 and raw_path[2] == ":":
            raw_path = raw_path[1:]
        return str((Path(raw_path).parent / asset_url).resolve())
    return str((Path(manifest_url).resolve().parent / asset_url).resolve())


def read_installed_version(install_dir: Path) -> str:
    vf = install_dir / "VERSION"
    if vf.is_file():
        return vf.read_text(encoding="utf-8").strip() or "0.0.0"
    return "0.0.0"


def build_update_plan(install_dir: Path, manifest: Dict[str, Any], manifest_url: str) -> Dict[str, Any]:
    """比对本地文件 SHA256 与远端清单，计算精确增量下载计划与省流比例。"""
    current_ver = read_installed_version(install_dir)
    target_ver = str(manifest.get("version", ""))
    files = manifest.get("files", [])
    if not isinstance(files, list) or not files:
        raise ValueError("更新清单 files 为空")

    if (install_dir / "bin/aiyolo-helper").is_file():
        paths = {str(entry["path"]) for entry in files}
        if manifest.get("target") != CUSTOMER_TARGET or manifest.get("arch") != "linux-arm64":
            raise ValueError("客户版拒绝不兼容更新包，请使用 Orange Pi 5 Plus 统一版更新源")
        if customer_version(target_ver) < customer_version(current_ver):
            raise ValueError("更新源版本较旧，降级请使用本机快照")
        if manifest_url.startswith(ORIGINS) and manifest.get("channel") != manifest_url.split("/")[-2]:
            raise ValueError("更新通道不匹配")
        if len(paths) != len(files) or "bin/aiyolo-helper" not in paths or not all(release_path(name) for name in paths):
            raise ValueError("客户版拒绝旧版源码包或不兼容更新，请等待原生版本发布")
    unchanged: List[Dict[str, Any]] = []
    patch_ops: List[Dict[str, Any]] = []
    full_ops: List[Dict[str, Any]] = []

    full_compressed_total = 0
    raw_total = 0
    incremental_download_bytes = 0
    services_to_restart: set[str] = set()

    for entry in files:
        rel = safe_rel_path(str(entry["path"]))
        rel_posix = rel.as_posix()
        target_sha = str(entry["sha256"]).lower()
        target_size = int(entry["size"])
        comp_size = int(entry.get("compressed_size", target_size))
        if (install_dir / rel).resolve() != install_dir.resolve() / rel:
            raise ValueError("更新目标不能经过符号链接")
        if not re.fullmatch("[a-f0-9]{64}", target_sha) or target_size < 0:
            raise ValueError("更新文件信息无效")
        if (install_dir / "bin/aiyolo-helper").is_file():
            if entry.get("mode") != ("0755" if rel_posix.startswith("bin/") else "0644"):
                raise ValueError("更新文件权限不匹配")
            if target_size > 192 << 20 or not 0 < comp_size <= 64 << 20:
                raise ValueError("更新文件过大，请联系发布方")
        raw_total += target_size
        full_compressed_total += comp_size

        local_path = install_dir / rel
        local_sha = sha256_file(local_path).lower() if local_path.is_file() else ""

        if local_sha == target_sha:
            unchanged.append({"path": rel_posix, "size": target_size})
            continue

        svc = infer_service_for_path(rel_posix)
        if svc:
            services_to_restart.add(svc)

        matched_patch = None
        if local_sha:
            for p in entry.get("patches", []) or []:
                if (
                    str(p.get("from_sha256", "")).lower() == local_sha
                    and p.get("format") == "chunk_delta_v1"
                ):
                    matched_patch = p
                    break

        if matched_patch is not None and int(matched_patch["size"]) < comp_size:
            p_size = int(matched_patch["size"])
            incremental_download_bytes += p_size
            patch_ops.append({
                "path": rel_posix,
                "mode": entry.get("mode", "0644"),
                "service": svc,
                "target_sha256": target_sha,
                "target_size": target_size,
                "patch_url": resolve_asset_url(manifest_url, str(matched_patch["url"])),
                "patch_size": p_size,
                "patch_sha256": str(matched_patch["patch_sha256"]).lower(),
                "full_compressed_size": comp_size,
            })
        else:
            incremental_download_bytes += comp_size
            full_ops.append({
                "path": rel_posix,
                "mode": entry.get("mode", "0644"),
                "service": svc,
                "target_sha256": target_sha,
                "target_size": target_size,
                "url": resolve_asset_url(manifest_url, str(entry["url"])),
                "compression": entry.get("compression", "gzip"),
                "download_size": comp_size,
            })

    has_changes = bool(patch_ops or full_ops) or (target_ver != current_ver)
    saved_bytes = max(0, full_compressed_total - incremental_download_bytes)
    saved_pct = round((saved_bytes / full_compressed_total) * 100.0, 1) if full_compressed_total > 0 else 0.0

    return {
        "has_update": has_changes,
        "current_version": current_ver,
        "target_version": target_ver,
        "channel": manifest.get("channel", "stable"),
        "released_at": manifest.get("released_at", ""),
        "release_notes": manifest.get("release_notes", ""),
        "unchanged_count": len(unchanged),
        "patch_count": len(patch_ops),
        "full_count": len(full_ops),
        "raw_total_bytes": raw_total,
        "full_package_bytes": full_compressed_total,
        "incremental_download_bytes": incremental_download_bytes,
        "saved_bytes": saved_bytes,
        "saved_pct": saved_pct,
        "services_to_restart": order_services_for_restart(list(services_to_restart)),
        "patch_files": patch_ops,
        "full_files": full_ops,
    }


def release_path(name: str) -> bool:
    return bool(re.fullmatch(
        r"bin/aiyolo-(?:ctl|vision|mtkmbox|helper)|runtime/lib/lib(?:rknnrt|rga)[.]so|runtime/python/deps[.]zip|"
        r"web/(?:dist/)?(?:(?:index|track)[.]html|three-license[.]txt|mt-logo[.]png|"
        r"(?:assets/)?[A-Za-z0-9_-]+[.](?:js|css|woff2|png|webp|jpg|svg|wasm))",
        name,
    ))


def check_publish_tree(root: Path) -> List[Path]:
    files = []
    for path in sorted(root.rglob("*")):
        rel = path.relative_to(root)
        if path.is_symlink():
            raise SystemExit(f"拒绝发布符号链接: {rel}")
        if path.is_dir() or "__pycache__" in rel.parts or path.suffix in (".pyc", ".pyo"):
            continue
        if rel.as_posix() == "VERSION" or rel.as_posix().startswith(".ota_"):
            continue
        if not path.is_file() or not release_path(rel.as_posix()):
            raise SystemExit(f"不在 OTA 发布清单内: {rel}")
        if rel.parts[0] == "web" and b"sourceMappingURL=" in path.read_bytes():
            raise SystemExit(f"前端包含源码映射: {rel}")
        files.append(path)
    if not files:
        raise SystemExit("没有可发布的文件")
    return files


def cmd_publish(args: argparse.Namespace) -> int:
    """扫描新版发布目录，可选对比旧版目录生成 chunk_delta_v1 差分补丁与 update-manifest.json。"""
    new_dir = Path(args.new_dir).resolve()
    out_dir = Path(args.out_dir).resolve()
    prev_dir = Path(args.prev_dir).resolve() if args.prev_dir else None
    if not new_dir.is_dir():
        raise SystemExit(f"找不到新版目录: {new_dir}")

    if new_dir == out_dir or new_dir in out_dir.parents:
        raise SystemExit("输出目录不能位于发布输入内")
    publish_files = check_publish_tree(new_dir)
    if (new_dir / "bin/aiyolo-helper").is_file() and out_dir.exists() and any(out_dir.iterdir()):
        raise SystemExit("客户版 OTA 请使用新的空目录，避免原有文件随发布泄漏")
    blobs_dir = out_dir / "blobs"
    patches_dir = out_dir / "patches"
    blobs_dir.mkdir(parents=True, exist_ok=True)
    patches_dir.mkdir(parents=True, exist_ok=True)

    base_url = args.base_url.rstrip("/")
    files_meta: List[Dict[str, Any]] = []
    total_raw = 0
    total_gz = 0
    total_inc_from_prev = 0

    for fpath in publish_files:
        rel = fpath.relative_to(new_dir)
        rel_posix = rel.as_posix()
        raw = fpath.read_bytes()
        sha = sha256_bytes(raw)
        gz = gzip.compress(raw, compresslevel=9)
        blob_rel = f"blobs/{sha}.gz"
        blob_path = out_dir / blob_rel
        if not blob_path.exists():
            blob_path.write_bytes(gz)

        total_raw += len(raw)
        total_gz += len(gz)

        mode_str = "0755" if (rel_posix.startswith("bin/") or rel_posix.endswith(".sh")) else "0644"
        patches_list: List[Dict[str, Any]] = []

        if prev_dir is not None:
            old_file = prev_dir / rel
            if old_file.is_file():
                old_raw = old_file.read_bytes()
                old_sha = sha256_bytes(old_raw)
                if old_sha == sha:
                    pass  # 未变更，0 字节增量
                else:
                    delta = create_chunk_delta(old_raw, raw)
                    # 仅当差分补丁显著小于 gzip 全量（< 75%）才发布补丁，否则直接走单文件 gzip
                    if len(delta) < int(len(gz) * 0.75):
                        patch_sha = sha256_bytes(delta)
                        patch_rel = f"patches/{old_sha[:12]}_to_{sha[:12]}.cdelta"
                        (out_dir / patch_rel).write_bytes(delta)
                        patches_list.append({
                            "from_sha256": old_sha,
                            "format": "chunk_delta_v1",
                            "url": f"{base_url}/{patch_rel}" if base_url else patch_rel,
                            "size": len(delta),
                            "patch_sha256": patch_sha,
                        })
                        total_inc_from_prev += len(delta)
                    else:
                        total_inc_from_prev += len(gz)
            else:
                total_inc_from_prev += len(gz)
        else:
            total_inc_from_prev += len(gz)

        files_meta.append({
            "path": rel_posix,
            "sha256": sha,
            "size": len(raw),
            "mode": mode_str,
            "service": infer_service_for_path(rel_posix),
            "url": f"{base_url}/{blob_rel}" if base_url else blob_rel,
            "compression": "gzip",
            "compressed_size": len(gz),
            "patches": patches_list,
        })

    manifest = {
        "schema_version": "1.0",
        "version": args.version,
        "channel": args.channel,
        "arch": args.arch,
        "released_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "release_notes": args.notes,
        "files": files_meta,
    }
    if (new_dir / "bin/aiyolo-helper").is_file():
        customer_version(args.version)
        if args.arch != "linux-arm64" or base_url or not args.sign_key:
            raise SystemExit("客户版需要 ARM64、签名和相对更新路径")
        manifest["target"] = CUSTOMER_TARGET
    signed = False
    if getattr(args, "sign_key", ""):
        seed = load_hex_key(args.sign_key, 32)
        sig = ed25519_sign(seed, canonical_manifest_bytes(manifest))
        manifest["signature_alg"] = "ed25519"
        manifest["signature"] = sig.hex()
        signed = True
    manifest_path = out_dir / "update-manifest.json"
    manifest_path.write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    saved_pct = round((1.0 - total_inc_from_prev / total_gz) * 100.0, 1) if total_gz > 0 else 0.0
    summary = {
        "ok": True,
        "version": args.version,
        "manifest_path": str(manifest_path),
        "signed": signed,
        "file_count": len(files_meta),
        "raw_total_bytes": total_raw,
        "full_gzip_bytes": total_gz,
        "incremental_from_prev_bytes": total_inc_from_prev,
        "saved_pct": saved_pct,
    }
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0


def cmd_keygen(args: argparse.Namespace) -> int:
    seed = os.urandom(32)
    pub = ed25519_public_key(seed)
    priv_hex = seed.hex()
    pub_hex = pub.hex()
    if args.priv_out:
        p = Path(args.priv_out)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(priv_hex + "\n", encoding="utf-8")
        if os.name != "nt":
            os.chmod(p, 0o600)
    if args.pub_out:
        p = Path(args.pub_out)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(pub_hex + "\n", encoding="utf-8")
    print(json.dumps({
        "ok": True,
        "alg": "ed25519",
        "public_key_hex": pub_hex,
        "priv_out": args.priv_out or "(printed_not_saved)",
        "pub_out": args.pub_out or "(stdout_only)",
    }, ensure_ascii=False, indent=2))
    return 0


def cmd_check(args: argparse.Namespace) -> int:
    install_dir = Path(args.install_dir).resolve()
    if getattr(args, "require_https", False) and not args.manifest_url.lower().startswith("https://"):
        raise SystemExit("安全模式已开启 --require-https，拒绝非 HTTPS 更新清单地址")
    status, data, new_etag = fetch_resource(args.manifest_url, etag=args.etag or "")
    if status == 304:
        print(json.dumps({
            "not_modified": True,
            "has_update": False,
            "etag": new_etag,
            "current_version": read_installed_version(install_dir),
        }, ensure_ascii=False, indent=2))
        return 0
    manifest = json.loads(data.decode("utf-8"))
    sig_verified = verify_manifest_signature_if_configured(manifest, getattr(args, "pubkey", ""))
    plan = build_update_plan(install_dir, manifest, args.manifest_url)
    plan["manifest_sha256"] = sha256_bytes(canonical_manifest_bytes(manifest))
    plan["not_modified"] = False
    plan["etag"] = new_etag
    plan["signature_verified"] = sig_verified
    print(json.dumps(plan, ensure_ascii=False, indent=2))
    return 0


def cmd_apply(args: argparse.Namespace) -> int:
    install_dir = Path(args.install_dir).resolve()
    backup_root = Path(args.backup_dir).resolve()
    install_dir.mkdir(parents=True, exist_ok=True)
    backup_root.mkdir(parents=True, exist_ok=True)

    if getattr(args, "require_https", False) and not args.manifest_url.lower().startswith("https://"):
        emit_event(0, "error", "安全模式已开启 --require-https，拒绝非 HTTPS 更新源")
        return 2

    emit_event(5, "fetch_manifest", f"正在拉取增量更新清单: {args.manifest_url}")
    status, data, _ = fetch_resource(args.manifest_url)
    if status != 200:
        emit_event(0, "error", f"拉取更新清单失败，HTTP {status}")
        return 2

    manifest = json.loads(data.decode("utf-8"))
    try:
        sig_verified = verify_manifest_signature_if_configured(manifest, getattr(args, "pubkey", ""))
    except Exception as exc:
        emit_event(0, "error", f"更新清单验签未通过，已中止升级: {exc}")
        return 3
    expected = getattr(args, "expected_manifest", "")
    if expected and expected != sha256_bytes(canonical_manifest_bytes(manifest)):
        emit_event(0, "error", "更新清单已变化，请重新检查后再安装")
        return 3
    if sig_verified:
        emit_event(10, "verify_signature", "Ed25519 公钥验签通过（清单来源可信且未被篡改）")

    try:
        plan = build_update_plan(install_dir, manifest, args.manifest_url)
    except ValueError as exc:
        emit_event(0, "error", str(exc))
        return 3
    if not plan["has_update"]:
        emit_event(100, "done", f"当前已是最新版本 {plan['current_version']}，无需下载（0 B）", plan=plan)
        return 0

    emit_event(
        15,
        "plan_ready",
        (
            f"准备增量升级 {plan['current_version']} -> {plan['target_version']}："
            f"跳过 {plan['unchanged_count']} 个未变文件，二进制差分 {plan['patch_count']} 个，"
            f"单文件更新 {plan['full_count']} 个，本次仅需下载 {plan['incremental_download_bytes']} 字节"
            f"（较全量节省 {plan['saved_pct']}% 流量）"
        ),
        plan=plan,
    )

    needed = sum(item["target_size"] for item in plan["full_files"] + plan["patch_files"])
    needed += sum((install_dir / item["path"]).stat().st_size for item in plan["full_files"] + plan["patch_files"]
                  if (install_dir / item["path"]).is_file())
    if shutil.disk_usage(install_dir).free < needed + (32 << 20):
        emit_event(0, "error", "可用空间不足，请预留更新与回滚空间")
        return 4
    staging_dir = install_dir / ".ota_staging" / f"v_{plan['target_version']}_{int(time.time())}"
    staging_dir.mkdir(parents=True, exist_ok=True)
    total_ops = max(1, len(plan["patch_files"]) + len(plan["full_files"]))
    done_ops = 0
    downloaded_bytes = 0
    staged_files: List[Tuple[str, Path, str]] = []
    pending = backup_root / ".pending"
    if pending.exists():
        raise ValueError("上次安装被中断，请重启设备恢复快照")

    try:
        # 1. 下载并应用二进制差分补丁
        for item in plan["patch_files"]:
            rel_posix = item["path"]
            rel_path = safe_rel_path(rel_posix)
            emit_event(
                20 + int(55 * done_ops / total_ops),
                "download_patch",
                f"正在下载二进制差分补丁: {rel_posix} ({item['patch_size']} B，全量 {item['full_compressed_size']} B)",
            )
            _, patch_data, _ = fetch_resource(item["patch_url"])
            downloaded_bytes += len(patch_data)
            if sha256_bytes(patch_data) != item["patch_sha256"]:
                raise RuntimeError(f"差分补丁 SHA256 校验失败: {rel_posix}")
            old_bytes = (install_dir / rel_path).read_bytes()
            rebuilt = apply_chunk_delta(old_bytes, patch_data)
            if sha256_bytes(rebuilt) != item["target_sha256"]:
                raise RuntimeError(f"差分重建目标 SHA256 不一致: {rel_posix}")
            dst_stage = staging_dir / rel_path
            dst_stage.parent.mkdir(parents=True, exist_ok=True)
            dst_stage.write_bytes(rebuilt)
            staged_files.append((rel_posix, dst_stage, str(item["mode"])))
            done_ops += 1

        # 2. 下载改动且无补丁的压缩单文件
        for item in plan["full_files"]:
            rel_posix = item["path"]
            rel_path = safe_rel_path(rel_posix)
            emit_event(
                20 + int(55 * done_ops / total_ops),
                "download_blob",
                f"正在下载增量单文件: {rel_posix} ({item['download_size']} B)",
            )
            _, raw_dl, _ = fetch_resource(item["url"])
            downloaded_bytes += len(raw_dl)
            content = gzip.decompress(raw_dl) if item.get("compression") == "gzip" else raw_dl
            if len(content) != item["target_size"] or sha256_bytes(content) != item["target_sha256"]:
                raise RuntimeError(f"单文件下载 SHA256 校验失败: {rel_posix}")
            dst_stage = staging_dir / rel_path
            dst_stage.parent.mkdir(parents=True, exist_ok=True)
            dst_stage.write_bytes(content)
            staged_files.append((rel_posix, dst_stage, str(item["mode"])))
            done_ops += 1

        if args.dry_run:
            emit_event(
                100,
                "done",
                f"[DRY-RUN] 全部 {len(staged_files)} 个增量文件已验证通过，未改动运行目录",
                downloaded_bytes=downloaded_bytes,
                target_version=plan["target_version"],
            )
            return 0

        # 3. 备份受影响的旧文件（用于原子回滚）
        snap_name = f"ota_{time.strftime('%Y%m%d_%H%M%S')}_{plan['current_version']}"
        snap_name += "_" + str(time.time_ns())
        snap_dir = backup_root / snap_name
        snap_dir.mkdir(parents=True, exist_ok=True)
        existed_files: List[str] = []
        added_files: List[str] = []

        emit_event(82, "backup", f"正在备份旧版文件快照至 {snap_name}...")
        for rel_posix, _, _ in staged_files:
            live_file = install_dir / safe_rel_path(rel_posix)
            if live_file.is_file():
                bak_file = snap_dir / "files" / safe_rel_path(rel_posix)
                bak_file.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(live_file, bak_file)
                existed_files.append(rel_posix)
            else:
                added_files.append(rel_posix)

        snap_meta = {
            "snapshot": snap_name,
            "from_version": plan["current_version"],
            "to_version": plan["target_version"],
            "created_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            "existed_files": existed_files,
            "added_files": added_files,
            "services_to_restart": plan["services_to_restart"],
        }
        (snap_dir / "snapshot.json").write_text(json.dumps(snap_meta, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

        # Ensure the complete snapshot and journal reach disk before replacing files.
        (backup_root / ".new-pending").write_text(snap_name, encoding="utf-8")
        os.replace(backup_root / ".new-pending", pending)
        if hasattr(os, "sync"):
            os.sync()
        staged_files.sort(key=lambda item: item[0].endswith(".html"))
        # 4. 原子替换目标文件
        emit_event(90, "swap", f"校验全部通过，正在原子替换 {len(staged_files)} 个文件...")
        for rel_posix, stage_file, mode_str in staged_files:
            live_file = install_dir / safe_rel_path(rel_posix)
            live_file.parent.mkdir(parents=True, exist_ok=True)
            tmp_live = live_file.with_name(live_file.name + ".ota_tmp")
            shutil.copy2(stage_file, tmp_live)
            if os.name != "nt":
                try:
                    os.chmod(tmp_live, int(mode_str, 8))
                except ValueError:
                    pass
            os.replace(tmp_live, live_file)

        (install_dir / "VERSION").write_text(str(plan["target_version"]) + "\n", encoding="utf-8")

        # 5. 安全顺序重启受影响服务：先重启 vision/mtkmbox，发完 100% 完成事件后再异步重启 control
        restarted: List[str] = []
        if args.restart_services:
            restarted = trigger_safe_service_restarts(plan["services_to_restart"], emit_event)

        if hasattr(os, "sync"):
            os.sync()
        pending.unlink()
        emit_event(
            100,
            "done",
            f"增量更新完成：{plan['current_version']} -> {plan['target_version']}（实耗流量 {downloaded_bytes} B，节省 {plan['saved_pct']}%）",
            current_version=plan["target_version"],
            downloaded_bytes=downloaded_bytes,
            saved_pct=plan["saved_pct"],
            snapshot=snap_name,
            restarted_services=restarted,
        )
        if args.restart_services:
            schedule_control_self_restart(restarted)
        return 0
    except Exception as exc:
        if pending.exists():
            restore_pending(install_dir, backup_root)
            if args.restart_services:
                trigger_safe_service_restarts(plan["services_to_restart"])
        emit_event(0, "error", f"增量更新失败，已保留原版本: {exc}")
        return 5
    finally:
        shutil.rmtree(staging_dir, ignore_errors=True)


def restore_pending(install_dir, backup_root):
    marker = backup_root / ".pending"
    if not marker.is_file():
        return 0
    name = marker.read_text(encoding="utf-8").strip()
    if not re.fullmatch(r"ota_[0-9A-Za-z._-]+", name):
        raise ValueError("恢复标记无效")
    snap = backup_root / name
    if snap.is_symlink() or not (snap / "snapshot.json").is_file():
        raise ValueError("更新中断，找不到完整快照")
    return cmd_rollback(argparse.Namespace(install_dir=install_dir, snapshot_dir=snap, restart_services=False))


def cmd_rollback(args: argparse.Namespace) -> int:
    install_dir = Path(args.install_dir).resolve()
    snap_dir = Path(args.snapshot_dir).resolve()
    meta_file = snap_dir / "snapshot.json"
    if not meta_file.is_file():
        emit_event(0, "error", f"找不到回滚快照元数据: {meta_file}")
        return 2

    meta = json.loads(meta_file.read_text(encoding="utf-8"))
    emit_event(30, "rollback", f"正在回滚至版本 {meta['from_version']}...")
    touched_services: set[str] = set()
    for name in meta["existed_files"] + meta["added_files"]:
        if not release_path(name) or (install_dir / name).resolve() != install_dir / name:
            raise ValueError("非法回滚路径")
        if name in meta["existed_files"] and not (snap_dir / "files" / name).is_file():
            raise ValueError("快照文件缺失")
    marker = snap_dir.parent / ".pending"
    if not marker.exists():
        (snap_dir.parent / ".new-pending").write_text(snap_dir.name, encoding="utf-8")
        os.replace(snap_dir.parent / ".new-pending", marker)
    elif marker.read_text().strip() != snap_dir.name:
        raise ValueError("另有未完成的更新，请重启后重试")
    if hasattr(os, "sync"):
        os.sync()
    for rel_posix in meta.get("existed_files", []):
        rel_path = safe_rel_path(rel_posix)
        svc = infer_service_for_path(rel_path.as_posix())
        if svc:
            touched_services.add(svc)
        bak_file = snap_dir / "files" / rel_path
        live_file = install_dir / rel_path
        if bak_file.is_file():
            live_file.parent.mkdir(parents=True, exist_ok=True)
            tmp_live = live_file.with_name(live_file.name + ".ota_rb")
            shutil.copy2(bak_file, tmp_live)
            os.replace(tmp_live, live_file)

    for rel_posix in meta.get("added_files", []):
        rel_path = safe_rel_path(rel_posix)
        svc = infer_service_for_path(rel_path.as_posix())
        if svc:
            touched_services.add(svc)
        live_file = install_dir / rel_path
        if live_file.is_file():
            live_file.unlink()

    (install_dir / "VERSION").write_text(str(meta["from_version"]) + "\n", encoding="utf-8")
    if hasattr(os, "sync"):
        os.sync()
    marker.unlink()
    if hasattr(os, "sync"):
        os.sync()
    (snap_dir / "snapshot.json").rename(snap_dir / "restored.json")
    restarted: List[str] = []
    if getattr(args, "restart_services", False):
        restarted = trigger_safe_service_restarts(list(touched_services), emit_event)

    emit_event(
        100,
        "done",
        f"已回滚至版本 {meta['from_version']}",
        current_version=meta["from_version"],
        restarted_services=restarted,
    )
    if getattr(args, "restart_services", False):
        schedule_control_self_restart(restarted)
    return 0


def main(argv: Optional[List[str]] = None) -> int:
    parser = argparse.ArgumentParser(description="Mt血手算力盒子系统 省流在线增量更新工具")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_kg = sub.add_parser("keygen", help="生成 OTA Ed25519 签名密钥对（私钥离线保存，公钥部署至开发板）")
    p_kg.add_argument("--priv-out", default="", help="可选：保存 32 字节 hex 私钥路径（0600）")
    p_kg.add_argument("--pub-out", default="", help="可选：保存 32 字节 hex 公钥路径")

    p_pub = sub.add_parser("publish", help="生成增量更新清单、gzip 块与二进制差分补丁")
    p_pub.add_argument("--prev-dir", default="", help="上一版本目录（提供后自动生成二进制差分补丁）")
    p_pub.add_argument("--new-dir", required=True, help="新版本发布目录")
    p_pub.add_argument("--out-dir", required=True, help="静态服务器输出目录")
    p_pub.add_argument("--version", required=True, help="新版本号，如 1.1.0")
    p_pub.add_argument("--channel", default="stable", choices=["stable", "beta"])
    p_pub.add_argument("--arch", default="linux-arm64", choices=["linux-arm64", "noarch"])
    p_pub.add_argument("--base-url", default="", help="可选：远端前缀 URL（留空使用相对路径）")
    p_pub.add_argument("--notes", default="", help="更新日志说明")
    p_pub.add_argument("--sign-key", default="", help="可选：Ed25519 私钥 hex 或文件路径，为清单签名")

    p_chk = sub.add_parser("check", help="检查更新并计算增量下载流量")
    p_chk.add_argument("--install-dir", required=True)
    p_chk.add_argument("--manifest-url", required=True)
    p_chk.add_argument("--etag", default="")
    p_chk.add_argument("--pubkey", default="", help="可选：Ed25519 公钥 hex 或文件路径，强制验签")
    p_chk.add_argument("--require-https", action="store_true")

    p_app = sub.add_parser("apply", help="下载并原子应用增量更新")
    p_app.add_argument("--install-dir", required=True)
    p_app.add_argument("--manifest-url", required=True)
    p_app.add_argument("--backup-dir", required=True)
    p_app.add_argument("--dry-run", action="store_true")
    p_app.add_argument("--expected-manifest", default="")
    p_app.add_argument("--restart-services", action="store_true")
    p_app.add_argument("--pubkey", default="", help="可选：Ed25519 公钥 hex 或文件路径，强制验签")
    p_app.add_argument("--require-https", action="store_true")

    p_rb = sub.add_parser("rollback", help="从备份快照回滚上一版本")
    p_rb.add_argument("--install-dir", required=True)
    p_rb.add_argument("--snapshot-dir", required=True)
    p_rb.add_argument("--restart-services", action="store_true")

    recovery = sub.add_parser("recover")
    recovery.add_argument("--install-dir", required=True)
    recovery.add_argument("--backup-dir", required=True)
    args = parser.parse_args(argv)
    if args.cmd == "recover":
        return restore_pending(Path(args.install_dir), Path(args.backup_dir))
    if args.cmd == "keygen":
        return cmd_keygen(args)
    if args.cmd == "publish":
        return cmd_publish(args)
    if args.cmd == "check":
        try:
            return cmd_check(args)
        except (OSError, ValueError, KeyError, TypeError) as exc:
            print(f"无法检查更新，请检查网络和更新源。{exc}", file=sys.stderr)
            return 2
    if args.cmd == "apply":
        return cmd_apply(args)
    return cmd_rollback(args)


if __name__ == "__main__":
    sys.exit(main())
