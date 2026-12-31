#!/usr/bin/env python3
"""Package native bridgeSwarm Go binaries into PEP 427 platform-specific wheels.

Pure Python 3 stdlib only (no setuptools/wheel/build dependencies).
"""

from __future__ import annotations

import argparse
import base64
import hashlib
import re
import zipfile
from pathlib import Path

PACKAGE_NAME = "bridgeswarm"
REPO_URL = "https://github.com/cooodyli/bridgeSwarm"
RAW_BASE_URL = "https://raw.githubusercontent.com/cooodyli/bridgeSwarm"


def rewrite_readme_urls(readme_text: str, ref: str = "main") -> str:
    """Convert relative image/doc links in README.md to absolute GitHub URLs for PyPI."""
    raw_prefix = f"{RAW_BASE_URL}/{ref}"
    blob_prefix = f"{REPO_URL}/blob/{ref}"

    def is_relative(url: str) -> bool:
        u = url.strip()
        return bool(u) and not u.startswith(("http://", "https://", "mailto:", "data:", "#", "/"))

    def to_raw(url: str) -> str:
        clean = url.strip().lstrip("./")
        # PyPI's image proxy renders PNG more reliably than complex SVG banners.
        if clean == "docs/assets/banner.svg":
            clean = "docs/assets/banner.png"
        return f"{raw_prefix}/{clean}"

    def to_blob(url: str) -> str:
        clean = url.strip().lstrip("./")
        return f"{blob_prefix}/{clean}"

    # 1. HTML img src="..."
    text = re.sub(
        r'(<img\b[^>]*?\bsrc=")([^"]+)(")',
        lambda m: f"{m.group(1)}{to_raw(m.group(2))}{m.group(3)}" if is_relative(m.group(2)) else m.group(0),
        readme_text,
    )
    # 2. HTML anchor href="..."
    text = re.sub(
        r'(<a\b[^>]*?\bhref=")([^"]+)(")',
        lambda m: f"{m.group(1)}{to_blob(m.group(2))}{m.group(3)}" if is_relative(m.group(2)) else m.group(0),
        text,
    )
    # 3. Markdown images ![alt](url)
    text = re.sub(
        r'(!\[[^\]]*\]\()([^)\s]+)(\))',
        lambda m: f"{m.group(1)}{to_raw(m.group(2))}{m.group(3)}" if is_relative(m.group(2)) else m.group(0),
        text,
    )
    # 4. Markdown links [text](url) (not preceded by !)
    text = re.sub(
        r'((?<!!)\[[^\]]*\]\()([^)\s]+)(\))',
        lambda m: f"{m.group(1)}{to_blob(m.group(2))}{m.group(3)}" if is_relative(m.group(2)) else m.group(0),
        text,
    )
    return text

PLATFORM_TARGETS = [
    ("bswarm-darwin-arm64", "macosx_11_0_arm64", False),
    ("bswarm-darwin-amd64", "macosx_10_15_x86_64", False),
    ("bswarm-linux-amd64", "manylinux_2_17_x86_64", False),
    ("bswarm-linux-arm64", "manylinux_2_17_aarch64", False),
    ("bswarm-windows-amd64.exe", "win_amd64", True),
    ("bswarm-windows-arm64.exe", "win_arm64", True),
]


def normalize_pep440(raw: str) -> str:
    """Normalize a git tag or describe string into a strict PEP 440 version."""
    v = raw.strip()
    if v.startswith(("v", "V")):
        v = v[1:]
    v = re.sub(r"-dirty$", "", v)

    # Exact semver / PEP 440 release (e.g. 0.1.0, 1.2.3, 0.1.0a1, 0.1.0.dev2)
    if re.fullmatch(r"\d+(?:\.\d+)*(?:(?:a|b|rc)\d+)?(?:\.post\d+)?(?:\.dev\d+)?", v):
        return v

    # git describe format: 0.1.0-3-gabcdef -> 0.1.0.dev3
    m = re.match(r"^(\d+(?:\.\d+)*)-(\d+)-g[0-9a-fA-F]+$", v)
    if m:
        return f"{m.group(1)}.dev{m.group(2)}"

    # Prerelease hyphen forms: 0.1.0-rc.1 -> 0.1.0rc1, 0.1.0-alpha.2 -> 0.1.0a2
    m = re.match(r"^(\d+(?:\.\d+)*)-(alpha|a|beta|b|rc)\.?(\d+)$", v, re.IGNORECASE)
    if m:
        kind = m.group(2).lower()
        kind = {"alpha": "a", "beta": "b"}.get(kind, kind)
        return f"{m.group(1)}{kind}{m.group(3)}"

    # Leading numeric version with arbitrary suffix -> <num>.dev0
    m = re.match(r"^(\d+(?:\.\d+)*)", v)
    if m:
        return f"{m.group(1)}.dev0"

    # Bare git commit hash fallback
    return "0.0.0.dev0"


def record_entry(arcname: str, data: bytes) -> str:
    digest = hashlib.sha256(data).digest()
    b64 = base64.urlsafe_b64encode(digest).rstrip(b"=").decode("ascii")
    return f"{arcname},sha256={b64},{len(data)}"


def write_zip_bytes(
    zf: zipfile.ZipFile,
    arcname: str,
    data: bytes,
    executable: bool = False,
) -> str:
    info = zipfile.ZipInfo(arcname)
    info.compress_type = zipfile.ZIP_DEFLATED
    mode = 0o100755 if executable else 0o100644
    info.external_attr = mode << 16
    zf.writestr(info, data)
    return record_entry(arcname, data)


