#!/usr/bin/env bash
# Compatibility entry point. All backup and web logic now runs in Go.
set -euo pipefail
task_script_path="$(readlink -f -- "${BASH_SOURCE[0]}")"
task_install_root="$(cd -- "$(dirname -- "$task_script_path")" && pwd)"
task_go_binary="$task_install_root/bin/backupctl"
if [[ ! -x "$task_go_binary" ]]; then
    printf 'Go 程序尚未构建。请运行: bash %s/scripts/build.sh\n' "$task_install_root" >&2
    exit 1
fi
export BACKUP_MANAGER_ROOT="${BACKUP_MANAGER_ROOT:-$task_install_root}"
exec "$task_go_binary" "$@"
