# Releases

End users do not need Go, Helm, or kubectl for the offline CLI and MCP tool. Build maintainers need Go (pinned in `.go-version`), Git, Bash, tar, gzip, zip and a SHA-256 utility. On Windows, use GNU tar from Git Bash to record the executable modes in Linux and macOS archives.

## Platforms

| OS | Architecture | Archive suffix |
| --- | --- | --- |
| Linux | Intel/AMD 64-bit | linux_amd64 |
| Linux | ARM64 | linux_arm64 |
| macOS | Intel | darwin_amd64 |
| macOS | Apple Silicon | darwin_arm64 |
| Windows 10+ | Intel/AMD 64-bit | windows_amd64 (ZIP) |
| Windows 10+ | Intel/AMD 32-bit | windows_386 (ZIP) |

Builds use `CGO_ENABLED=0`; Linux binaries do not require a system libc. OS compatibility still follows the pinned Go toolchain's supported OS versions. macOS binaries are not Developer ID signed or notarized. Cross-compilation alone is not a native runtime test. CI is configured to run tests on the four Linux/macOS runners plus Windows Server 2022.

## Local preparation

```sh
go test -race ./...
go vet ./...
bash scripts/release.sh v0.0.0-local
bash scripts/verify-release.sh v0.0.0-local
```

Outputs are under `dist/<tag>/`. The platform archives include the executable, project license, third-party notices and README. The same command packages the Helm chart and a demo ZIP with synthetic inputs, reports in both languages, and a Bash example for reproducing the CI gate. Its `START.md` also shows how to create and verify a PR review ZIP using the included profile. All archives include the project's `LICENSE` at the root of platform and demo archives and under `kubewiser/` in the Helm chart. `checksums.txt` covers every archive. The demo ZIP also includes `SHA256SUMS.txt` for verifying its extracted files. Build from a clean checkout for a release. Existing output directories are rejected. Run the verifier from the commit that built the packages. It compares the expected archive list, recorded SHA-256 checksums, project license and build metadata with the release checkout. It also checks the third-party notices in all six binary archives, rejects obsolete `LICENSE-MIT` copies in any archive and verifies the ZIP demo in both languages. On Linux amd64/arm64, macOS Intel/Apple Silicon and Windows x86 Git Bash, it also runs the matching packaged CLI. The verifier reruns the demo gate and verifies a new PR review ZIP, comparing its JSON with the saved bundle and checking that both HTML languages were generated. The Ubuntu packaging job exercises the Linux amd64 archive. In the tag workflow, each of the other release hosts also runs the verifier against the same archives. The workflow uses `--require-native` so an unsupported host cannot pass the execution check.

Starting with v0.3.0-alpha.1, Linux archives include the optional `kubewiser-operator` binary and the same release contains a Helm chart archive. Current release builds inject the same version and commit into the CLI and the Operator. See [operator setup](operator.md) for building and supplying a controller image.

### PR review pilot compatibility

