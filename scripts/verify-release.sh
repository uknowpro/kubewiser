#!/usr/bin/env bash
# Verify the complete release asset set against the checkout that built it.
set -euo pipefail
export LC_ALL=C

root="$(cd "$(dirname "$0")/.." && pwd)"
require_native=0
if [[ "${1:-}" == --require-native ]]; then
  require_native=1
  shift
fi
version="${1:-}"
if [[ $# -gt 2 || ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  printf 'usage: bash scripts/verify-release.sh [--require-native] TAG [ASSET_DIR]\n' >&2
  exit 2
fi
commit="$(git -C "$root" rev-parse HEAD)"
cd "${2:-$root/dist/$version}"

archives=()
for platform in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
  archives+=("./kubewiser_${version}_${platform}.tar.gz")
done
for platform in windows_amd64 windows_386; do
  archives+=("./kubewiser_${version}_${platform}.zip")
done
chart="./kubewiser_chart_${version}.tar.gz"
demo="./kubewiser_demo-app_${version}.zip"
archives+=("$chart" "$demo")

expected_archives="$(printf '%s\n' "${archives[@]}" | sort)"
actual_archives="$(printf '%s\n' ./*.tar.gz ./*.zip | sort)"
if [[ "$actual_archives" != "$expected_archives" ]]; then
  printf 'Unexpected release archive inventory.\n' >&2
  exit 1
fi
checksum=(sha256sum)
if ! command -v sha256sum >/dev/null; then checksum=(shasum -a 256); fi
normalize_checksums() {
  # sha256sum on Windows marks binary-mode records with an asterisk.
  sed -E 's/^([[:xdigit:]]{64}) \*/\1  /' | sort
}
declared_checksums="$(normalize_checksums < checksums.txt)"
computed_checksums="$("${checksum[@]}" "${archives[@]}" | normalize_checksums)"
if [[ "$computed_checksums" != "$declared_checksums" ]]; then
  printf 'Release archive checksums or checksum inventory differ.\n' >&2
  exit 1
fi

check_license() {
  local archive="$1" member="$2" expected="$3"
  if [[ "$archive" == *.zip ]]; then
    unzip -p "$archive" "$member"
  else
    tar -xOzf "$archive" "$member"
  fi | cmp -s "$expected" - || {
    printf 'License verification failed for %s (%s).\n' "$archive" "$member" >&2
    return 1
  }
}
for archive in "${archives[@]}"; do
  if [[ "$archive" == *.zip ]]; then
    members="$(unzip -Z1 "$archive")"
  else
    members="$(tar -tzf "$archive")"
  fi
  if grep -Eq '(^|/)LICENSE-MIT$' <<<"$members"; then
    printf 'Obsolete project license in %s (LICENSE-MIT).\n' "$archive" >&2
    exit 1
  fi

  prefix=
  if [[ "$archive" == "$chart" ]]; then prefix=kubewiser/; fi
  check_license "$archive" "${prefix}LICENSE" "$root/LICENSE"
  if [[ "$archive" != "$chart" && "$archive" != "$demo" ]]; then
    check_license "$archive" THIRD_PARTY_NOTICES.txt "$root/THIRD_PARTY_NOTICES.txt"
  fi
done

pinned_go="$(tr -d '\r\n' < "$root/.go-version")"
toolchain="$(sed -n 's/^toolchain=//p' build-info.txt)"
if [[ "$(wc -l < build-info.txt)" -ne 4 ]] ||
  ! grep -Fxq "version=$version" build-info.txt ||
  ! grep -Fxq "commit=$commit" build-info.txt ||
  ! grep -Fxq 'cgo=0' build-info.txt ||
  [[ "$toolchain" != "go version go$pinned_go "* ]]; then
  printf 'Release build metadata differs from the checkout.\n' >&2
  exit 1
fi

scratch="$(cd "${TMPDIR:-/tmp}" && mktemp -d "$PWD/kubewiser-release-verify.XXXXXX")"
trap 'rm -rf -- "$scratch"' EXIT
demo_dir="$scratch/demo"
unzip -q "$demo" -d "$demo_dir"
(
  cd "$demo_dir"
  "${checksum[@]}" -c SHA256SUMS.txt
  grep -Fq '<html lang="en">' review.en.html
  grep -Fq '<html lang="ko">' review.ko.html
)

verify_packaged_cli() {
  local os="$1" arch="$2" platform_dir="$scratch/$1-$2"
  local asset="./kubewiser_${version}_${1}_${2}" cli="$scratch/$1-$2/kubewiser"
  local expected="kubewiser $version (commit $commit; $os/$arch)"
  local members=(kubewiser kubewise)
  mkdir -- "$platform_dir"
  if [[ "$os" == windows ]]; then
    cli+=.exe
    unzip -q "$asset.zip" kubewiser.exe -d "$platform_dir"
  else
    if [[ "$os" == linux ]]; then members+=(kubewiser-operator); fi
    tar -xzf "$asset.tar.gz" -C "$platform_dir" "${members[@]}"
    test "$("$platform_dir/kubewise" --version)" = "$expected"
    if [[ "$os" == linux ]]; then
      test "$("$platform_dir/kubewiser-operator" --version)" = "kubewiser-operator $version (commit $commit; linux/$arch)"
    fi
  fi
  test "$("$cli" --version)" = "$expected"

  (
    cd "$demo_dir"
    gate_status=0
    gate_result=$(bash docs/examples/network-migration/review-ci.sh "$cli" "$platform_dir/network-review") || gate_status=$?
    printf '%s\n' "$gate_result"
    [[ "$gate_status" -eq 1 && "$gate_result" == 'Network gate exits: baseline=0 candidate=1.'* ]]

    profile=docs/examples/network-migration/review-profile.json
    bundle="$platform_dir/pr-review"
    archive="$platform_dir/pr-review.zip"
    "$cli" review validate --profile "$profile" --before-root . --after-root . >/dev/null
    status=0
    "$cli" review run --profile "$profile" --before-root . --after-root . \
      --before-ref "$commit" --after-ref "$commit" --output "$bundle" >"$platform_dir/run.json" || status=$?
    test "$status" -eq 1
    "$cli" review pack --bundle "$bundle" --output "$archive" >/dev/null
    "$cli" review verify --archive "$archive" >"$platform_dir/verified.json"
    cmp -s "$bundle/review.json" "$platform_dir/verified.json"
    cmp -s "$platform_dir/run.json" "$platform_dir/verified.json"
    grep -Fq "\"tool_version\": \"$version\"" "$platform_dir/verified.json"
    grep -Fq "\"tool_commit\": \"$commit\"" "$platform_dir/verified.json"
    grep -Fq '<html lang="en">' "$bundle/review.en.html"
    grep -Fq '<html lang="ko">' "$bundle/review.ko.html"
    printf 'Packaged CLI and PR review ZIP verified on %s/%s.\n' "$os" "$arch"
  )
}

host="$(uname -s)/$(uname -m)"
case "$host" in
  Linux/x86_64) verify_packaged_cli linux amd64 ;;
  Linux/aarch64) verify_packaged_cli linux arm64 ;;
  Darwin/x86_64) verify_packaged_cli darwin amd64 ;;
  Darwin/arm64) verify_packaged_cli darwin arm64 ;;
  MINGW*/x86_64|MSYS*/x86_64)
    verify_packaged_cli windows amd64
    verify_packaged_cli windows 386
    ;;
  MINGW*/i686|MSYS*/i686) verify_packaged_cli windows 386 ;;
  *)
    if [[ "$require_native" == 1 ]]; then
      printf 'No packaged CLI can be verified on host %s.\n' "$host" >&2
      exit 2
    fi
    ;;
esac

printf 'Release archives and metadata verified for %s (%s).\n' "$version" "$commit"
