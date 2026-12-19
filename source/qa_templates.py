"""Blender/Go CLI template regression, only using disposable local files."""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import subprocess
import tempfile

EXPECTED_EXPANDED = "064e07f23b8d5b7875eecf309172656626e22b9d1d7d584529fdf6f82ac94967"
LIMIT = 20_000


def dump(data, *, sort=False):
    return json.dumps(data, ensure_ascii=False, separators=(",", ":"), sort_keys=sort)


# Runs only this bundled QA probe, never any code in the user recipe or scene.
NATIVE = r'''
import bpy,hashlib,json,sys
from pathlib import Path
root=Path(sys.argv[-1])
def cycle(t):
 return min(t[i:]+t[:i] for i in range(len(t)))
def measure(path):
 bpy.ops.wm.open_mainfile(filepath=str(path),load_ui=False,use_scripts=False)
 dep=bpy.context.evaluated_depsgraph_get()
 rows,normals={},{}
 for ob in sorted(bpy.context.scene.objects,key=lambda o:o.name):
    item=ob.evaluated_get(dep)
    mesh=item.to_mesh()
    assert mesh is not None
    mesh.calc_loop_triangles()
    rows[ob.name]={
       "world_matrix":tuple(x for r in item.matrix_world for x in r),
       "world_vertices":tuple(tuple(item.matrix_world@v.co) for v in mesh.vertices),
       "triangles":sorted((cycle(tuple(tri.vertices)),tri.material_index) for tri in mesh.loop_triangles),
       "smooth_faces":sorted((cycle(tuple(p.vertices)),p.use_smooth) for p in mesh.polygons),
       "materials":[
            (mat.name,tuple(mat.diffuse_color),
             tuple(mat.node_tree.nodes["Principled BSDF"].inputs["Base Color"].default_value),
             mat.node_tree.nodes["Principled BSDF"].inputs["Roughness"].default_value,
             mat.node_tree.nodes["Principled BSDF"].inputs["Metallic"].default_value)
            for mat in mesh.materials],
    }
    normals[ob.name]=[n for _,n in sorted((
       (cycle(tuple(p.vertices)),mesh.loops[i].vertex_index),tuple(mesh.corner_normals[i].vector))
       for p in mesh.polygons for i in p.loop_indices)]
    item.to_mesh_clear()
 return rows,normals
original,a=measure(root/"expanded"/"Swage-Optic-07.blend")
candidate,b=measure(root/"templated"/"Swage-Optic-07.blend")
assert original==candidate, "native world geometry, transforms, names or materials differ"
assert len(a)==len(b)==96
assert all(len(a[name])==len(b[name]) for name in a)
err=max(abs(x-y) for name in a for p,q in zip(a[name],b[name]) for x,y in zip(p,q))
assert err<1e-6, err
proof={
 "objects":len(candidate),
 "materials":len({m[0] for r in candidate.values() for m in r["materials"]}),
 "triangles":sum(len(r["triangles"]) for r in candidate.values()),
 "max_mesh_triangles":max(len(r["triangles"]) for r in candidate.values()),
 "geometry_material_sha256":hashlib.sha256(json.dumps(candidate,sort_keys=True,separators=(",",":")).encode()).hexdigest(),
 "max_normal_delta":err,
}
print("SWAGE_NATIVE_GEOMETRY "+json.dumps(proof))
'''