Build from the checkout that contains the PR review pilot to use `review run` and ZIP sharing. The published `v0.3.0-alpha.3` supports offline network comparison with `plan upgrade --network-review` and does not include the PR bundle commands. Keep the original binary version and bundle when transferring team evidence. The current verifier reads both pilot bundle versions. When returning to the original pilot build, unpack a v1 ZIP with the current CLI and pass the resulting directory to the earlier CLI with `review verify --bundle DIR`. Use the current verifier for stored v2 bundles, including those that record the GitHub check ID. The current verifier also accepts earlier v2 bundles that lack the check ID. [PR review and bundle formats](platform-pilot.md#번들-및-이력)

## GitHub release

To rehearse packaging, open **Actions → Release draft → Run workflow** and select `main`. The run uses version `v0.0.0-release-rehearsal`. It builds and checks the same archive types on the same runners as the tag workflow and retains the packages as a GitHub Actions artifact. Draft creation runs only for a tag push.

Add bilingual release notes at `docs/release-notes/<tag>.md`. Commit and push them, then review CI for the commit you plan to tag.

```sh
tag=vX.Y.Z-alpha.N # Replace with the prepared release version.
test -f "docs/release-notes/$tag.md" &&
  git tag -a "$tag" -m "Kubewiser $tag" &&
  git push origin "refs/tags/$tag"
```

The tag workflow runs the six source test jobs and builds the release archives once. The packaging job checks the archive inventory, checksums, project license and required third-party notices, and runs the Linux amd64 CLI. Linux arm64, macOS Intel, macOS Apple Silicon and Windows runners download that same Actions artifact by ID and run the packaged CLI. The Windows runner exercises both Windows builds. After those jobs pass, the draft job downloads the same artifact to create a **draft** GitHub Release. It then compares the names, upload states and SHA-256 digests reported by GitHub with the eight archives, `checksums.txt` and `build-info.txt` from that artifact. A retry verifies an existing draft against the same Actions artifact. A mismatch fails the job and leaves the draft attachments available for review. If the artifact expires before the draft exists, rerun all jobs to rebuild and recheck it. For an existing draft, use the saved copy of the artifact used to upload its files. Review the draft assets and test results before publishing in GitHub. A prerelease tag also marks the release as a prerelease. Existing releases are not overwritten automatically. The current feature set is an initial alpha; see README for inspection coverage.

## Installation without Go

Download the matching archive and `checksums.txt` from the same release. Verify the chosen archive against its entry. To verify every checksum, also download the other platform archives, the Helm chart archive and the synthetic demo ZIP.

```sh
# Linux: compare this output with the corresponding checksums.txt entry.
sha256sum kubewiser_v0.3.0-alpha.3_linux_amd64.tar.gz
# macOS equivalent:
shasum -a 256 kubewiser_v0.3.0-alpha.3_darwin_arm64.tar.gz
```

Extract the matching archive, then install the executable:

```sh
tar -xzf kubewiser_v0.3.0-alpha.3_linux_amd64.tar.gz
mkdir -p "$HOME/.local/bin"
install -m 0755 kubewiser "$HOME/.local/bin/kubewiser"
export PATH="$HOME/.local/bin:$PATH"
kubewiser --version
```

Use the macOS archive name when installing on macOS. Persist the PATH addition in your shell configuration if necessary. Unsigned macOS downloads may require explicit approval in System Settings > Privacy & Security; verify the source and checksum first. Signing/notarization and Homebrew distribution are future work, not part of these archives.

For MCP, configure the client to launch the installed absolute executable path with `mcp --input /absolute/path/to/manifests`. No Go installation is required on the client machine.

## Windows 10 x64 and x86

Windows 10 64-bit (Intel/AMD) is the target. Go's documented minimum is Windows 10 for Go 1.21 and later: https://go.dev/wiki/MinimumRequirements. CI executes on Windows Server 2022, not a Windows 10 desktop; Windows 10 device testing remains a separate validation step. Windows x86 (386) is also packaged and tested under WOW64 on the same runner; no native 32-bit Windows 10 device has been tested. Windows ARM64 binaries are not included.

Download the Windows ZIP and checksums.txt from the same release. In PowerShell:

```powershell
Get-FileHash .\kubewiser_v0.3.0-alpha.3_windows_amd64.zip -Algorithm SHA256
# Compare with the matching entry in checksums.txt before extraction.
Expand-Archive .\kubewiser_v0.3.0-alpha.3_windows_amd64.zip -DestinationPath .\kubewiser
cd .\kubewiser
.\kubewiser.exe --version
.\kubewiser.exe scan files --target-version 1.32 --format json "C:\deploy manifests"
.\kubewiser.exe mcp --input "C:\deploy manifests"
```

Use an absolute executable path in your MCP client configuration; JSON Windows paths require escaped backslashes (for example `C:\\Tools\\kubewiser\\kubewiser.exe`). No Go, WSL, Bash, Helm or kubectl installation is needed for the current executable. It is a console application: run it from PowerShell or CMD rather than double-clicking. The executable is not Authenticode-signed; Windows may display a SmartScreen prompt.

## Offline transfer and report retention / 폐쇄망 전달과 보고서 보관

On a connected machine, obtain the platform archive, `checksums.txt`, `build-info.txt`, and `kubewiser_demo-app_v0.3.0-alpha.3.zip` from the same release. Transfer these files through your approved channel. For operational reviews, transfer your own authorized manifests and saved evidence in place of the synthetic demo. [v0.3.0-alpha.3 release](https://github.com/uknowpro/kubewiser/releases/tag/v0.3.0-alpha.3)

연결된 환경에서 실행 파일과 체크섬, 빌드 정보, 예제 입력 ZIP을 받은 뒤 승인된 경로로 반입합니다. 운영 검토에 사용할 매니페스트와 관측 기록은 별도로 준비합니다.

On Windows, perform the following from a staging folder containing the transferred files. Use the matching ZIP filename for Windows x86. The example verifies both archives against the checksums from the same release. It uses a portable installation in `tool` with no PATH changes.

```powershell
$tag = 'v0.3.0-alpha.3'
$zip = "kubewiser_${tag}_windows_amd64.zip"
$demoZip = "kubewiser_demo-app_$tag.zip"
$checksums = Get-Content -LiteralPath checksums.txt
foreach ($archive in @($zip, $demoZip)) {
    $entry = @($checksums | Where-Object { (($_ -split '\s+')[-1] -replace '^\*','') -eq "./$archive" })
    if ($entry.Count -ne 1 -or (Get-FileHash -LiteralPath $archive).Hash -ne ($entry[0] -split '\s+')[0]) {
        throw "Archive checksum mismatch: $archive"
    }
}

Expand-Archive -LiteralPath $zip -DestinationPath tool
Expand-Archive -LiteralPath $demoZip -DestinationPath review-inputs
$exe = (Resolve-Path -LiteralPath .\tool\kubewiser.exe).Path
$version = & $exe --version
if ($LASTEXITCODE -ne 0 -or !$version.StartsWith("kubewiser $tag ")) { throw 'Unexpected Kubewiser version' }

New-Item -ItemType Directory -Path review-output | Out-Null
$report = (Resolve-Path -LiteralPath review-output).Path
$version | Set-Content -LiteralPath (Join-Path $report 'version.txt') -Encoding utf8
Copy-Item -LiteralPath checksums.txt,build-info.txt -Destination $report
Push-Location -LiteralPath review-inputs
try {
    $demo = 'docs/examples/network-migration'
    $review = @('plan','upgrade','--source',"$demo/before.yaml",'--after',"$demo/after.yaml",'--namespace','demo','--from','1.24','--to','1.33',
        '--network-review','--network-policy-inventory','--flows',"$demo/before.jsonl",'--cgroup-evidence',"$demo/runtime/cgroups.json",
        '--runtime-evidence',"$demo/runtime/evidence.json")
    $json = & $exe @review --format json
    if ($LASTEXITCODE -ne 0) { throw 'JSON report failed' }
    $json | Set-Content -LiteralPath (Join-Path $report 'review.json') -Encoding utf8
    $html = & $exe @review --format html --lang ko
    if ($LASTEXITCODE -ne 0) { throw 'HTML report failed' }
    $html | Set-Content -LiteralPath (Join-Path $report 'review.ko.html') -Encoding utf8
} finally {
    Pop-Location
}
Compress-Archive -LiteralPath review-inputs,review-output -DestinationPath "kubewiser-review-$tag.zip"
Get-FileHash -LiteralPath "kubewiser-review-$tag.zip" -Algorithm SHA256
```

Keep the resulting ZIP and its SHA-256 together. The archive contains the exact input files, JSON and HTML reports, version and release build metadata. Treat copies of operational input and output as deployment records and store them under the same access controls. On Linux or macOS, verify the platform tarball, extract the executable to a local directory, and run the equivalent command in `review-inputs/START.md`.

## Alternate command and 32-bit Windows

Linux/macOS archives include both command names. Install both with `install -m 0755 kubewiser kubewise "$HOME/.local/bin/"`. Windows archives contain only `kubewiser.exe`; run `install.ps1` to register both names as hardlinks.

For Windows 10 32-bit, download the `windows_386.zip` archive from the same release and substitute its filename in the installation example. Both commands support the same flags and MCP behavior and display `kubewiser` in the version banner.

## Automatic Windows command registration

From the extracted ZIP, run `.\install.ps1` in PowerShell. It copies the single bundled EXE into `%LOCALAPPDATA%\kubewiser\versions\<content-hash>`, creates `kubewise.exe` as a hardlink to `kubewiser.exe`, and prepends that directory to user PATH and the current process PATH. No administrator privileges, profile edits, network requests, or duplicate executable data are needed. There are two visible names referencing the same file data; ZIP files still contain only one EXE.

Both `kubewiser --version` and `kubewise --version` then work in that PowerShell session and new child CMD processes. Restart existing terminal applications to refresh inherited PATH. Existing conflicting aliases or earlier system PATH commands can take precedence; inspect `Get-Command kubewise -All` / `where.exe kubewise` if necessary.

Hardlinks require a supported local filesystem and both names on the same volume; the default is normally on NTFS. Unsupported filesystems fail rather than silently creating a second executable copy. Existing unrelated executables are rejected. Re-running the same installer is idempotent. New binaries get a separate content-hash directory, so running older processes are not overwritten. Old version directories/PATH entries remain available for manual cleanup. `-InstallDir` can select a directory, but an existing different binary is never overwritten.

PowerShell execution policy may prevent downloaded scripts from running. Follow your organization's approved script-signing/unblocking process; the installer does not weaken policy. On locked-down systems the EXE can still be used directly.

To remove an installation, remove its directory from user PATH and delete that version directory once its processes have exited. Downloaded ZIPs and extracted source copies are separate from the installed hardlinked pair and may be removed after successful installation.

[Microsoft hardlink semantics](https://learn.microsoft.com/en-us/windows/win32/fileio/hard-links-and-junctions).
