"""Check explicit release input hashes, then assemble the offline installer payload."""
import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import shutil
import stat
import struct
import tomllib
import zipfile

ADDON = "swage_studio"
SHA = re.compile(r"[0-9a-f]{64}\Z")
VERSION = re.compile(r"(?:0|[1-9][0-9]{0,8})(?:\.(?:0|[1-9][0-9]{0,8})){2}\Z")
MAX_ARCHIVE = 8 * 1024 * 1024
MAX_TOTAL = 24 * 1024 * 1024
REQUIRED = {"__init__.py", "workspace.py", "studio_ui.py"}
PERMITTED = {".py", ".txt", ".md", ".json", ".png", ".jpg", ".svg", ".toml"}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def pinned(path, expected, maximum):
    if not SHA.fullmatch(expected):
        raise ValueError("expect a lowercase SHA-256 from the verified source handoff")
    if not path.is_file() or path.stat().st_size > maximum:
        raise ValueError(f"bad input path or size: {path.name}")
    data = path.read_bytes()
    if not data or len(data) > maximum or digest(data) != expected:
        raise ValueError(f"SHA-256 mismatch: {path.name}")
    return data


def addon_paths(path):
    with zipfile.ZipFile(path) as z:
        entries = z.infolist()
        if not 3 <= len(entries) <= 155 or sum(e.file_size for e in entries) > MAX_TOTAL:
            raise ValueError("add-on archive exceeds file count or uncompressed size limit")
        seen, contents = set(), {}
        for entry in entries:
            if entry.flag_bits & 1:
                raise ValueError("encrypted add-on entries are unsupported")
            name = entry.filename
            # Windows filename/device ambiguity is outside an add-on's needs.
            if not re.fullmatch(r"[A-Za-z0-9._/-]+", name):
                raise ValueError("unsafe add-on entry name")
            parts = name.rstrip("/").split("/")
            if parts[0] != ADDON or any(
                not p or p in {".", ".."} or p.endswith(".")
                or re.match(r"(?i)^(CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])(\.|$)", p)
                for p in parts
            ):
                raise ValueError("unexpected add-on root or path")
            kind = stat.S_IFMT(entry.external_attr >> 16)
            if kind not in ({0, stat.S_IFDIR} if entry.is_dir() else {0, stat.S_IFREG}):
                raise ValueError("non-regular add-on ZIP entry")
            if name.rstrip("/").casefold() in seen:
                raise ValueError("case-insensitive duplicate add-on entry")
            seen.add(name.rstrip("/").casefold())
            if entry.is_dir():
                continue
            if len(parts) < 2 or (parts[-1]!="LICENSE" and PurePosixPath(name).suffix.lower() not in PERMITTED):
                raise ValueError("unexpected file type in add-on archive")
            if not 0 < entry.file_size <= MAX_ARCHIVE:
                raise ValueError("empty or oversized add-on file")
            contents[name] = z.read(entry)
        if not all(f"{ADDON}/{file}" in contents for file in REQUIRED):
            raise ValueError("missing Swage Studio package modules")
        files_casefold = {name.casefold() for name in contents}
        for name in contents:
            for parent in PurePosixPath(name).parents:
                if str(parent).casefold() in files_casefold:
                    raise ValueError("add-on entry collides with a directory")
        return contents


def verify_extension(source, legacy, version):
    with zipfile.ZipFile(source) as z:
        actual = z.namelist()
        expected = {name.removeprefix(ADDON + "/"): data for name, data in legacy.items()}
        if len(actual) != len(expected) + 1 or set(actual) != {*expected, "blender_manifest.toml"}:
            raise ValueError("extension archive contains unexpected or missing modules")
        for item in z.infolist():
            content = expected.get(item.filename)
            maximum = len(content) if content is not None else 4096
            if item.file_size > maximum or item.flag_bits & 1:
                raise ValueError("extension entry does not match approved local assets")
            kind = stat.S_IFMT(item.external_attr >> 16)
            if item.is_dir() or kind not in {0, stat.S_IFREG}:
                raise ValueError("extension entry must be a regular file")
            value = z.read(item)
            if content is not None and value != content:
                raise ValueError("extension and legacy application code do not match")
            if content is None:
                manifest = tomllib.loads(value.decode("utf-8"))
                if (manifest.get("id"),manifest.get("version"),manifest.get("type")) != (ADDON,version,"add-on"):
                    raise ValueError("extension manifest does not identify the expected Swage release")

def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--version", required=True)
    p.add_argument("--launcher", type=Path, required=True)
    p.add_argument("--launcher-sha256", required=True)
    p.add_argument("--addon", type=Path, required=True)
    p.add_argument("--addon-sha256", required=True)
    p.add_argument("--extension", type=Path, required=True)
    p.add_argument("--extension-sha256", required=True)
    p.add_argument("--output", type=Path, required=True)
    a = p.parse_args()
    if not VERSION.fullmatch(a.version):
        raise ValueError("use an exact numeric release version such as 0.1.0")
    launcher = pinned(a.launcher, a.launcher_sha256, MAX_ARCHIVE)
    if len(launcher) < 64 or launcher[:2] != b"MZ":
        raise ValueError("launcher must be the validated Windows PE")
    offset, = struct.unpack_from("<I", launcher, 0x3C)
    if offset < 64 or offset + 26 > len(launcher):
        raise ValueError("launcher PE header is out of bounds")
    signature, machine = struct.unpack_from("<4sH", launcher, offset)
    characteristics, magic = struct.unpack_from("<HH", launcher, offset + 22)
    if signature != b"PE\x00\x00" or machine != 0x8664 or magic != 0x20B or characteristics & 0x2000:
        raise ValueError("launcher is not a Windows x64 PE32+ executable")
    archive = pinned(a.addon, a.addon_sha256, MAX_ARCHIVE)
    # Use the same pinned bytes that will be packaged, not a second filesystem read.
    import io
    legacy = addon_paths(io.BytesIO(archive))
    extension = pinned(a.extension, a.extension_sha256, MAX_ARCHIVE)
    verify_extension(io.BytesIO(extension), legacy, a.version)
    files = {f"studio-scripts/addons/{name}": data for name, data in legacy.items()}
    files["swage_studio.zip"] = archive
    files["swage_studio-extension.zip"] = extension
    files["START-HERE.txt"] = Path(__file__).with_name("START-HERE.txt").read_bytes()
    manifest = {"release_version": a.version, "files": [
        {"path": path, "size": len(data), "sha256": digest(data)} for path, data in sorted(files.items())
    ]}
    out = a.output
    out.mkdir()  # no overwrite of a previous payload
    try:
        for rel, data in {**files, "SwageStudio.exe": launcher, "editor-payload.json":
                          (json.dumps(manifest, indent=2) + "\n").encode()}.items():
            dest = out / rel
            dest.parent.mkdir(parents=True, exist_ok=True)
            with dest.open("xb") as f:
                f.write(data)
    except BaseException:
        shutil.rmtree(out)  # only the scratch directory exclusively created above
        raise
    print(f"Staged {len(files)} manifested files for offline setup; no binaries fetched.")


if __name__ == "__main__":
    main()