def build_init_py(version: str, is_windows: bool) -> bytes:
    bin_name = "bswarm.exe" if is_windows else "bswarm"
    content = f'''"""bridgeSwarm multi-agent swarm orchestration CLI, MCP server & Hive Board."""

from __future__ import annotations

import shutil
import sys
import sysconfig
from pathlib import Path

__version__ = "{version}"


def get_binary_path() -> str:
    """Return the absolute path to the installed native bswarm binary."""
    candidates = [
        Path(sys.executable).parent / "{bin_name}",
        Path(sysconfig.get_path("scripts") or "") / "{bin_name}",
    ]
    for candidate in candidates:
        if candidate.is_file():
            return str(candidate)
    found = shutil.which("{bin_name}") or shutil.which("bswarm")
    if found:
        return found
    raise FileNotFoundError(f"Could not locate {bin_name} in {{Path(sys.executable).parent}} or PATH")
'''
    return content.encode("utf-8")


def build_metadata(version: str, readme_text: str) -> bytes:
    lines = [
        "Metadata-Version: 2.1",
        f"Name: {PACKAGE_NAME}",
        f"Version: {version}",
        "Summary: Multi-agent swarm orchestration engine, MCP server, CLI, and unified Hive Board",
        "Requires-Python: >=3.8",
        f"Project-URL: Homepage, {REPO_URL}",
        f"Project-URL: Repository, {REPO_URL}",
        "Description-Content-Type: text/markdown",
        "",
        readme_text.strip(),
        "",
    ]
    return "\n".join(lines).encode("utf-8")


def build_wheel_file(platform_tag: str) -> bytes:
    lines = [
        "Wheel-Version: 1.0",
        "Generator: bridgeSwarm build_wheels.py",
        "Root-Is-Purelib: false",
        f"Tag: py3-none-{platform_tag}",
        "",
    ]
    return "\n".join(lines).encode("utf-8")


def build_single_wheel(
    binary_path: Path,
    platform_tag: str,
    is_windows: bool,
    version: str,
    out_dir: Path,
    readme_text: str,
) -> Path:
    wheel_name = f"{PACKAGE_NAME}-{version}-py3-none-{platform_tag}.whl"
    wheel_path = out_dir / wheel_name
    dist_info = f"{PACKAGE_NAME}-{version}.dist-info"
    data_scripts = f"{PACKAGE_NAME}-{version}.data/scripts"

    binary_bytes = binary_path.read_bytes()
    records: list[str] = []

    with zipfile.ZipFile(wheel_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        # 1. Python package module
        records.append(
            write_zip_bytes(zf, f"{PACKAGE_NAME}/__init__.py", build_init_py(version, is_windows))
        )

        # 2. Native scripts (bswarm + bridgeswarm)
        if is_windows:
            records.append(write_zip_bytes(zf, f"{data_scripts}/bswarm.exe", binary_bytes, executable=True))
            records.append(write_zip_bytes(zf, f"{data_scripts}/bridgeswarm.exe", binary_bytes, executable=True))
        else:
            records.append(write_zip_bytes(zf, f"{data_scripts}/bswarm", binary_bytes, executable=True))
            shim = b'#!/bin/sh\nexec "$(dirname "$0")/bswarm" "$@"\n'
            records.append(write_zip_bytes(zf, f"{data_scripts}/bridgeswarm", shim, executable=True))

        # 3. dist-info metadata
        records.append(write_zip_bytes(zf, f"{dist_info}/METADATA", build_metadata(version, readme_text)))
        records.append(write_zip_bytes(zf, f"{dist_info}/WHEEL", build_wheel_file(platform_tag)))

        # 4. RECORD (self-entry has empty hash and size)
        record_arcname = f"{dist_info}/RECORD"
        records.append(f"{record_arcname},,")
        write_zip_bytes(zf, record_arcname, ("\n".join(records) + "\n").encode("utf-8"))

    return wheel_path


def main() -> int:
    parser = argparse.ArgumentParser(description="Build PEP 427 platform wheels for bridgeSwarm")
    parser.add_argument("--version", required=True, help="Release version (e.g. v0.1.0 or 0.1.0)")
    parser.add_argument("--dist-dir", default="dist", help="Directory containing cross-compiled bswarm binaries")
    parser.add_argument("--out-dir", default="dist/wheels", help="Output directory for .whl files")
    parser.add_argument("--readme", default="README.md", help="Path to README.md for wheel metadata")
    args = parser.parse_args()

    version = normalize_pep440(args.version)
    dist_dir = Path(args.dist_dir)
    out_dir = Path(args.out_dir)
    out_dir.mkdir(parents=True, exist_ok=True)

    readme_path = Path(args.readme)
    readme_ref = args.version.strip() if args.version.strip().startswith("v") else "main"
    readme_text = (
        rewrite_readme_urls(readme_path.read_text(encoding="utf-8"), ref=readme_ref)
        if readme_path.is_file()
        else "bridgeSwarm CLI and Hive Board."
    )

    built: list[Path] = []
    for bin_name, plat_tag, is_windows in PLATFORM_TARGETS:
        bin_path = dist_dir / bin_name
        if not bin_path.is_file():
            continue
        whl = build_single_wheel(bin_path, plat_tag, is_windows, version, out_dir, readme_text)
        built.append(whl)
        print(f"Built {whl}")

    if not built:
        raise SystemExit(f"No binaries found in {dist_dir}; run `make cross-build` first.")

    return 0


if __name__ == "__main__":
    raise SystemExit(main())
