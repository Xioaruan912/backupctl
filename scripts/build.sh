#!/usr/bin/env bash
set -euo pipefail

task_build_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
task_build_output="${1:-$task_build_root/bin/backupctl}"
if [[ $# -gt 1 || "${1:-}" == --help || "${1:-}" == -h ]]; then
  printf 'Usage: %s [output-binary]\n' "$0"
  exit "$(( $# > 1 ? 2 : 0 ))"
fi
if ! command -v go >/dev/null 2>&1 && [[ -x /usr/local/go/bin/go ]]; then
  export PATH="/usr/local/go/bin:$PATH"
fi
for task_build_tool in npm go; do
  if ! command -v "$task_build_tool" >/dev/null 2>&1; then
    printf 'Missing build dependency: %s\n' "$task_build_tool" >&2
    exit 1
  fi
done

npm ci --prefix "$task_build_root/web"
npm run build --prefix "$task_build_root/web"
mkdir -p "$task_build_root/internal/webui/dist"
# This directory contains generated frontend assets only.
rm -rf -- "$task_build_root/internal/webui/dist"
cp -R -- "$task_build_root/web/dist" "$task_build_root/internal/webui/dist"
mkdir -p -- "$(dirname -- "$task_build_output")"
cd -- "$task_build_root"
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o "$task_build_output" ./cmd/backupctl
printf 'Built %s\n' "$task_build_output"
