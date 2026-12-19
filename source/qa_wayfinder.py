"""Exercise a Swage Linux QA build against the user's exact Wayfinder asset.

Usage: python3 qa_wayfinder.py SWAGE_LINUX BLENDER ORIGINAL_ASSET_DIR NEW_TEST_DIR
The destination must not exist. No user file or existing test folder is edited.
"""
import hashlib
import json
import math
from pathlib import Path
import shutil
import struct
import subprocess
import sys


def sha(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()


def read_glb(path):
    data = path.read_bytes()
    assert struct.unpack_from("<4sII", data) == (b"glTF", 2, len(data))
    n, tag = struct.unpack_from("<I4s", data, 12)
    assert tag == b"JSON" and 20 + n <= len(data)
    return json.loads(data[20:20+n])


def get_mesh_triangles(doc, node):
    m = doc["meshes"][node["mesh"]]
    accs = doc["accessors"]
    counts = []
    for p in m["primitives"]:
        assert p.get("mode", 4) == 4
        n = accs[p["indices"]]["count"]
        assert n % 3 == 0
        counts.append(n//3)
    return sum(counts)


def main():
    swage, blender, original, work = (Path(v).resolve() for v in sys.argv[1:])
    work.mkdir()
    src_name = "Playway Wayfinder.blend"
    source = original/src_name
    expected_sha = "d3a491732e05fcfdec0e9da5a517c3c58ebe5f6bedb009f5a5501ae904c587c5"
    assert sha(source) == expected_sha, "fixture changed"
    retained = work/src_name
    shutil.copy2(source, retained)
    assert sha(retained) == expected_sha

    def job(name, expected_error=False, **spec):
        file = work/(name+".json")
        file.write_text(json.dumps(spec),encoding="utf-8")
        result = subprocess.run([str(swage), "run", "--blender", str(blender), "--job", str(file)],
                                capture_output=True, text=True, timeout=80)
        (work/(name+".log")).write_text(result.stdout+result.stderr,encoding="utf-8")
        assert bool(result.returncode) == expected_error,(name,result.returncode,result.stdout,result.stderr)
        prefix = "BLENDER_AGENT_ERROR " if expected_error else "BLENDER_AGENT_RESULT "
        return json.loads(next(line[len(prefix):] for line in result.stdout.splitlines() if line.startswith(prefix)))

    a = job("inspect",operation="inspect",input=src_name,triangle_limit=187)
    assert a["ok"] and a["mesh_triangles_evaluated"] == 3180 and a["object_count"] == 25
    assert len(a["triangle_budget"]["violations"]) == 6 and not a["triangle_budget"]["within_budget"]
    expected = {o["name"]:o["triangles"] for o in a["objects"] if o.get("type")=="MESH"}
    assert sorted(expected.values()) == [108]*19+[188]*6

    b = job("export-none",operation="export",input=src_name,output="Wayfinder no cap.glb")
    assert b["ok"] and "triangle_budget" not in b
    c = job("export-roblox",operation="export",input=src_name,output="Wayfinder Roblox.glb",preset="roblox")
    assert c["ok"] and c["triangle_budget"]["within_budget"]
    assert c["triangle_budget"]["sources_checked"] == ["evaluated_blender","exported_glb"]
    d = job("export-188",operation="export",input=src_name,output="Wayfinder cap 188.glb",triangle_limit=188)
    assert d["ok"] and d["triangle_budget"]["within_budget"]
    error = job("export-187",True,operation="export",input=src_name,output="Must Not Exist.glb",triangle_limit=187)
    assert not error["ok"] and len(error["triangle_budget"]["violations"]) == 6
    assert not (work/"Must Not Exist.glb").exists(), "strict-cap rejection wrote final output"

    old_path=original/"Playway-Wayfinder-unapplied-negative.glb"
    if not old_path.is_file():
        old_path=original/"Playway Wayfinder.glb"
    old=read_glb(old_path)
    old_nodes={n["name"]:n for n in old["nodes"] if "mesh" in n}
    assert sum(get_mesh_triangles(old,n) for n in old_nodes.values()) == 588
    for name in ("Wayfinder no cap.glb","Wayfinder Roblox.glb","Wayfinder cap 188.glb"):
        new=read_glb(work/name)
        new_nodes={n["name"]:n for n in new["nodes"] if "mesh" in n}
        got={n:get_mesh_triangles(new,value) for n,value in new_nodes.items()}
        assert got==expected, (name,got,expected)
        assert len(new["materials"])==len(old["materials"])
        for node_id in old_nodes:
            for field, default in (("translation",[0,0,0]),("rotation",[0,0,0,1]),("scale",[1,1,1])):
                before=old_nodes[node_id].get(field,default)
                after=new_nodes[node_id].get(field,default)
                assert len(before)==len(after) and all(math.isclose(x,y,rel_tol=1e-6,abs_tol=1e-6) for x,y in zip(before,after)),(node_id,field)
    assert sha(source) == expected_sha and sha(retained) == expected_sha, "source bytes changed"
    print("PASS: 25 mesh nodes; 3,180 emitted triangles with matching per-object counts for all three modes.")
    print("PASS: prior 588 confirmed; 188 allowed / 187 rejected (six meshes, no final file).")
    print(f"PASS: source/copy SHA-256 unchanged: {expected_sha}; transforms and material count retained.")


if __name__=="__main__":
    main()
