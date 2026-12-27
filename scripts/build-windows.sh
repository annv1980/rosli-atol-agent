#!/bin/sh
# Cross-compile the Windows x64 lab build with separately obtained ATOL headers and Go bindings.
# Usage: CC=x86_64-w64-mingw32-gcc sh scripts/build-windows.sh /path/to/fptr10 /outside/output
set -eu
cd "$(dirname "$0")/.."
if [ "$#" -ne 2 ]; then echo "Expected absolute SDK directory and new output directory" >&2; exit 2; fi
case "$1" in /*) sdk=$1 ;; *) exit 2 ;; esac
case "$2" in /*) out=$2 ;; *) exit 2 ;; esac
test ! -e "$out" || { echo "Output path already exists" >&2; exit 2; }
export GOTOOLCHAIN=local
go mod verify
build=$(mktemp -d)
trap 'rm -rf "$build"' EXIT
mkdir "$build/sdk"
cp -R cmd internal go.mod go.sum "$build/"
# Only the original Windows bindings from the audited 10.10.9.0 distribution.
for f in error.go fptr.go fptr_windows.go wchar.go libfptr10.h libfptr10_go.h; do
 cp "$sdk/$f" "$build/sdk/"
done
cd "$build"
(
 cd sdk
 shasum -a 256 -c <<'HASHES'
122dd08fa93b5cdc0fba609a3f34ddc222789e309540822b05665ca002036553  error.go
7ef3f74eceb97c8c1dd51666dc18dc488c601053a599bacab561f4c92a19cb50  fptr.go
1cb73340d4afe914ea425cf9f40e68c4981cc2a47920a8b3271d43bc80f3f5ef  fptr_windows.go
a7021f0221dc6fae7b37ca6e16b4296686b95b48c55f2008c69eacc01fa5245e  wchar.go
ad6ef2c4244808080d4d59612e5d62103944b74532e619bc285adc74824166b4  libfptr10.h
0beac10b2ad17647e5c07efc50856b16686473583d01c46c54ac574e1c25c714  libfptr10_go.h
HASHES
 go mod init atol.ru/drivers10/fptr
 go mod edit -go=1.26.0 -require=golang.org/x/sys@v0.51.0
)
go mod edit -require=atol.ru/drivers10/fptr@v0.0.0 -replace=atol.ru/drivers10/fptr=./sdk
export GOOS=windows GOARCH=amd64 CGO_ENABLED=1 GOFLAGS="-mod=readonly -buildvcs=false -tags=atol_native"

go build -trimpath -o cmd/setup/Rosli-ATOL-Lab.exe ./cmd/relay
go vet ./cmd/relay ./cmd/setup ./internal/relay ./internal/hardware
go build -trimpath -o Rosli-ATOL-Native-Setup.exe ./cmd/setup
mkdir "$out"
cp cmd/setup/Rosli-ATOL-Lab.exe Rosli-ATOL-Native-Setup.exe "$out/"
cp "$(go env GOROOT)/LICENSE" "$out/LICENSE-Go.txt"
cp "$(go list -m -f '{{.Dir}}' golang.org/x/sys)/LICENSE" "$out/LICENSE-x-sys.txt"
cd "$out"
shasum -a 256 ./*.exe > SHA256SUMS
cat SHA256SUMS
