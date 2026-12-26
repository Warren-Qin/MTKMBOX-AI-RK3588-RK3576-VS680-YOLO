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

"""Build one signed public notice locally. Does not upload or modify OTA manifests."""
import argparse
import base64
import io
import json
import os
import re
import stat
import sys
from datetime import datetime, timezone
from pathlib import Path

from package_customer import PUBLIC_KEY, ROOT, check

sys.path.insert(0, str(ROOT / "scripts" / "board"))
from ota_updater import ed25519_sign, ed25519_verify, load_hex_key

DOMAIN = b"MTKMBOX-NOTICE-V1\0"


def prepare(source, picture, markers):
    if source == {"enabled": False} and source["enabled"] is False:
        return source
    if set(source) - {"enabled", "title", "body", "website", "starts", "ends", "versions"}:
        raise ValueError("公告包含未知字段")
    if source.get("enabled") is not True or type(source.get("website", False)) is not bool:
        raise ValueError("请确认公告开关和官网开关")
    for name, limit in (("title", 64), ("body", 1200)):
        value = source.get(name)
        if not isinstance(value, str) or not value.strip() or len(value) > limit:
            raise ValueError(f"请检查 {name}，最多 {limit} 字")
        check(name, value.encode(), markers)
    versions = source.get("versions", [])
    if not isinstance(versions, list) or any(not re.fullmatch(r"\d+\.\d+\.\d+(?:-rc\d+)?", v) for v in versions):
        raise ValueError("版本号需使用完整版本号列表")
    for field in ("starts", "ends"):
        if field in source:
            t = datetime.fromisoformat(source[field].replace("Z", "+00:00"))
            if t.tzinfo is None:
                raise ValueError("公告时间必须包含时区")
            source[field] = t.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    if "starts" in source and "ends" in source and source["ends"] <= source["starts"]:
        raise ValueError("结束时间须晚于开始时间")
    if picture:
        from PIL import Image, ImageOps
        with Image.open(picture, formats=["PNG", "JPEG"]) as im:
            if im.width * im.height > 24000000:
                raise ValueError("配图尺寸过大")
            thumb = ImageOps.exif_transpose(im).convert("RGB")
            thumb.thumbnail((1600, 1200))
            # Create a new pixel-only image to omit EXIF, location and file metadata.
            output = io.BytesIO()
            Image.frombytes("RGB", thumb.size, thumb.tobytes()).save(output, "JPEG", quality=84, optimize=True)
        source["image"] = base64.b64encode(output.getvalue()).decode("ascii")
    return source


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    cli.add_argument("input", type=Path)
    cli.add_argument("output", type=Path)
    cli.add_argument("--sign-key", type=Path, required=True)
    cli.add_argument("--private-markers", type=Path, required=True)
    cli.add_argument("--image", type=Path)
    args = cli.parse_args()
    markers = [v.strip() for v in args.private_markers.read_bytes().splitlines() if v.strip()]
    if not markers:
        cli.error("缺少本地隐私检查项")
    payload = prepare(json.loads(args.input.read_text(encoding="utf-8")), args.image, markers)
    encoded = json.dumps(payload, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode()
    st = args.sign_key.lstat()
    if not stat.S_ISREG(st.st_mode) or st.st_mode & 0o077 or st.st_uid != os.getuid():
        cli.error("需使用本人独占的签名密钥文件")
    signature = ed25519_sign(load_hex_key(str(args.sign_key), 32), DOMAIN + encoded)
    if not ed25519_verify(bytes.fromhex(PUBLIC_KEY.decode()), DOMAIN + encoded, signature):
        cli.error("签名与客户版公钥不符")
    data = b'{"payload":' + encoded + b',"signature":"' + signature.hex().encode() + b'"}\n'
    if len(data) > 384 * 1024:
        cli.error("公告配图过大，请先压缩")
    with args.output.open("xb") as f:
        f.write(data)
    print("公告已签名并验签，请复核后仅发布 notice.json")


if __name__ == "__main__":
    main()
