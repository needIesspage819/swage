# SPDX-License-Identifier: GPL-3.0-or-later
"""Opt-in live Blender check. Use only a disposable foreground Blender profile."""
from pathlib import Path
import sys
import traceback
import bpy

fixture, evidence = (Path(value).resolve() for value in sys.argv[sys.argv.index("--")+1:])
assert not bpy.app.background, "start in a real native Blender window"
assert evidence.is_dir() and not list(evidence.iterdir()), "choose an empty evidence folder"

def mark(stage):
    with (evidence / "PROBE-STAGES.txt").open("a", encoding="ascii") as trace:
        trace.write(stage + "\n")
    print("SWAGE_PROBE " + stage, flush=True)

mark("python-entered")
assert bpy.ops.preferences.addon_enable(module="swage_studio")=={"FINISHED"}
mark("addon-enabled")
from swage_studio import workspace

assert bpy.context.window.workspace.name=="Layout"
record={}
win=bpy.context.window
original=win.workspace
objects=set(obj.name for obj in bpy.context.scene.objects)
bpy.context.preferences.edit.use_global_undo=True


def snapshot(name):
    result=bpy.ops.screen.screenshot(filepath=str(evidence/name))
    assert result=={"FINISHED"} and (evidence/name).is_file()


def step():
    try:
        phase=record.get("phase",0)
        stage=("open-workspace", "review", "apply", "undo", "redo", "redone-snapshot")[phase]
        mark("begin-" + stage)
        if phase == 0:
            try:
                import gpu
                backend = gpu.platform.backend_type_get()
                if backend in {"OPENGL", "VULKAN", "METAL", "NONE"}:
                    mark("backend-" + backend.lower())
            except Exception:
                mark("backend-unavailable")
        screen=win.screen
        area=next(a for a in screen.areas if a.type=="VIEW_3D")
        region=next(r for r in area.regions if r.type=="WINDOW")
        with bpy.context.temp_override(window=win, area=area, region=region):
            if phase==0:
                assert bpy.ops.swage_studio.open_workspace()=={"FINISHED"}
            elif phase==1:
                assert win.workspace!=original and workspace.swage_workspace()==win.workspace
                assert workspace.EXPECTED_EDITORS.issubset({a.type for a in screen.areas})
                assert area.spaces.active.show_region_ui
                workspace.select_studio_sidebar(screen)
                assert bpy.ops.swage_studio.review_job(filepath=str(fixture))=={"FINISHED"}
                assert set(obj.name for obj in bpy.context.scene.objects)==objects
            elif phase==2:
                snapshot("01-Reviewed.png")
                assert bpy.ops.swage_studio.apply_job()=={"FINISHED"}
                assert len(bpy.context.scene.collection.children["Reviewed Desk Prop Set"].objects)==3
            elif phase==3:
                snapshot("02-Applied.png")
                assert bpy.ops.ed.undo.poll() and bpy.ops.ed.undo()=={"FINISHED"}
                assert set(obj.name for obj in bpy.context.scene.objects)==objects
                assert not bpy.context.scene.collection.children.get("Reviewed Desk Prop Set")
            elif phase==4:
                snapshot("03-Undone.png")
                assert bpy.ops.ed.redo()=={"FINISHED"}
                assert len(bpy.context.scene.collection.children["Reviewed Desk Prop Set"].objects)==3
            else:
                snapshot("04-Redone.png")
                mark("visual-assertions-passed")
                (evidence/"PASS.txt").write_text("Native viewport/workspace, review, apply, one Undo, and Redo\n",encoding="utf-8")
                bpy.ops.wm.quit_blender()
                return None
        mark("passed-" + stage)
        record["phase"]=phase+1
        return .6
    except Exception as exc:
        # Keep full traceback in the disposable workspace, not the failure artifact.
        (evidence/"probe-local-traceback.txt").write_text(traceback.format_exc(),encoding="utf-8")
        mark("timer-error")
        (evidence/"FAIL.txt").write_text("timer-error " + type(exc).__name__ + "\n", encoding="ascii")
        return None

bpy.app.timers.register(step,first_interval=1.2)
mark("timer-registered")
