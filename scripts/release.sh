#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
version="${1:-}"
if [[ ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "usage: bash scripts/release.sh v0.1.0-alpha.1" >&2
  exit 2
fi
commit="$(git rev-parse HEAD)"
if [[ -n "$(git status --porcelain --untracked-files=normal)" ]]; then
  commit="${commit}-dirty"
fi
output="dist/$version"
if [[ -e "$output" ]]; then
  echo "Output already exists: $output (choose a new version or move it aside)" >&2
  exit 2
fi
mkdir -p dist
stage="$(mktemp -d dist/.release.XXXXXX)"
trap 'rm -rf "$stage"' EXIT
export CGO_ENABLED=0
host_os="$(go env GOHOSTOS)"
release_ldflags="-s -w -X github.com/uknowpro/kubewiser/internal/buildinfo.Version=$version -X github.com/uknowpro/kubewiser/internal/buildinfo.Commit=$commit"
license_docs=(LICENSE LICENSE-MIT)
release_docs=("${license_docs[@]}" README.md README.ko.md THIRD_PARTY_NOTICES.txt)
checksum=(sha256sum)
if ! command -v sha256sum >/dev/null; then checksum=(shasum -a 256); fi
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/386; do
  os="${target%/*}"
  arch="${target#*/}"
  name="kubewiser_${version}_${os}_${arch}"
  alias=kubewise
  binary=kubewiser
  if [[ "$os" == windows ]]; then binary=kubewiser.exe; alias=kubewise.exe; fi
  mkdir -p "$stage/$name"
  GOOS="$os" GOARCH="$arch" go build -mod=readonly -trimpath \
    -ldflags="$release_ldflags" \
    -o "$stage/$name/$binary" ./cmd/kubewiser
  if [[ "$os" != windows ]]; then cp "$stage/$name/$binary" "$stage/$name/$alias"; fi
  extra=()
  if [[ "$os" == linux ]]; then
    GOOS="$os" GOARCH="$arch" go build -mod=readonly -trimpath \
      -ldflags="$release_ldflags" -o "$stage/$name/kubewiser-operator" ./cmd/kubewiser-operator
    extra+=(kubewiser-operator)
  fi
  cp "${release_docs[@]}" "$stage/$name/"
  if [[ "$os" == windows ]]; then
    cp scripts/install-windows.ps1 "$stage/$name/install.ps1"
    (cd "$stage/$name" && zip -q "../$name.zip" "$binary" install.ps1 "${release_docs[@]}")
  elif [[ "$host_os" == windows ]]; then
    # Git Bash cannot reliably set POSIX executable bits on native Windows files.
    tar --mode=0755 -cf "$stage/$name/platform.tar" -C "$stage/$name" "$binary" "$alias" "${extra[@]}"
    tar --mode=0644 -rf "$stage/$name/platform.tar" -C "$stage/$name" "${release_docs[@]}"
    gzip -c "$stage/$name/platform.tar" > "$stage/$name.tar.gz"
  else
    tar -czf "$stage/$name.tar.gz" -C "$stage/$name" "$binary" "$alias" "${extra[@]}" "${release_docs[@]}"
  fi
  rm -rf "$stage/$name"
done
chart_stage="$stage/chart"
mkdir -- "$chart_stage"
cp -R -- charts/kubewiser "$chart_stage/"
cp -- "${license_docs[@]}" "$chart_stage/kubewiser/"
tar -czf "$stage/kubewiser_chart_${version}.tar.gz" -C "$chart_stage" kubewiser
rm -rf -- "$chart_stage"

host_arch="$(go env GOHOSTARCH)"
host_exe="$(GOOS="$host_os" GOARCH="$host_arch" go env GOEXE)"
demo_binary="$(cd "$stage" && pwd)/kubewiser-demo$host_exe"
GOOS="$host_os" GOARCH="$host_arch" go build -mod=readonly -trimpath \
  -ldflags="$release_ldflags" -o "$demo_binary" ./cmd/kubewiser
demo="docs/examples/network-migration"
demo_stage="$stage/demo-app"
mkdir -p "$demo_stage/$demo/runtime"
cp "${license_docs[@]}" "$demo_stage/"
cp docs/network-review.md "$demo_stage/docs/"
cp "$demo"/{before.yaml,after.yaml,before.jsonl,ci-gate.json,review-profile.json,review-ci.sh} "$demo_stage/$demo/"
cp "$demo/runtime"/{Dockerfile,cgroups.json,evidence.json} "$demo_stage/$demo/runtime/"
review=(
  plan upgrade --source "$demo/before.yaml" --after "$demo/after.yaml"
  --namespace demo --from 1.24 --to 1.33 --network-review --network-policy-inventory
  --flows "$demo/before.jsonl" --cgroup-evidence "$demo/runtime/cgroups.json"
  --runtime-evidence "$demo/runtime/evidence.json" --format html
)
(
  cd "$demo_stage"
  cat > START.md <<EOF
# demo-app offline upgrade review / 오프라인 업그레이드 검토

Extract this ZIP and run the command below from its root with kubewiser $version on your PATH. Use --lang en for the English report.

압축을 풀고 kubewiser $version 버전이 PATH에 등록된 상태에서 다음 명령을 실행합니다. 영문 보고서는 --lang en을 사용합니다.

    kubewiser ${review[*]} --lang ko

The archive includes synthetic inputs and both HTML reports. The Bash example compares the baseline and candidate. It exits 1 for the included candidate's new network policy block.

합성 입력과 영문·국문 HTML 보고서가 들어 있습니다. Bash 예제는 기준과 변경안을 비교합니다. 포함된 변경안은 새 네트워크 정책 차단 때문에 종료 코드 1을 반환합니다.

    bash $demo/review-ci.sh kubewiser network-review

To reproduce the PR review from this ZIP, validate the profile, save a bundle and verify the packed ZIP. The supplied candidate produces a gate block and saves the bundle with exit code 1.

PR 검토를 재현하려면 프로필을 확인하고 번들을 저장한 뒤 ZIP을 검증합니다. 포함한 후보안은 게이트 차단을 기록하고 종료 코드 1과 함께 번들을 저장합니다.

    kubewiser review validate --profile $demo/review-profile.json --before-root . --after-root .
    kubewiser review run --profile $demo/review-profile.json --before-root . --after-root . --before-ref ${commit%-dirty} --after-ref ${commit%-dirty} --output pr-review
    kubewiser review pack --bundle pr-review --output pr-review.zip
    kubewiser review verify --archive pr-review.zip
EOF
  "$demo_binary" "${review[@]}" --lang en > review.en.html
  "$demo_binary" "${review[@]}" --lang ko > review.ko.html
  { printf '%s\n' "${license_docs[@]}" START.md review.en.html review.ko.html; find docs -type f; } |
    LC_ALL=C sort |
    while IFS= read -r path; do "${checksum[@]}" "$path"; done > SHA256SUMS.txt
  zip -q -r "../kubewiser_demo-app_${version}.zip" "${license_docs[@]}" START.md SHA256SUMS.txt review.en.html review.ko.html docs
)
rm -rf "$demo_stage"
rm -f "$demo_binary"

(
  cd "$stage"
  "${checksum[@]}" ./*.tar.gz ./*.zip > checksums.txt
)
printf 'version=%s\ncommit=%s\ntoolchain=%s\ncgo=0\n' "$version" "$commit" "$(go version)" > "$stage/build-info.txt"
mv "$stage" "$output"
printf 'Release assets: %s\n' "$output"
