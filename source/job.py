"""Fixed Blender background jobs; only run trusted .blend files in a chosen workspace."""
import json
import math
import os
from pathlib import Path
import re
import sys
import struct
import uuid

import bpy
from mathutils import Vector

MARKER = "BLENDER_AGENT_RESULT "
MAX_JOB_BYTES = 64 * 1024
MAX_BLEND_BYTES = 512 * 1024 * 1024
WINDOWS_DEVICE = re.compile(r"^(?:CON|PRN|AUX|NUL|COM[0-9¹²³]|LPT[0-9¹²³])(?:\.|$)", re.I)


def under(root, path):
    if not path.is_relative_to(root):
        raise ValueError("path resolves outside the job folder")
    return path


def safe_path(root, value, extension, *, new=False):
    if not isinstance(value, str) or not value or len(value) > 500:
        raise ValueError("project path must be a nonempty relative string")
    parts = value.replace("\\", "/").split("/")
    if any(not p or p in {".", ".."} or p.endswith((" ", "."))
           or WINDOWS_DEVICE.match(p) or any(ord(c) < 32 or c in '<>:"|?*' for c in p)
           for p in parts):
        raise ValueError("project path has an invalid or absolute component")
    raw = root.joinpath(*parts)
    if raw.suffix.lower() != extension:
        raise ValueError(f"path must end in {extension}")
    if new:
        parent = under(root, raw.parent.resolve(strict=True))
        final = parent / raw.name
        if final.exists() or final.is_symlink():
            raise FileExistsError(f"output already exists: {value}")
        if not parent.is_dir():
            raise ValueError("output parent is not a directory")
        return final
    final = under(root, raw.resolve(strict=True))
    if not final.is_file():
        raise ValueError(f"expected a regular file: {value}")
    if final.stat().st_size > MAX_BLEND_BYTES:
        raise ValueError("input .blend exceeds 512 MiB")
    return final


