"""Real Swage CLI + Blender still regression in a disposable workspace."""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parent.parent


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--exe", required=True, type=Path)
    p.add_argument("--blender", required=True, type=Path)
    p.add_argument("--keep", type=Path, help="Empty local directory for evidence (optional)")
    args = p.parse_args()
    bin_path, blender = (v.resolve(strict=True) for v in (args.exe, args.blender))
    with tempfile.TemporaryDirectory(prefix="swage render proof ") as temporary:
        work = (args.keep or Path(temporary)).resolve()
        work.mkdir(parents=True, exist_ok=True)
        assert not list(work.iterdir()), "require an empty evidence workspace"
        def run(job, *, expected=None, output=None):
            recipe = work / "job.json"
            recipe.write_text(json.dumps(job), encoding="utf-8")
            before = set(work.iterdir())
            start = time.perf_counter()
            result = subprocess.run([bin_path, "run", "--blender", blender, "--job", recipe],
                                    capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=300)
            elapsed = time.perf_counter() - start
            if expected:
                assert result.returncode != 0 and expected in result.stdout + result.stderr, result.stdout + result.stderr
                assert set(work.iterdir()) == before, "refused job left an output or stage"
                return
            assert result.returncode == 0, result.stdout + result.stderr
            marker = "BLENDER_AGENT_RESULT "
            summary = json.loads(next(row[len(marker):] for row in result.stdout.splitlines() if row.startswith(marker)))
            if output:
                assert set(work.iterdir()) == before | {output}, "render did not write exactly its PNG"
            return summary, elapsed

        run({"operation": "demo", "output": "Trail Buddy.blend"})
        for example in ("Playway-Wayfinder.build.json", "Optic-07.json"):
            run(json.loads((ROOT / "examples" / example).read_text(encoding="utf-8")))
        cases = [
            ("Trail Buddy.blend", 640, 480, 24, {}),
            ("Playway Wayfinder.blend", 480, 640, 16, {"width":480,"height":640,"samples":16}),
            ("Swage-Optic-07.blend", 800, 600, 32, {"width":800,"height":600,"samples":32}),
        ]
        for name, width, height, samples, options in cases:
            source = work / name
            before = digest(source)
            proof_before,_ = run({"operation": "inspect", "input": name})
            output = source.with_suffix(".png")
            render = dict(operation="render", input=name, output=output.name, **options)
            result, seconds = run(render, output=output)
            assert result["render"] == {"mode":"studio_draft","engine":"CYCLES","device":"CPU",
                "width":width,"height":height,"samples_cap":samples,"time_limit_seconds":120,"denoising":False}
            image = output.read_bytes()
            assert image[:16] == b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
            assert struct.unpack(">II", image[16:24]) == (width, height)
            assert image[-8:-4] == b"IEND" and len(image) > 5000 and result["size"] == len(image)
            run(render, expected="output already exists")
            assert output.read_bytes() == image
            proof_after,_ = run({"operation": "inspect", "input": name})
            assert proof_before == proof_after and before == digest(source)
            print(f"PASS {name}: {width}x{height}, samples cap {samples}, {seconds:.2f}s local CLI, exact input and inspect unchanged")
        base = dict(operation="render", input="Trail Buddy.blend", output="refused.png")
        for updates, error in [
            (dict(width=127),"width must be an integer"),
            (dict(height=True),"invalid job"),
            (dict(samples=None),"samples must be an integer"),
            (dict(samples=65),"samples must be an integer"),
            (dict(width=1600,height=1600),"limited to 1,600,000 pixels"),
            (dict(output="../outside.png"),"workspace"),
            (dict(output="picture.glb"),"relative .png path"),
            (dict(preset="roblox"),"does not use a triangle budget"),
            (dict(camera="unvalidated"),"unknown field"),
        ]:
            run(dict(base, **updates), expected=error)
        print("PASS invalid options, path scope, old-file protection, and no render residue")


if __name__ == "__main__":
    main()
