# Run the exact native Setup gate

Keep this as a test job only. Do not add a release upload until there is an exact passing observation and the normal publication decision. Use a fresh Windows desktop runner, not a user's personal PC. Current GitHub Windows Server 2022 runner images list Inno Setup 6.7.1 already installed. Do not invoke an installer action to fetch random tooling or drivers.

An official portable fixture is:
https://download.blender.org/release/Blender5.3/blender-5.3.0-windows-x64.zip
(425,299,259 bytes). Obtain its expected digest from:
https://download.blender.org/release/Blender5.3/blender-5.3.0.sha256

Extract exactly one checksum entry matching the exact ZIP basename and compare SHA-256 and size before expanding. Preserve that official checksum entry as evidence. If it is unavailable or ambiguous, stop. Do not use a search snippet, third-party mirror hash, or random GPU/runtime workaround. In the test environment only, fetch-native-fixture.ps1 implements these exact checks, with no redirects or bundled copy in the final setup.

From PowerShell 7 on that native runner:

    # In installer/launcher; use Go 1.27.5 already provisioned.
    go test -count=1 ./...
    go build -trimpath -buildvcs=false -ldflags "-s -w -H windowsgui" -o SwageStudio.exe .
    # Use build-setup.ps1 with EXACT-BUILD-INPUTS.json and approved archive paths.

    # Use the output SHA256SUMS.txt to pin the exact Setup file.
    ./native-gate.ps1 -Setup <absolute-Setup.exe> -SetupSHA256 <exact-Setup-SHA> -Blender <absolute-verified-fixture-blender.exe> -LiveWindowProbe <absolute-editor-tests/live_window.py> -JobFixture <absolute-editor-examples/desk-prop.swage-job.json> -Evidence <fresh-output>

Use the editor checkout's owned, exact test script and job. The product launcher never runs that Python proof; the explicit CI-only Blender process does. A passing run has the installer log, Blender window title, four actual screenshots, and PASS.txt/JSON confirming the installed editor's Review → Apply → Undo → Redo. If the host has no usable graphics context, the gate fails. Log AdministratorRunner separately. A hosted admin smoke is not an actual standard-user or end-user-PC test. Use -RequireStandardUser for an approved fresh Windows machine/VM to obtain that evidence. Personal-profile mode needs a separate scoped manual test.