def glb_counts(file):
    with file.open("rb") as f:
        magic, version, size, length, kind = struct.unpack("<4sIIII", f.read(20))
        assert (magic, version, size, kind) == (b"glTF", 2, file.stat().st_size, 0x4E4F534A)
        gltf = json.loads(f.read(length))
    counts = {}
    for n in gltf["nodes"]:
        if "mesh" not in n:
            continue
        primitives = gltf["meshes"][n["mesh"]]["primitives"]
        assert all(p.get("mode", 4) == 4 for p in primitives)
        verts = [gltf["accessors"][p["indices"] if "indices" in p else p["attributes"]["POSITION"]]["count"]
                 for p in primitives]
        assert all(v % 3 == 0 for v in verts)
        counts[n["name"]] = sum(v // 3 for v in verts)
    return counts


def capture(argv, *, ok=True, expected=None):
    p = subprocess.run([str(x) for x in argv], capture_output=True, text=True,
                       encoding="utf-8", errors="replace", timeout=180)
    if ok and p.returncode or not ok and (not p.returncode or expected not in p.stdout + p.stderr):
        raise RuntimeError(f"Unexpected result ({p.returncode}): {p.stdout}\n{p.stderr}")
    return p.stdout if ok else p.stdout + p.stderr


def marker(stdout, prefix="BLENDER_AGENT_RESULT "):
    return json.loads(next(line[len(prefix):] for line in stdout.splitlines() if line.startswith(prefix)))


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--exe", type=Path, required=True, help="Path to the compiled Swage binary")
    p.add_argument("--blender", type=Path, required=True, help="Path to your trusted local Blender binary")
    p.add_argument("--recipe", type=Path, default=Path(__file__).resolve().parent.parent / "examples" / "Optic-07.json")
    args = p.parse_args()
    exe, blender = args.exe.resolve(strict=True), args.blender.resolve(strict=True)
    compact_bytes = args.recipe.read_bytes()
    template_job = json.loads(compact_bytes)
    templates = template_job["templates"]
    parts = [dict(templates[o["use"]], **{k: v for k, v in o.items() if k != "use"}) if "use" in o else o
             for o in template_job["parts"]]
    expanded = {k: v for k, v in template_job.items() if k not in {"templates", "parts"}}
    expanded["parts"] = parts
    assert hashlib.sha256(dump(expanded, sort=True).encode()).hexdigest() == EXPECTED_EXPANDED
    assert len(compact_bytes) == 21416
    assert len(templates) == 2 and sum("use" in o for o in template_job["parts"]) == 60
    assert capture([exe, "--version"]).strip() == "Swage 0.1.5"

    with tempfile.TemporaryDirectory(prefix="swage templates ") as directory:
        root = Path(directory)
        left, right = root / "expanded", root / "templated"
        left.mkdir()
        right.mkdir()

        def run(job, folder, tag, *, expected=None):
            path = folder / f"{tag}.json"
            path.write_text(dump(job), encoding="utf-8")
            before = path.read_bytes()
            out = capture([exe, "run", "--blender", blender, "--job", path], ok=expected is None, expected=expected)
            assert path.read_bytes() == before
            return marker(out) if expected is None else out

        for job, folder in ((expanded, left), (template_job, right)):
            r = run(job, folder, "build")
            assert r["part_count"] == 96 and "triangle_budget" not in r
        proof = root / "qa.py"
        proof.write_text(NATIVE, encoding="utf-8")
        r = marker(capture([blender, "--background", "--factory-startup", "--disable-autoexec",
                            "--python-exit-code", "1", "--python", proof, "--", root]), "SWAGE_NATIVE_GEOMETRY ")
        assert (r["objects"], r["materials"], r["triangles"], r["max_mesh_triangles"]) == (96, 8, 118856, 10240)
        model = right / "Swage-Optic-07.blend"
        original_blend = hashlib.sha256(model.read_bytes()).hexdigest()
        inspect = run({"operation": "inspect", "input": model.name, "preset": "roblox"}, right, "inspect")
        export = run({"operation": "export", "input": model.name, "output": "Swage-Optic-07.glb", "preset": "roblox"},
                     right, "export")
        assert inspect["triangle_budget"]["triangle_limit"] == LIMIT
        assert export["triangle_budget"]["sources_checked"] == ["evaluated_blender", "exported_glb"]
        assert glb_counts(right / export["output"]) == {o["name"]: o["triangles"] for o in inspect["objects"]}
        assert hashlib.sha256(model.read_bytes()).hexdigest() == original_blend
        run(template_job, right, "overwrite", expected="output already exists")
        assert hashlib.sha256(model.read_bytes()).hexdigest() == original_blend

        base = {"operation": "build", "output": "Rejected.blend",
                "templates": {"tile": {"kind": "box", "size": [1, 1, 1]}}, "parts": [{"use": "tile"}]}
        for clash, msg in (
            (dict(parts=[{"use": "missing"}]), "must use a defined template"),
            (dict(templates={"tile": {"use": "tile"}}), "not another template reference"),
            (dict(parts=[{"use": "tile", "color": "#AABBCC"}]), "override only name, pos, or rotation"),
            (dict(parts=[{"use": "tile", "size": [1, 2, 3]}]), "override only name, pos, or rotation"),
            (dict(parts=[{"use": "tile", "script": "not allowed"}]), "override only name, pos, or rotation"),
            (dict(parts=[{"use": "tile"}] * 129), "1 to 128 primitive objects"),
            (dict(triangle_limit=11), "exceed the 11-triangle limit"),
        ):
            run(dict(base, **clash), right, "bad", expected=msg)
            assert not (right / base["output"]).exists()
        print("PASS Swage template build/inspect/export, no writes on refusal, and Optic 07 geometry:", r)


if __name__ == "__main__":
    main()
