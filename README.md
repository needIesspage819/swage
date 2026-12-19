# Swage

A Blender companion for agents. Build editable .blend files from compact recipes, inspect meshes, and export GLB.

Swage is a lightweight Windows x64 interface and command runner for **your installed Blender**. Build boxes, cylinders, spheres and smooth turned profiles or hollow rings. Try examples/Optic-07.json for the full optical-lamp model. Agents write validated JSON recipes instead of new Python for routine modeling, inspection, and GLB export. The output is an editable, real Blender scene.

## Optic 07

A machined desktop light with an opal diffuser, turned rings, and a one-sided tilt hinge. Swage built the 96 meshes from [one recipe](examples/Optic-07.json); the finishing materials, lights and camera were set separately in Blender.

![Optic 07, three-quarter render of the assembled light](docs/images/optic-07.jpg)

![Optic 07, detail of the opal diffuser and metal tilt hinge](docs/images/optic-07-detail.jpg)

The native Blender scene and re-imported GLB each contained 118,856 triangles across 96 meshes. This is a detailed showcase, not a claim that this asset has been optimized for Roblox.

[Download Swage releases](https://github.com/needIesspage819/swage/releases) · [Swage ChatGPT plugin](https://chatgpt.com/plugins/Plugin_aa7716b3fe5881918d69e6c77060ea68)


**Current preview: v0.1.3.** Blender is neither bundled nor replaced. The portable executable is an unsigned preview, not a system-wide installer. Windows automation gates are not evidence that a particular PC or Studio import was tested.

## Start here

1. Run `Swage.exe`, select official `blender.exe`, then a working folder.
2. Copy a JSON recipe from `examples/` into that folder. Choose **Run job…**.
3. Inspect the new `.blend`, open it in full Blender when needed, or export a new GLB. Existing files are never overwritten by a job.

Quick actions can use **None**, **Roblox** (20,000 triangles per general-purpose mesh), or a custom cap. A JSON recipe uses only its own `preset` or `triangle_limit`. Swage refuses a result above the cap instead of decimating the object. [Roblox general mesh specifications](https://create.roblox.com/docs/art/modeling/specifications#geometry); avatar budgets differ.

```bat
start "" /wait "C:\Tools\Swage.exe" run --blender "C:\Path\To\blender.exe" --job "C:\MyAssets\my-job.json"
```

The command expects one validated JSON file and never accepts arbitrary Python. Use only trusted `.blend` files. Disabling auto-run does not make Blender a sandbox for untrusted content.

## Build and verification

```powershell
cd source
go test ./...
go build -trimpath -ldflags "-s -w -H windowsgui" -o Swage.exe .
```

Native Blender 4.3.2 on Linux passed 4 job types, exact cap tests, overwrite and path guards, and an evaluated-versus-exported triangle comparison: 25 meshes, 3,180 matching triangles, original `.blend` unchanged. New preview releases record platform and checks individually. Swage is not affiliated with Blender. See [Blender licensing](https://www.blender.org/about/license/).

Design inspiration: [Sculta, formerly Forma](https://github.com/wrong-nebula/sculta). Swage does not use the Sculta engine.
