#!/usr/bin/env bash
# Verify the complete release asset set against the checkout that built it.
set -euo pipefail
export LC_ALL=C

root="$(cd "$(dirname "$0")/.." && pwd)"
version="${1:-}"
if [[ $# -gt 2 || ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  printf 'usage: bash scripts/verify-release.sh TAG [ASSET_DIR]\n' >&2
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
  prefix=
  if [[ "$archive" == "$chart" ]]; then prefix=kubewiser/; fi
  for license in LICENSE LICENSE-MIT; do
    check_license "$archive" "$prefix$license" "$root/$license"
  done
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

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) native_arch=amd64 ;;
  Linux/aarch64) native_arch=arm64 ;;
  *) native_arch= ;;
esac
if [[ -n "$native_arch" ]]; then
  tar -xzf "./kubewiser_${version}_linux_${native_arch}.tar.gz" -C "$scratch" kubewiser kubewise kubewiser-operator
  test "$("$scratch/kubewiser" --version)" = "kubewiser $version (commit $commit; linux/$native_arch)"
  test "$("$scratch/kubewise" --version)" = "kubewiser $version (commit $commit; linux/$native_arch)"
  test "$("$scratch/kubewiser-operator" --version)" = "kubewiser-operator $version (commit $commit; linux/$native_arch)"
  (
    cd "$demo_dir"
    gate_status=0
    gate_result=$(bash docs/examples/network-migration/review-ci.sh "$scratch/kubewiser" network-review) || gate_status=$?
    printf '%s\n' "$gate_result"
    [[ "$gate_status" -eq 1 && "$gate_result" == 'Network gate exits: baseline=0 candidate=1.'* ]]
  )
fi

printf 'Release archives and metadata verified for %s (%s).\n' "$version" "$commit"
