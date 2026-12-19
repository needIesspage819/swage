"""End-to-end Swage loft regression using its real runner and official Blender."""
import argparse
from copy import deepcopy
from hashlib import sha256
import json
from pathlib import Path
import subprocess
import tempfile


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def main():
    a = argparse.ArgumentParser(description=__doc__)
    a.add_argument("--exe", type=Path, required=True)
    a.add_argument("--blender", type=Path, required=True)
    a.add_argument("--baseline-exe", type=Path)
    arg = a.parse_args()
    exe, blender = arg.exe.resolve(strict=True), arg.blender.resolve(strict=True)
    source = Path(__file__).resolve().parent
    example = json.loads((source.parent / "examples" / "Drift-Loft.json").read_text())
    baseline_exe = arg.baseline_exe.resolve(strict=True) if arg.baseline_exe else None

    with tempfile.TemporaryDirectory(prefix="swage-loft-") as directory:
        root = Path(directory).resolve(strict=True)

        def run(name, payload, error=None, tool=exe):
            job = root / (name + ".json")
            job.write_text(json.dumps(payload), encoding="utf-8")
            cmd = [str(tool), "run", "--blender", str(blender), "--job", str(job)]
            p = subprocess.run(cmd, capture_output=True, text=True, timeout=90)
            log = p.stdout + p.stderr
            if error:
                require(p.returncode != 0 and error in log, f"{name} must fail explicitly: {log}")
                if "output" in payload:
                    require(not (root / payload["output"]).exists(), f"{name} left an invalid final output")
                return job
            results = [line for line in log.splitlines() if line.startswith("BLENDER_AGENT_RESULT ")]
            require(p.returncode == 0 and len(results) == 1, f"{name} must succeed once: {log}")
            return job, json.loads(results[0].split(" ", 1)[1])

        if baseline_exe:
            reject = dict(example, output="prior-reject.blend")
            run("prior", reject, "requires kind box", tool=baseline_exe)
            print("Original Swage rejected the same loft shape and left no final output.")
        recipe, built = run("build", example)
        asset = root / example["output"]
        digest = sha256(asset.read_bytes()).digest()
        _, inspect = run("inspect", {"operation": "inspect", "input": asset.name, "preset": "roblox"})
        glb = root / "Drift-Loft.glb"
        _, exported = run("export", {"operation": "export", "input": asset.name, "output": glb.name, "preset": "roblox"})
        require(built["part_count"] == 3 and built["triangle_budget"]["within_budget"],
                "all three original editable parts must meet the requested Roblox mesh cap")
        require(exported["export_mode"] == "evaluated_modifiers" and
                exported["triangle_budget"]["sources_checked"] == ["evaluated_blender", "exported_glb"],
                "export was not audited against evaluated mesh and emitted GLB")
        require(sha256(asset.read_bytes()).digest() == digest, "export rewrote the edit-ready source")
        geometry = subprocess.run([str(blender), "--background", "--factory-startup", "--disable-autoexec",
                                   "--python-exit-code", "1", "--python", str(source / "qa_loft_blender.py"),
                                   "--", str(asset), str(glb), str(recipe)],
                                  capture_output=True, text=True, timeout=120)
        proof = [line for line in geometry.stdout.splitlines() if line.startswith("LOFT_QA ")]
        require(geometry.returncode == 0 and len(proof) == 1,
                "native geometry parity failed: " + geometry.stdout + geometry.stderr)
        counts = json.loads(proof[0].split(" ", 1)[1])
        require(counts["sum"] == inspect["mesh_triangles_evaluated"], "Swage report differs from reopened .blend and GLB")
        print(proof[0])

        untouched = example["parts"][0]
        failures = (
            ("sections-z", {"sections": [[0, 1, 1], [0, 2, 2]]}, "section z must increase"),
            ("bad-shape", {"power": 6}, "loft power"),
            ("bad-radius", {"sections": [[0, .02, 1], [2, 2, 2]]}, "loft x radius"),
            ("bad-segments", {"segments": 14}, "multiple of 4"),
            ("bad-level", {"subdivisions": 3}, "integer from 0 to 2"),
        )
        for name, fields, error in failures:
            run(name, {"operation": "build", "output": name + ".blend", "parts": [dict(untouched, **fields)]}, error)
        run("tiny-budget", dict(example, output="rejected.blend", triangle_limit=1000, preset="roblox"),
            "choose either")
        over = dict(example, output="over-budget.blend", triangle_limit=1000)
        del over["preset"]
        run("over-budget", over, "No final file was written")
        excessive = deepcopy(untouched)
        excessive.update(segments=48, sections=[[i, 2, 1] for i in range(24)])
        run("job-ceiling", {"operation": "build", "output": "too-many.blend",
            "templates": {"loft": excessive}, "parts": [{"use": "loft", "name": str(i)} for i in range(30)]},
            "expanded lofts exceed")
        print("Native loft checks: quad topology, intact modifier, exact per-mesh GLB counts, immutable source and 8 invalid/budget outputs rejected.")


if __name__ == "__main__":
    main()
