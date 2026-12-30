#!/usr/bin/env bash
set -euo pipefail

version=${1:-}
output_dir=${2:-bin/releases}

if [[ ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    printf 'Usage: bash scripts/package-release.sh MAJOR.MINOR.PATCH [output-directory]\n' >&2
    exit 2
fi

go mod download
go_root=$(go env GOROOT)
sys_source=$(go list -m -f '{{.Dir}}' golang.org/x/sys)
purego_source=$(go list -m -f '{{.Dir}}' github.com/ebitengine/purego)

stage_dir=$(mktemp -d)
trap 'rm -rf -- "$stage_dir"' EXIT
mkdir -p "$output_dir" "$stage_dir/licenses"
cp LICENSE "$stage_dir/"
cp "$go_root/LICENSE" "$stage_dir/licenses/Go.txt"
cp "$sys_source/LICENSE" "$stage_dir/licenses/golang.org-x-sys.txt"
cp "$sys_source/PATENTS" "$stage_dir/licenses/golang.org-x-sys-PATENTS.txt"

for os in linux darwin; do
    if [[ $os == darwin ]]; then
        cp "$purego_source/LICENSE" "$stage_dir/licenses/purego.txt"
    fi
    for arch in amd64 arm64; do
        CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
            -ldflags "-X main.version=$version" -o "$stage_dir/usbgamepad-monitor" .
        tar -czf "$output_dir/usbgamepad-monitor-$version-$os-$arch.tar.gz" \
            -C "$stage_dir" usbgamepad-monitor LICENSE licenses
    done
done
