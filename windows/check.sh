#!/bin/sh
# Usage: CC=x86_64-w64-mingw32-gcc sh check.sh /absolute/sdk /absolute/new-output
set -eu
umask 077
export LC_ALL=C GOTOOLCHAIN=local
cd "$(dirname "$0")"
test "$#" -eq 2 || { echo "Expected SDK path and new output directory" >&2; exit 2; }
sdk=$1
out=$2
case "$sdk" in /*) ;; *) exit 2 ;; esac
case "$out" in /*) ;; *) exit 2 ;; esac
if test -e "$out" || test -L "$out"; then echo "Output path already exists" >&2; exit 2; fi

hash_files() {
 if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}

go mod verify
test -z "$(gofmt -l cmd internal)"
CC="${HOST_CC:-cc}" go vet ./...
CC="${HOST_CC:-cc}" go test -race -count=1 ./...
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
 hash_files -c <<'HASHES'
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

# Test the native snapshot on the build host without loading Windows code.
# Only constants from the verified Go binding enter this test-only module.
mkdir params
cp sdk/go.mod params/
{ echo 'package fptr10'; sed -n '/^const ($/,/^)/p' sdk/fptr.go; } > params/constants.go
cp go.mod state.mod
cp go.sum state.sum
go mod edit -modfile=state.mod -replace=atol.ru/drivers10/fptr=./params
CC="${HOST_CC:-cc}" go test -race -count=1 -tags atol_sdk_test -modfile=state.mod ./internal/agent -run '^TestFiscalState'

# The example setup embeds exactly this worker. Neither executable carries a grant.
export GOOS=windows GOARCH=amd64 CGO_ENABLED=1 GOFLAGS="-mod=readonly -buildvcs=false"
service=RosliAtolExample.exe
setup=RosliAtolExampleSetup.exe
go build -trimpath -ldflags="-s -w" -o "cmd/setup/$service" ./cmd/service
go vet ./...
go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$setup" ./cmd/setup

# One copy of the origin table per program. The setup also contains the worker.
check_origins() {
 path=/api/v1/integrations/atol/
 echo "Checking example origins in $1"
 test "$(grep -aoF "$path" "$1" | wc -l)" -eq "$((3 * $2))" || {
  echo "Unexpected API origin count in $1" >&2; exit 1;
 }
 for name in app stage local; do
  test "$(grep -aoF "https://$name.example.invalid$path" "$1" | wc -l)" -eq "$2"
 done
 grep -aFq 'RosliAtolExample' "$1"
}
check_origins "cmd/setup/$service" 1
check_origins "$setup" 2
# The installer owns the package marker. The service reports its version on exchange.
grep -aFq 'EXAMPLE-PACKAGE/atol-service-v1/1.0.8/END' "$setup"
grep -aFq 'EXAMPLE_ATOL_SETUP_V2' "$setup"
mkdir "$out"
cp "cmd/setup/$service" "$setup" "$out/"
cp "$(go env GOROOT)/LICENSE" "$out/LICENSE-Go.txt"
cp "$(go list -m -f '{{.Dir}}' golang.org/x/sys)/LICENSE" "$out/LICENSE-x-sys.txt"
cd "$out"
hash_files "$service" "$setup" > SHA256SUMS
hash_files -c SHA256SUMS
