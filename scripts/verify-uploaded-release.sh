#!/usr/bin/env bash
# Compare GitHub release attachments with the locally verified packages.
set -euo pipefail
export LC_ALL=C

if [[ $# -ne 3 ]]; then
  printf 'usage: bash scripts/verify-uploaded-release.sh OWNER/REPO TAG ASSET_DIR\n' >&2
  exit 2
fi
repository="$1"
tag="$2"
cd -- "$3"

shopt -s nullglob
archives=(./*.tar.gz ./*.zip)
if (( ${#archives[@]} == 0 )); then
  printf 'No local release archives to verify.\n' >&2
  exit 1
fi
assets=("${archives[@]}" ./checksums.txt ./build-info.txt)
checksum=(sha256sum)
if ! command -v sha256sum >/dev/null; then checksum=(shasum -a 256); fi

expected="$(
  for asset in "${assets[@]}"; do
    record="$("${checksum[@]}" "$asset")" || exit 1
    printf '%s\tuploaded\tsha256:%s\n' "${asset#./}" "${record%% *}"
  done | sort
)"
actual="$(gh release view "$tag" --repo "$repository" --json assets \
  --jq '.assets[] | [.name, .state, .digest] | @tsv' | sort)"

if [[ "$actual" != "$expected" ]]; then
  printf 'GitHub release asset names, states or SHA-256 digests differ for %s (%s).\n' "$tag" "$repository" >&2
  diff -u <(printf '%s\n' "$expected") <(printf '%s\n' "$actual") >&2 || true
  exit 1
fi
printf 'GitHub release matches %s verified assets for %s (%s).\n' "${#assets[@]}" "$tag" "$repository"
