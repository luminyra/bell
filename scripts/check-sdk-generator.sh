#!/bin/sh
# CI guard for the opt-in SDK generator.
# It proves that staging and Connect generation stay isolated from api/gen/go.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$root"

manifest=api/sdk-targets.yaml
template=api/buf.gen.sdk.yaml

test -s "$manifest"
test -s "$template"
grep -F 'version: 1' "$manifest" >/dev/null
grep -F 'status: pilot' "$manifest" >/dev/null
grep -F 'proto: api/proto' "$manifest" >/dev/null
grep -F 'buf_template: api/buf.gen.sdk.yaml' "$manifest" >/dev/null

target_block() {
    target=$1
    awk -v target="$target" '
        $0 == "  " target ":" { in_target=1; next }
        in_target && $0 ~ /^  [^[:space:]][^:]*:/ { exit }
        in_target { print }
    ' "$manifest"
}

check_target() {
    target=$1
    status=$2
    output=$3
    shift 3

    block=$(target_block "$target")
    test -n "$block"
    printf '%s\n' "$block" | grep -F "    status: $status" >/dev/null
    printf '%s\n' "$block" | grep -F "    output: $output" >/dev/null
    while [ "$#" -gt 0 ]; do
        printf '%s\n' "$block" | grep -F -- "$1" >/dev/null
        shift
    done
}

check_target go executable gen/sdk \
    'plugin: protoc-gen-go' \
    'plugin: protoc-gen-go-grpc' \
    'plugin: protoc-gen-connect-go' \
    'version: v1.36.12' \
    'version: v1.5.1' \
    'version: v1.20.0'
check_target typescript planned gen/sdk/typescript \
    'plugin: buf.build/bufbuild/es' \
    'plugin: buf.build/connectrpc/es' \
    'version: PIN_REQUIRED' \
    "- '@bufbuild/protobuf'" \
    "- '@connectrpc/connect'"
check_target swift planned gen/sdk/swift \
    'plugin: buf.build/apple/swift' \
    'plugin: buf.build/connectrpc/connect-swift' \
    'version: PIN_REQUIRED' \
    '- SwiftProtobuf' \
    '- Connect-Swift'
check_target kotlin planned gen/sdk/kotlin \
    'plugin: protoc-gen-grpc-kotlin' \
    'plugin: protobuf-java-and-kotlin-codegen' \
    'version: PIN_REQUIRED' \
    '- com.google.protobuf:protobuf-kotlin' \
    '- io.grpc:grpc-kotlin-stub'

for plugin in \
    'buf.build/bufbuild/es' \
    'buf.build/connectrpc/es' \
    'buf.build/apple/swift' \
    'buf.build/connectrpc/connect-swift' \
    'protoc-gen-grpc-kotlin' \
    'protobuf Java/Kotlin codegen'
do
    grep -F -- "$plugin" "$template" >/dev/null
done

if grep -E '^ *output: *(api/gen/go|gen/go)(/|$)' "$manifest" >/dev/null; then
    echo "SDK target manifest points at the default API output directory" >&2
    exit 1
fi

tmp=$(mktemp -d)
trap 'find "$tmp" -depth -delete' EXIT

snapshot() {
    find api/gen/go -type f -print | sort | while IFS= read -r file; do
        shasum "$file"
    done
}

before="$tmp/default-before"
after="$tmp/default-after"
snapshot > "$before"

SDK_OUTPUT_DIR="$tmp/sdk" ./scripts/generate-sdk.sh

snapshot > "$after"
if ! cmp -s "$before" "$after"; then
    echo "SDK generation changed api/gen/go" >&2
    diff -u "$before" "$after" >&2 || true
    exit 1
fi

for file in \
    "$tmp/sdk/go/bell/v1/bell.pb.go" \
    "$tmp/sdk/go/bell/v1/bell_grpc.pb.go" \
    "$tmp/sdk/connect-go/bell/v1/bellv1connect/bell.connect.go"
do
    test -s "$file"
done

if SDK_OUTPUT_DIR="$root/api/gen/go" ./scripts/generate-sdk.sh >"$tmp/guard.out" 2>&1; then
    echo "SDK_OUTPUT_DIR accepted the default API output directory" >&2
    exit 1
fi
grep -F "SDK_OUTPUT_DIR must stay outside" "$tmp/guard.out" >/dev/null

echo "SDK generator isolation check passed"
