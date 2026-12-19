# Swage Studio native setup candidate

Source for a directly downloadable Inno Setup EXE. Swage Studio uses the official
Blender editor plus the local swage_studio add-on. It is not a Blender replacement
or a C++ rewrite. Windows x64 Blender 4.3+ is a separate prerequisite. Setup checks
that the explicitly selected executable is a local x64 PE and reports a compatible
Blender version. It does not authenticate a publisher certificate or download Blender.

- **Isolated**, the default, explicitly enables the shipped local add-on for
  that launch. It uses its own versioned profile under Local AppData and disables
  Blender network access for that process. The launcher clears inherited
  Blender/Python path overrides before setting its own, and validates every
  shipped file against the release payload manifest before launch.
- **Personal**, an explicit choice, opens the ordinary Blender user profile.
  It does not enable or install an add-on into that profile for you. The
  local guide describes installing either of the two included Blender add-on
  ZIPs manually inside Blender, never both. The launcher does not change
  Blender preferences and disables auto-execution from .blend files.
- Setup is per-user under Local AppData Programs. It writes two app-owned HKCU
  values for selected path and profile mode. Canceling before Install leaves no
  install by design; native uninstall/upgrade behavior needs the gate below.
  The uninstaller removes packaged files and its own registry values, not the
  user's .blend files, their personal Blender or the separate Swage profile.
- No agent account is a prerequisite and agent-host enrollment is separate.

## Reproducible build inputs

1. Known Go 1.27.5, GOOS=windows, GOARCH=amd64, CGO_ENABLED=0. From launcher:
   go build -trimpath -buildvcs=false -ldflags "-s -w -H windowsgui" -o SwageStudio.exe .
2. Known installed Inno Setup 6.7.1 and Python 3.11+. Provide approved SHA-256
   for the launcher and the exact *paired* editor archives. The preparer checks
   x64 PE, hashes, fixed archive root, path safety, exact same code within both
   editor archives, and extension identity/version before it writes a fresh
   local build payload.
3. Native PowerShell example, from this project folder:

    ./build-setup.ps1 -Version 0.1.0 -ISCC <installed-ISCC.exe> -Launcher <verified-exe> -LauncherSHA256 <hash> -Addon <legacy-zip> -AddonSHA256 <hash> -Extension <extension-zip> -ExtensionSHA256 <hash> -Output <new-folder>

   On success expect one directly downloadable Setup.exe and SHA256SUMS.txt.
   There is no update fetch or signing in this build script. Code signing of
   release executables is separate, and unsigned candidates must be labeled.

## Native release gate, not yet run

Build the exact setup on Windows and test a clean, standard-user Windows x64
account. Hosted Windows runners can provide a build and GUI smoke; an
administrator runner is not standard-user installation evidence. Test direct
download/extract of installer, Cancel, invalid Blender path, default isolated
install, foreground Blender editor plus addon, F3 / Open Swage Workspace and
Review/Apply with exact demo recipe, update to same/new root, personal profile
mode, and uninstall preserving existing personal settings/projects. Test spaces
and Unicode; do not bypass Windows SmartScreen or platform policy. A fixture
Blender build may be downloaded only by CI/testers from blender.org, verified
against the official checksum first; setup itself never downloads Blender.

The exact installer supports automated isolated test installs only after an
explicit /SwageEditorOnly=1 /ProfileMode=isolated /BlenderPath=<trusted-exe>
opt-in; silent launches without those values are rejected. This shortcut still
validates the prerequisite, and never selects personal or agent-host mode.
Do not treat --background proof as a foreground Windows editor test.

Primary references:
https://docs.blender.org/manual/en/latest/advanced/blender_directory_layout.html
https://docs.blender.org/manual/en/5.0/advanced/command_line/arguments.html
https://jrsoftware.org/inno-setup/documentation/topic_setup_privilegesrequired.htm
https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/code-signing-options
