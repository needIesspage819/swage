"""Native geometry assertions for qa_loft.py; not a Swage job or installed asset."""
import json
from pathlib import Path
import sys

import bmesh
import bpy


def require(condition, message):
    if not condition:
        raise AssertionError(message)


scene_path, glb_path, fixture_path = map(Path, sys.argv[sys.argv.index("--") + 1:])
fixture = json.loads(fixture_path.read_text(encoding="utf-8"))
bpy.ops.wm.open_mainfile(filepath=str(scene_path), load_ui=False, use_scripts=False)
def bounds(obj, mesh):
    coords = [obj.matrix_world @ vert.co for vert in mesh.vertices]
    return [fn(co[axis] for co in coords) for fn in (min, max) for axis in range(3)]


expected, native_bounds = {}, {}
depsgraph = bpy.context.evaluated_depsgraph_get()
for part in fixture["parts"]:
    name = part["name"]
    obj = bpy.data.objects[name]
    if part["kind"] == "loft":
        sections, segments, level = part["sections"], part["segments"], part["subdivisions"]
        rings, step = len(sections), segments // 4
        cage_quads = (rings - 1) * segments + 2 * step ** 2
        require(len(obj.data.polygons) == cage_quads, f"{name} cage face count changed")
        require(len(obj.data.vertices) == rings * segments + 2 * (step - 1) ** 2,
                f"{name} ring and cap must share their vertices")
        require(all(len(f.vertices) == 4 and f.use_smooth for f in obj.data.polygons),
                f"{name} must remain editable all-quad smooth geometry")
        for i, row in enumerate(sections):
            ring = list(obj.data.vertices)[i * segments:(i + 1) * segments]
            require(all(abs(v.co.z - row[0]) < 1e-5 for v in ring), f"{name} has an out-of-section vertex")
            for axis, center, radius in ((0, row[3], row[1]), (1, row[4], row[2])):
                coords = [v.co[axis] for v in ring]
                require(abs((max(coords) + min(coords)) * .5 - center) < 1e-5 and
                        abs((max(coords) - min(coords)) * .5 - radius) < 1e-5,
                        f"{name} lost the supplied section center or independent radii")
        require(len(obj.modifiers) == 1 and obj.modifiers[0].type == "SUBSURF"
                and obj.modifiers[0].levels == level == obj.modifiers[0].render_levels,
                f"{name} subdivision was lost, destructive, or mismatched on render")
        cage = bmesh.new()
        try:
            cage.from_mesh(obj.data)
            cage.normal_update()
            require(len(cage.verts) - len(cage.edges) + len(cage.faces) == 2, f"{name} cage topology not spherical")
            require(all(edge.is_manifold and edge.is_contiguous for edge in cage.edges),
                    f"{name} cap has a boundary, loose edge, or inconsistent winding")
            require(all(face.calc_area() > 1e-8 for face in cage.faces)
                    and cage.calc_volume(signed=True) > 0, f"{name} has collapsed faces or inward normals")
        finally:
            cage.free()
    evaluated = obj.evaluated_get(depsgraph)
    mesh = evaluated.to_mesh()
    mesh.calc_loop_triangles()
    expected[name] = len(mesh.loop_triangles)
    native_bounds[name] = bounds(evaluated, mesh)
    if part["kind"] == "loft":
        require(expected[name] == 2 * cage_quads * (4 ** level), f"{name} subdivision triangles differ")
    evaluated.to_mesh_clear()

bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.import_scene.gltf(filepath=str(glb_path))
actual = {}
for obj in bpy.context.scene.objects:
    if obj.type == "MESH":
        obj.data.calc_loop_triangles()
        actual[obj.name] = len(obj.data.loop_triangles)
        require(obj.name in native_bounds and
                max(abs(a - b) for a, b in zip(bounds(obj, obj.data), native_bounds[obj.name])) < 1e-4,
                f"GLB changed {obj.name!r} evaluated silhouette bounds")
require(actual == expected, f"GLB triangle mismatches: {actual!r} != {expected!r}")
print("LOFT_QA " + json.dumps({"actual": actual, "sum": sum(actual.values())}, sort_keys=True))
