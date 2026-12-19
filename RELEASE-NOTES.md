# Swage 0.1.5

- Build asymmetric section lofts with an editable cage and live subdivision. Includes the Drift shell example and a real Blender same-camera geometry comparison, not a production mouse.
- Windows can optionally remember the two explicitly selected Blender and workspace paths on this PC. No write on startup; moving a path doesn’t prevent launch; unchecking clears the local settings.
- Render a bounded **Studio Draft** PNG from trusted local Blender geometry via **Run job…** or CLI using a render JSON. This adds automatic framing and studio lighting for the preview only. Existing scene cameras, renders and source files are not edited.
- Native Linux Blender verified editable loft geometry and per-mesh GLB parity, along with old template and Wayfinder regressions and three real render jobs. Windows x64 compilation is a separate check; a candidate is not a native Windows Blender or Roblox Studio test.
