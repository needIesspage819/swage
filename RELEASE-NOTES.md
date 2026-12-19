# Swage 0.1.2 — preserve bevels and evaluated mesh shape

- Export now applies supported Blender modifiers to the outgoing GLB while leaving the .blend unmodified. It explicitly rejects unsupported mixed shape-key and modifier cases instead of silently losing detail.
- The first RAO model verified in Blender preserved **3,180 triangles across all 25 meshes**, where 0.1.1's GLB had 588. Node counts, transforms and material counts agreed.
- The optional triangle cap is still per mesh. The Wayfinder's 188-triangle maximum passes 188 and fails 187 without a final GLB. The Roblox preset is 20,000 per mesh for general assets; avatar rules differ.
- Verified with real Blender 4.3.2 on Linux through the same Go runner. Windows x64 is cross-compiled; native Windows and Roblox Studio imports are not yet verified. This unsigned portable preview is not an installer.
- The app uses your separately installed Blender. No source Blender distribution, personal data, old promotional render, or third-party catalog assets are included.
