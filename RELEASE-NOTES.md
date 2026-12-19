# Swage 0.1.4

- Add optional build templates for repeated parts. References may change only the name, position, and rotation; geometry, color, and limits still use the same strict validation.
- The Optic 07 recipe now uses two templates for 60 repeated parts: 24,480 → 21,416 bytes in the same JSON formatting. Native Blender verified the same 96 meshes, world geometry, transforms, eight materials, and 118,856 triangles.
- Expanded parts still obey your configured mesh triangle limits. Jobs do not overwrite existing files or modify input scenes. Recipes without templates still run.
- Portable Windows x64 preview requires your installed Blender. Native Windows smoke results are recorded separately in the release package build information; Roblox Studio and your PC are not covered by the Blender tests.