def pairs_unique(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(f"duplicate job field: {key}")
        result[key] = value
    return result


BUDGET_FIELDS = {"preset", "triangle_limit"}
ROBLOX_TRIANGLE_LIMIT = 20_000
MAX_CUSTOM_TRIANGLE_LIMIT = 10_000_000
MAX_GLB_JSON_BYTES = 32 * 1024 * 1024


def parse_budget(job):
    if "preset" in job:
        if "triangle_limit" in job:
            raise ValueError("choose either preset or triangle_limit, not both")
        if job["preset"] != "roblox":
            raise ValueError("unknown triangle-budget preset; use 'roblox'")
        return {"preset": "roblox", "triangle_limit": ROBLOX_TRIANGLE_LIMIT}
    if "triangle_limit" in job:
        limit = job["triangle_limit"]
        if type(limit) is not int or not 1 <= limit <= MAX_CUSTOM_TRIANGLE_LIMIT:
            raise ValueError(f"triangle_limit must be an integer from 1 to {MAX_CUSTOM_TRIANGLE_LIMIT}")
        return {"preset": None, "triangle_limit": limit}
    return None


def check_budget(budget, counts, source):
    limit = budget["triangle_limit"]
    violations = [{"name": name, "triangles": triangles, "source": source}
                  for name, triangles in counts if triangles > limit]
    return dict(budget, within_budget=not violations, violations=violations, sources_checked=[source])


class BudgetExceeded(ValueError):
    def __init__(self, report):
        self.report = report
        examples = ", ".join(f"{v['name']} ({v['triangles']:,})" for v in report["violations"][:3])
        count = len(report["violations"])
        super().__init__(f"{count} mesh(es) exceed the {report['triangle_limit']:,}-triangle limit: {examples}."
                         " No final file was written; no geometry was changed.")


def exported_glb_counts(path):
    # Blender emits an ordinary GLB JSON chunk. Triangle counts come from its
    # emitted accessors, not assumptions about modifiers/material splitting.
    with path.open("rb") as f:
        header = f.read(20)
        if len(header) != 20:
            raise ValueError("truncated GLB triangle-budget header")
        magic, version, size, json_bytes, chunk = struct.unpack("<4sIIII", header)
        if (magic, version, size, chunk) != (b"glTF", 2, path.stat().st_size, 0x4E4F534A):
            raise ValueError("invalid GLB triangle-budget header")
        if not 1 <= json_bytes <= min(MAX_GLB_JSON_BYTES, size - 20):
            raise ValueError("GLB JSON chunk cannot be checked within the triangle-budget scan limit")
        gltf = json.loads(f.read(json_bytes))
    accessors = gltf.get("accessors", ())

    def count(index):
        if type(index) is not int or not 0 <= index < len(accessors):
            raise ValueError("GLB has an invalid triangle accessor")
        n = accessors[index]["count"]
        if type(n) is not int or n < 0:
            raise ValueError("GLB has an invalid triangle accessor count")
        return n

    rows = []
    for i, mesh in enumerate(gltf.get("meshes", ()), 1):
        total = 0
        for primitive in mesh["primitives"]:
            mode = primitive.get("mode", 4)
            if mode not in (4, 5, 6):
                if mode not in (0, 1, 2, 3):
                    raise ValueError("GLB has an unknown mesh primitive mode")
                continue
            n = count(primitive["indices"] if "indices" in primitive else primitive["attributes"]["POSITION"])
            if mode == 4 and n % 3:
                raise ValueError("GLB TRIANGLES primitive is not a whole number of triangles")
            total += n // 3 if mode == 4 else max(0, n - 2)
        rows.append((mesh.get("name") or f"Mesh {i}", total))
    return rows


def parse_job():
    args = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
    if len(args) != 1 or not Path(args[0]).is_absolute():
        raise ValueError("expected exactly one absolute job JSON path after --")
    original = Path(args[0])
    job_path = original.resolve(strict=True)
    if job_path != original.absolute() or job_path.suffix.lower() != ".json" or not job_path.is_file():
        raise ValueError("job must be an existing, resolved .json file")
    with job_path.open("rb") as f:
        raw = f.read(MAX_JOB_BYTES + 1)
    if len(raw) > MAX_JOB_BYTES:
        raise ValueError("job JSON exceeds 64 KiB")
    Job = json.loads(raw.decode("utf-8-sig"), object_pairs_hook=pairs_unique)
    if not isinstance(Job, dict):
        raise ValueError("expected a JSON object")
    operation = Job.get("operation")
    wanted = {"demo": {"operation", "output"},
              "inspect": {"operation", "input"},
              "export": {"operation", "input", "output"},
              "build": {"operation", "output", "parts"}}
    if not isinstance(operation, str) or operation not in wanted:
        raise ValueError("operation must be demo, inspect, export, or build")
    fields = set(Job) - BUDGET_FIELDS
    if operation == "build":
        fields.discard("templates")
    if fields != wanted[operation]:
        optional = ", templates" if operation == "build" else ""
        raise ValueError(f"{operation} expects {', '.join(sorted(wanted[operation]))}{optional} and an optional budget")
    budget = parse_budget(Job)
    parts = validate_parts(expand_templates(Job["parts"], Job.get("templates", {}))) if operation == "build" else None
    root = job_path.parent
    source = safe_path(root, Job["input"], ".blend") if "input" in Job else None
    output = safe_path(root, Job["output"],
                       ".blend" if operation in {"demo", "build"} else ".glb", new=True) if "output" in Job else None
    return operation, root, source, output, parts, budget


PART_RULES = {"box": {"size"}, "cylinder": {"radius", "depth"}, "sphere": {"radius"},
              "lathe": {"profile", "closed"}}
COMMON_PART_KEYS = {"kind", "name", "pos", "rotation", "color", "bevel"}
HEX_COLOR = re.compile(r"#[0-9a-fA-F]{6}\Z")


def number(value, low, high, name):
    if type(value) not in {int, float} or not low <= value <= high:
        raise ValueError(f"{name} must be a finite number between {low} and {high}")
    return float(value)


def vector3(value, low, high, name):
    if not isinstance(value, list) or len(value) != 3:
        raise ValueError(f"{name} must be a three-number array")
    return tuple(number(x, low, high, name) for x in value)


LATHE_EPS = 1e-8


def orientation(a, b, c):
    return (b[0] - a[0]) * (c[1] - a[1]) - (b[1] - a[1]) * (c[0] - a[0])


def intersects(a, b, c, d):
    def on(p, q, x):
        return all(min(u, v) - LATHE_EPS <= z <= max(u, v) + LATHE_EPS for u, v, z in zip(p, q, x))

    ca, da, ac, bc = (orientation(a, b, c), orientation(a, b, d),
                      orientation(c, d, a), orientation(c, d, b))
    if ((ca > LATHE_EPS and da < -LATHE_EPS) or (da > LATHE_EPS and ca < -LATHE_EPS)) and (
            (ac > LATHE_EPS and bc < -LATHE_EPS) or (bc > LATHE_EPS and ac < -LATHE_EPS)):
        return True
    return any(abs(o) <= LATHE_EPS and on(p, q, x)
               for o, p, q, x in ((ca, a, b, c), (da, a, b, d), (ac, c, d, a), (bc, c, d, b)))


def lathe_profile(data, tag):
    closed = data["closed"]
    profile = data["profile"]
    segments = data.get("segments", 48)
    smooth = data.get("smooth", True)
    if type(closed) is not bool or type(smooth) is not bool:
        raise ValueError(f"{tag} closed and smooth must be booleans")
    if type(segments) is not int or not 8 <= segments <= 128:
        raise ValueError(f"{tag} segments must be an integer from 8 to 128")
    if not isinstance(profile, list) or not (3 if closed else 2) <= len(profile) <= 128:
        raise ValueError(f"{tag} profile needs {(3 if closed else 2)} to 128 [radius, z] pairs")
    points = []
    for pair in profile:
        if not isinstance(pair, list) or len(pair) != 2:
            raise ValueError(f"{tag} profile point must be a [radius, z] pair")
        r = number(pair[0], 0, 500, f"{tag} profile radius")
        z = number(pair[1], -1000, 1000, f"{tag} profile z")
        if 0 < r < 1e-6:
            raise ValueError(f"{tag} use radius 0 for a pole or radius at least 0.000001")
        points.append((r, z))
    if closed:
        if any(r == 0 for r, _ in points):
            raise ValueError(f"{tag} a closed ring profile must stay off the axis")
    else:
        if any(a[1] > b[1] for a, b in zip(points, points[1:])):
            raise ValueError(f"{tag} an open profile must progress from lowest to highest z")
        if points[-1][1] - points[0][1] < 1e-6 or any(r == 0 for r, _ in points[1:-1]):
            raise ValueError(f"{tag} an open profile needs positive height and can touch the axis only at its ends")
        if not any(r > 0 for r, _ in points):
            raise ValueError(f"{tag} an open profile cannot lie entirely on the axis")
        if points[0][0] > 0:
            points.insert(0, (0.0, points[0][1]))
        if points[-1][0] > 0:
            points.append((0.0, points[-1][1]))
    size = len(points)
    for i, p in enumerate(points):
        left, right = points[(i - 1) % size], points[(i + 1) % size]
        if math.dist(p, right) < 1e-6:
            raise ValueError(f"{tag} profile has duplicate or negligibly close adjacent points")
        if abs(orientation(left, p, right)) <= LATHE_EPS and sum(
                (b - a) * (c - b) for a, b, c in zip(left, p, right)) < -LATHE_EPS:
            raise ValueError(f"{tag} profile doubles back over an edge")
        for j in range(i + 2, size):
            if i == 0 and j == size - 1:
                continue  # the first and last edges meet at the seam
            if intersects(p, right, points[j], points[(j + 1) % size]):
                raise ValueError(f"{tag} profile crosses or touches itself")
    area2 = sum(p[0] * q[1] - p[1] * q[0]
                for p, q in zip(points, points[1:] + points[:1]))
    if abs(area2) <= LATHE_EPS:
        raise ValueError(f"{tag} profile has no area")
    if area2 < 0:
        points.reverse()
    return {"closed": closed, "profile": points, "segments": segments, "smooth": smooth}


def make_lathe(part):
    points = part["profile"]
    segments = part["segments"]
    ring_coords = [(math.cos(2 * math.pi * j / segments), math.sin(2 * math.pi * j / segments))
                   for j in range(segments)]
    vertices, faces, smooth_flags, rings = [], [], [], []
    for r, z in points:
        start = len(vertices)
        if r == 0:
            vertices.append((0, 0, z))
            rings.append((start,))
        else:
            vertices.extend((r * x, r * y, z) for x, y in ring_coords)
            rings.append(tuple(range(start, start + segments)))
    last = len(points) if part["closed"] else len(points) - 1
    for i in range(last):
        nxt = (i + 1) % len(points)
        a, b = rings[i], rings[nxt]
        if len(a) == len(b) == 1:
            continue
        # Contour orientation determines face normal direction. Collapse poles
        # to a single vertex instead of producing coincident ring triangles.
        smooth = part["smooth"] and (part["closed"] or points[i][1] != points[nxt][1])
        for j in range(segments):
            k = (j + 1) % segments
            if len(a) == 1:
                face = (a[0], b[k], b[j])
            elif len(b) == 1:
                face = (a[j], a[k], b[0])
            else:
                face = (a[j], a[k], b[k], b[j])
            faces.append(face)
            smooth_flags.append(smooth)
    mesh = bpy.data.meshes.new(part["name"] + " profile")
    mesh.from_pydata(vertices, (), faces)
    mesh.update()
    for face, flag in zip(mesh.polygons, smooth_flags):
        face.use_smooth = flag
    ob = bpy.data.objects.new(part["name"], mesh)
    bpy.context.collection.objects.link(ob)
    ob.location = part["pos"]
    return ob


def validate_parts(data):
    if not isinstance(data, list) or not 1 <= len(data) <= 128:
        raise ValueError("parts must contain 1 to 128 primitive objects")
    parts, names = [], set()
    for index, item in enumerate(data, start=1):
        tag = f"part {index}"
        if not isinstance(item, dict):
            raise ValueError(f"{tag} must be an object")
        kind = item.get("kind")
        rule = PART_RULES.get(kind) if isinstance(kind, str) else None
        mode_keys = {"segments", "smooth"} if kind == "lathe" else set()
        if rule is None or not rule <= item.keys() or item.keys() - COMMON_PART_KEYS - rule - mode_keys:
            raise ValueError(f"{tag} requires kind box (size), cylinder (radius, depth), sphere (radius) or lathe (profile, closed), plus valid optional fields")
        if kind in {"sphere", "lathe"} and "bevel" in item:
            raise ValueError(f"{tag} {kind} does not accept bevel")
        part_name = item.get("name", f"{kind.title()} {index:02d}")
        if (not isinstance(part_name, str) or not part_name.strip()
                or len(part_name.encode("utf-8")) > 60 or any(ord(c) < 32 for c in part_name)):
            raise ValueError(f"{tag} name must be visible text, 1 to 60 UTF-8 bytes")
        if part_name in names:
            raise ValueError(f"{tag} repeats the name {part_name!r}")
        names.add(part_name)
        color = item.get("color", "#6AD9AD")
        if not isinstance(color, str) or not HEX_COLOR.fullmatch(color):
            raise ValueError(f"{tag} color must be #RRGGBB")
        part = {"kind": kind, "name": part_name, "color": color.upper(),
                "pos": vector3(item.get("pos", [0, 0, 0]), -10000, 10000, f"{tag} pos"),
                "rotation": tuple(math.radians(v) for v in vector3(item.get("rotation", [0, 0, 0]),
                                  -3600, 3600, f"{tag} rotation"))}
        if kind == "lathe":
            part.update(lathe_profile(item, tag))
            part["bevel"] = 0
            parts.append(part)
            continue
        if kind == "box":
            part["size"] = vector3(item["size"], .01, 1000, f"{tag} size")
            bevel_max = .49 * min(part["size"])
        else:
            part["radius"] = number(item["radius"], .01, 500, f"{tag} radius")
            if kind == "cylinder":
                part["depth"] = number(item["depth"], .01, 1000, f"{tag} depth")
                bevel_max = .49 * min(2 * part["radius"], part["depth"])
            else:
                bevel_max = 0
        part["bevel"] = number(item.get("bevel", 0), 0, bevel_max, f"{tag} bevel")
        parts.append(part)
    return parts


TEMPLATE_ID = re.compile(r"[A-Za-z][A-Za-z0-9_-]{0,39}\Z")
TEMPLATE_OVERRIDES = {"name", "pos", "rotation"}
MAX_TEMPLATES = 32


def expand_templates(parts, templates):
    """Expand local reusable geometry into the existing native part schema."""
    if not isinstance(templates, dict) or len(templates) > MAX_TEMPLATES:
        raise ValueError(f"templates must be an object with up to {MAX_TEMPLATES} named parts")
    for key, body in templates.items():
        if not TEMPLATE_ID.fullmatch(key):
            raise ValueError("template names must be 1 to 40 letters, digits, '_' or '-', starting with a letter")
        if not isinstance(body, dict) or "use" in body:
            raise ValueError(f"template {key!r} must contain a full native part, not another template reference")
        try:
            validate_parts([body])
        except (TypeError, ValueError) as exc:
            raise ValueError(f"template {key!r}: {exc}") from None
    if not isinstance(parts, list):
        return parts  # existing part-list reporting is authoritative
    expanded = []
    for index, part in enumerate(parts, start=1):
        if not isinstance(part, dict) or "use" not in part:
            expanded.append(part)
            continue
        unknown = part.keys() - TEMPLATE_OVERRIDES - {"use"}
        if unknown:
            raise ValueError(f"part {index} template references can override only name, pos, or rotation")
        key = part["use"]
        if not isinstance(key, str) or key not in templates:
            raise ValueError(f"part {index} must use a defined template")
        expanded.append(dict(templates[key], **{k: v for k, v in part.items() if k != "use"}))
    return expanded


def build_geometry(parts, label):
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.context.scene.name = label[:50]
    mats, built = {}, []
    for p in parts:
        if p["kind"] == "box":
            bpy.ops.mesh.primitive_cube_add(size=1, location=p["pos"])
            bpy.context.object.dimensions = p["size"]
            bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
        elif p["kind"] == "cylinder":
            bpy.ops.mesh.primitive_cylinder_add(vertices=16, radius=p["radius"], depth=p["depth"],
                                              location=p["pos"])
        elif p["kind"] == "sphere":
            bpy.ops.mesh.primitive_uv_sphere_add(segments=16, ring_count=8, radius=p["radius"], location=p["pos"])
        ob = make_lathe(p) if p["kind"] == "lathe" else bpy.context.object
        ob.name = p["name"]
        ob.rotation_euler = p["rotation"]
        color = p["color"]
        if color not in mats:
            mat = bpy.data.materials.new(color)
            srgb = [int(color[i:i + 2], 16) / 255.0 for i in (1, 3, 5)]
            rgba = tuple(x / 12.92 if x <= .04045 else ((x + .055) / 1.055) ** 2.4 for x in srgb) + (1.,)
            mat.diffuse_color = rgba
            mat.use_nodes = True
            mat.node_tree.nodes.get("Principled BSDF").inputs["Base Color"].default_value = rgba
            mats[color] = mat
        ob.data.materials.append(mats[color])
        if p["bevel"]:
            mod = ob.modifiers.new("Molded edge", "BEVEL")
            mod.width, mod.segments = p["bevel"], 2
            ob.modifiers.new("Face-weighted normals", "WEIGHTED_NORMAL")
        if p["kind"] == "sphere":
            for face in ob.data.polygons:
                face.use_smooth = True
        built.append(ob)
    for ob in built:
        ob.select_set(True)
    bpy.context.view_layer.objects.active = built[0]
    bpy.context.preferences.filepaths.use_scripts_auto_execute = False
    bpy.context.preferences.filepaths.save_version = 0


def read_scene(source, root):
    # Also launch Blender with --disable-autoexec and --factory-startup.
    if bpy.ops.wm.open_mainfile(filepath=str(source), load_ui=False, use_scripts=False) != {"FINISHED"}:
        raise RuntimeError("Blender could not open the workspace file")
    # Blender opens trusted scenes natively. This post-open check blocks jobs
    # with links/unsupported dependencies; it is not a filesystem sandbox.
    if bpy.data.libraries:
        raise ValueError("linked .blend libraries are not supported; use a self-contained copy")
    for ref in bpy.utils.blend_paths(absolute=True, packed=False, local=False):
        if not ref or ref.startswith("<"):
            continue
        external = Path(bpy.path.abspath(ref))
        if not external.is_absolute():
            external = source.parent / external
        try:
            under(root, external.resolve())
        except ValueError:
            raise ValueError("scene references resources outside the job folder; use a packed copy") from None
    # Avoid ambiguous multi-file resources in the bundled glTF exporter.
    for img in bpy.data.images:
        if img.source in {"TILED", "MOVIE", "SEQUENCE"}:
            raise ValueError("tiled, movie, and sequence textures are not supported by this runner")
        if img.source == "FILE" and img.filepath and not img.packed_file:
            image_path = Path(bpy.path.abspath(img.filepath))
            if not under(root, image_path.resolve()).is_file():
                raise ValueError("scene has a missing external texture; pack or restore it first")
    bpy.context.preferences.filepaths.save_version = 0


def rgb(value):
    return tuple(float(i) for i in value)


def demo_scene():
    bpy.ops.wm.read_factory_settings(use_empty=True)
    scene = bpy.context.scene
    scene.name = "Trail Buddy | Toy prop"
    accent = {}
    for name, color, roughness, metal in (
        ("Midnight teal", (.015, .062, .079, 1), .46, .14),
        ("Glacier mint", (.055, .67, .54, 1), .32, .07),
        ("Tangerine", (1., .22, .065, 1), .39, .10),
        ("Warm cream", (1., .86, .54, 1), .32, .04),
        ("Graphite", (.028, .041, .059, 1), .52, .19),
    ):
        mat = bpy.data.materials.new(name)
        mat.diffuse_color = rgb(color)
        mat.use_nodes = True
        shader = mat.node_tree.nodes.get("Principled BSDF")
        shader.inputs["Base Color"].default_value = rgb(color)
        shader.inputs["Roughness"].default_value = roughness
        shader.inputs["Metallic"].default_value = metal
        accent[name] = mat

    def finish(name, color, bevel, rotation):
        obj = bpy.context.object
        obj.name = name
        obj.rotation_euler = rotation
        obj.data.materials.append(accent[color])
        if bevel:
            mod = obj.modifiers.new("Soft molded edges", "BEVEL")
            mod.width, mod.segments = bevel, 2
            obj.modifiers.new("Face-weighted normals", "WEIGHTED_NORMAL")
        return obj

    def box(name, pos, dims, color, bevel=.045, rotation=(0, 0, 0)):
        bpy.ops.mesh.primitive_cube_add(size=1, location=pos)
        bpy.context.object.dimensions = dims
        bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
        return finish(name, color, bevel, rotation)

    def disc(name, pos, radius, depth, color, rotation=(0, 0, 0), n=16, bevel=.020):
        bpy.ops.mesh.primitive_cylinder_add(vertices=n, radius=radius, depth=depth, location=pos)
        return finish(name, color, bevel, rotation)

    hull = box("Buddy | molded shell", (0, 0, 1.14), (1.38, .82, 1.05), "Glacier mint", .19)
    box("Buddy | raised visor jacket", (0, -.413, 1.30), (1.09, .12, .535), "Graphite", .10)
    box("Buddy | molded lower plate", (0, -.421, .91), (.66, .075, .110), "Warm cream", .029)
    for side in (-1, 1):
        prefix = "Left" if side < 0 else "Right"
        box(prefix + " visor eye", (.265 * side, -.492, 1.35), (.16, .038, .22), "Warm cream", .037)
        disc(prefix + " ear fixture", (.709 * side, 0, 1.30), .195, .11, "Tangerine",
             rotation=(0, math.pi / 2, 0), n=12)
        disc(prefix + " ear cap", (.775 * side, 0, 1.30), .086, .04, "Warm cream",
             rotation=(0, math.pi / 2, 0), n=12)
        box(prefix + " boot", (.42 * side, -.055, .49), (.36, .63, .30), "Graphite", .071)
    box("Buddy | model ID badge", (0, -.490, 1.128), (.21, .036, .042), "Tangerine", .011)
    box("Buddy | backplate", (0, .415, 1.11), (.74, .073, .60), "Graphite", .071)
    for i in range(-1, 2):
        box(f"Buddy | vent {i+2}", (.15 * i, .456, 1.11), (.049, .022, .24), "Glacier mint", .015)
    disc("Buddy | antenna mount", (.333, .040, 1.69), .123, .09, "Graphite", n=12)
    disc("Buddy | antenna stem", (.333, .040, 1.84), .035, .24, "Warm cream", n=10)
    disc("Buddy | antenna signal", (.333, .040, 1.982), .083, .10, "Tangerine", n=10)
    disc("Base | octagonal deck", (0, 0, .287), .88, .15, "Glacier mint", n=8)
    disc("Base | deep frame", (0, 0, .16), .96, .19, "Midnight teal", n=8)
    disc("Base | warm lower trim", (0, 0, .054), .99, .09, "Tangerine", n=8)
    for i in range(-1, 2):
        box(f"Base | runway marker {i+2}", (.20 * i, -.713, .368), (.079, .11, .026), "Warm cream", .011)

    bpy.ops.object.select_all(action="DESELECT")
    for obj in scene.objects:
        obj.select_set(True)
    bpy.context.view_layer.objects.active = hull
    bpy.context.preferences.filepaths.use_scripts_auto_execute = False
    bpy.context.preferences.filepaths.save_version = 0


def finite(value):
    return round(float(value), 5) if math.isfinite(value) else None


def inspect_scene(include_convertible=False):
    layer = bpy.context.view_layer
    depsgraph = bpy.context.evaluated_depsgraph_get()
    rows, total, subset = [], 0, 0
    low, high = [math.inf] * 3, [-math.inf] * 3
    for obj in sorted(layer.objects, key=lambda ob: ob.name):
        selected = obj.select_get(view_layer=layer)
        row = {"name": obj.name, "type": obj.type, "selected": selected}
        if obj.type == "MESH" or (include_convertible and obj.type in {"CURVE", "SURFACE", "FONT", "META"}):
            evaluated = obj.evaluated_get(depsgraph)
            mesh = evaluated.to_mesh()
            if mesh is None:
                rows.append(row)
                continue
            try:
                mesh.calc_loop_triangles()
                tris = len(mesh.loop_triangles)
                total += tris
                if selected:
                    subset += tris
                row["triangles"] = tris
                m = evaluated.matrix_world
                for corner in evaluated.bound_box if mesh.vertices else ():
                    pt = m @ Vector(corner)
                    low[:] = (min(a, b) for a, b in zip(low, pt))
                    high[:] = (max(a, b) for a, b in zip(high, pt))
            finally:
                evaluated.to_mesh_clear()
        rows.append(row)
    return {"scene": bpy.context.scene.name, "view_layer": layer.name, "object_count": len(rows), "objects": rows,
            "mesh_triangles_evaluated": total, "selected_mesh_triangles_evaluated": subset,
            "bounds": {"min": [finite(v) for v in low], "max": [finite(v) for v in high],
                       "kind": "world_aabb_of_evaluated_mesh_local_bounds"} if any(math.isfinite(v) for v in low) else None}


def gltf_geometry_mode():
    """Bake static modifiers without activating Blender glTF's morph-dropping mode for shape keys."""
    geometry_types = {"MESH", "CURVE", "SURFACE", "FONT", "META"}
    objects = {ob for scene in bpy.data.scenes for ob in scene.objects if ob.type in geometry_types}
    # Also consider collection instances not linked directly into a scene.
    pending = [ob for scene in bpy.data.scenes for ob in scene.objects if ob.instance_collection]
    seen = set()
    while pending:
        collection = pending.pop().instance_collection
        if collection in seen:
            continue
        seen.add(collection)
        objects.update(ob for ob in collection.all_objects if ob.type in geometry_types)
        pending.extend(ob for ob in collection.all_objects if ob.instance_collection)

    needs_bake = []
    morphs = []
    for ob in sorted(objects, key=lambda item: item.name):
        extra_mods = [m for m in ob.modifiers if m.show_viewport and m.type != "ARMATURE"]
        key_data = getattr(ob.data, "shape_keys", None)
        has_morphs = key_data is not None and len(key_data.key_blocks) > 1
        rigged = ob.type == "MESH" and ob.find_armature() is not None
        if has_morphs:
            if ob.type != "MESH" or extra_mods:
                raise ValueError(f"Cannot safely export {ob.name!r}: shape keys with this geometry/modifier setup may be lost."
                                 " Export a separate, intentionally prepared copy.")
            morphs.append(ob.name)
        if rigged and extra_mods:
            raise ValueError(f"Cannot safely export {ob.name!r}: the skinned mesh has non-armature modifiers."
                             " Prepare and verify a separate export copy before baking its modifiers.")
        if extra_mods:
            needs_bake.append(ob.name)
    if needs_bake and morphs:
        raise ValueError(f"Cannot safely export together: {needs_bake[0]!r} needs modifier baking, but {morphs[0]!r}"
                         " has shape keys. Export them separately so the shape keys are not dropped.")
    if needs_bake:
        return True, "evaluated_modifiers"
    if morphs:
        return False, "preserve_shape_keys"
    return False, "base_geometry_no_modifiers_to_bake"


def stage_output(output, operation, budget_report, apply_export_modifiers=False):
    # Blender may write its output unconditionally. Give it only our new,
    # exclusive stage name; the final name is reserved atomically at publish.
    stage = output.with_name(f".blender-agent-{uuid.uuid4().hex}{output.suffix}")
    stage.open("xb").close()
    if operation in {"demo", "build"}:
        result = bpy.ops.wm.save_as_mainfile(filepath=str(stage), check_existing=False)
    else:
        result = bpy.ops.export_scene.gltf(filepath=str(stage), export_format="GLB",
                                          export_cameras=False, export_lights=False,
                                          export_apply=apply_export_modifiers)
    if result != {"FINISHED"} or not stage.is_file() or stage.stat().st_size == 0:
        raise RuntimeError("Blender did not finish creating the workspace output")
    if budget_report is not None and operation == "export":
        exported = check_budget(budget_report, exported_glb_counts(stage), "exported_glb")
        budget_report["sources_checked"].append("exported_glb")
        if not exported["within_budget"]:
            budget_report.update(within_budget=False, violations=exported["violations"])
            raise BudgetExceeded(budget_report)
    if os.name == "nt":
        # Windows rename fails if anyone created the destination first.
        os.rename(stage, output)
        leftover = None
    else:
        # POSIX rename can replace an existing file. A hard link never does.
        # Leave the stage intact; this runner never deletes workspace files.
        os.link(stage, output)
        leftover = stage.name
    return output.stat().st_size, leftover


def main():
    if not bpy.app.background:
        raise RuntimeError("run Blender in background mode")
    operation, root, source, output, parts, budget = parse_job()
    bpy.context.preferences.filepaths.use_scripts_auto_execute = False
    result = {"ok": True, "operation": operation}
    if operation == "demo":
        demo_scene()
    elif operation == "build":
        build_geometry(parts, output.stem)
        result["part_count"] = len(parts)
    else:
        read_scene(source, root)
    summary = inspect_scene(include_convertible=budget is not None) if budget is not None or operation == "inspect" else None
    budget_report = None
    if budget is not None:
        counts = [(obj["name"], obj["triangles"]) for obj in summary["objects"] if "triangles" in obj]
        budget_report = check_budget(budget, counts, "evaluated_blender")
        result["triangle_budget"] = budget_report
        if operation != "inspect" and not budget_report["within_budget"]:
            raise BudgetExceeded(budget_report)
    if operation == "inspect":
        result.update(summary)
    else:
        apply_export_modifiers = False
        if operation == "export":
            apply_export_modifiers, mode = gltf_geometry_mode()
            result["export_mode"] = mode
        size, stage = stage_output(output, operation, budget_report, apply_export_modifiers)
        result.update(output=output.relative_to(root).as_posix(), size=size)
        if stage:
            result["stage"] = (output.parent / stage).relative_to(root).as_posix()
    print(MARKER + json.dumps(result, ensure_ascii=True, separators=(",", ":"), allow_nan=False), flush=True)


try:
    main()
except Exception as exc:
    error = {"ok": False, "error": str(exc)}
    if isinstance(exc, BudgetExceeded):
        error["triangle_budget"] = exc.report
    print("BLENDER_AGENT_ERROR " + json.dumps(error, ensure_ascii=True), file=sys.stderr, flush=True)
    raise
