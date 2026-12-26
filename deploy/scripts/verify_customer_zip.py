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

"""Check an RC3-style release ZIP against a *separately audited* offline image."""
import argparse
import hashlib
from pathlib import Path
import re
import stat
import zipfile

if __package__:
    from .package_customer import check
else:
    from package_customer import check


def digest(stream, deny=()):
    result = hashlib.sha256()
    tail = b""
    overlap = max(map(len, deny), default=1) - 1
    while block := stream.read(4 << 20):
        result.update(block)
        if deny:
            data = tail + block
            if any(s in data for s in deny):
                raise ValueError("发现本机标识，拒绝发布")
            tail = data[-overlap:] if overlap else b""
    return result.hexdigest()


def audit_zip(path, reviewed_sha, markers):
    if not markers or not re.fullmatch("[a-f0-9]{64}", reviewed_sha):
        raise ValueError("请提供独立审核的镜像摘要和隐私标识")
    if not re.fullmatch(r"MTKMBOX-OrangePi5Plus-Bookworm-\d+\.\d+\.\d+(?:-rc\d+)?\.zip", path.name):
        raise ValueError("发布文件名不符合客户镜像规则")
    image = path.stem + ".img"
    with zipfile.ZipFile(path) as z:
        if z.comment or len(z.infolist()) != 4 or set(z.namelist()) != {
                image, "START-HERE.txt", "CHANGELOG.txt", "IMAGE-SHA256.txt"}:
            raise ValueError("ZIP 中的文件列表异常")
        for info in z.infolist():
            if info.comment or info.flag_bits & 1 or not stat.S_ISREG(info.external_attr >> 16):
                raise ValueError("禁止文件注释、加密条目和链接")
            # Only ZIP64 sizes/offsets are accepted in metadata.
            if info.extra and (info.extra[:2] != b"\x01\0" or len(info.extra) not in (12, 20, 28)
                               or int.from_bytes(info.extra[2:4], "little") != len(info.extra)-4):
                raise ValueError("ZIP 条目带有未审核的附加信息")
            if info.filename != image:
                if info.file_size > 128 << 10:
                    raise ValueError("文本附件过大")
                data = z.read(info)
                data.decode("utf-8")
                check(info.filename, data, markers)
        if z.read("IMAGE-SHA256.txt").decode().split() != [reviewed_sha, image]:
            raise ValueError("包内校验文件与已审核镜像不符")
        with z.open(image) as stream:
            if digest(stream, markers) != reviewed_sha:
                raise ValueError("镜像与审核版本不符")
    with path.open("rb") as f:
        return digest(f)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("zip", type=Path)
    parser.add_argument("--reviewed-sha256", required=True)
    parser.add_argument("--private-markers", type=Path, required=True)
    args = parser.parse_args()
    markers = [s.strip() for s in args.private_markers.read_bytes().splitlines() if s.strip()]
    print(audit_zip(args.zip, args.reviewed_sha256, markers), "  ", args.zip.name, sep="")
