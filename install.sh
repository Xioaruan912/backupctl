#!/usr/bin/env bash
set -euo pipefail

task_install_source="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
task_install_prefix=/usr/local
task_install_root="$task_install_source"
task_install_binary=''
task_install_docker=0

usage() {
  cat <<'USAGE'
Usage: bash install.sh [--prefix DIR] [--root CONFIG_ROOT] [--binary PREBUILT_BINARY]
       bash install.sh --docker

Without --binary, build the frontend and Go executable from this checkout.
With --binary, install an existing Linux binary without Node or Go.
With --docker, create initial local access credentials and start Docker Compose.
Existing .env, backup.conf, source data and Docker volumes are preserved.
The installer does not start backups or activate systemd.
USAGE
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --prefix|--root|--binary)
      if [[ $# -lt 2 || -z "$2" ]]; then usage >&2; exit 2; fi
      case "$1" in
        --prefix) task_install_prefix="$2" ;;
        --root) task_install_root="$2" ;;
        --binary) task_install_binary="$2" ;;
      esac
      shift 2 ;;
    --help|-h) usage; exit 0 ;;
    --docker) task_install_docker=1; shift ;;
    *) printf 'Unknown option: %s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

if [[ "$task_install_docker" == 1 ]]; then
  if [[ "$task_install_prefix" != /usr/local || "$task_install_root" != "$task_install_source" || -n "$task_install_binary" ]]; then
    printf '%s\n' '--docker cannot be combined with --prefix, --root or --binary.' >&2
    exit 2
  fi
  if ! command -v docker >/dev/null 2>&1 || ! docker compose version >/dev/null 2>&1; then
    printf '%s\n' 'Docker and the Docker Compose plugin are required.' >&2
    exit 1
  fi
  if [[ ! -f "$task_install_source/compose.yaml" ]]; then
    printf '%s\n' 'compose.yaml is missing from this checkout.' >&2
    exit 1
  fi
  cd -- "$task_install_source"
  task_docker_compose=(docker compose --project-directory "$task_install_source" -f "$task_install_source/compose.yaml")
  task_docker_env_staging=''
  trap '[[ -z "$task_docker_env_staging" ]] || unlink -- "$task_docker_env_staging"' EXIT
  if [[ -z "${BACKUP_WEB_TOKEN:-}" ]]; then
    # An empty environment value must not shadow a valid token from .env.
    unset BACKUP_WEB_TOKEN
    if [[ ! -e "$task_install_source/.env" && ! -L "$task_install_source/.env" ]]; then
      task_docker_token="$(LC_ALL=C od -An -N32 -tx1 /dev/urandom | tr -d ' \n')"
      if [[ ! "$task_docker_token" =~ ^[a-f0-9]{64}$ ]]; then
        printf '%s\n' 'Could not generate a secure access token.' >&2
        exit 1
      fi
      task_docker_env_staging="$(mktemp "$task_install_source/.env.XXXXXX")"
      chmod 0600 "$task_docker_env_staging"
      printf 'BACKUP_WEB_TOKEN=%s\n' "$task_docker_token" > "$task_docker_env_staging"
      # Creating the final pathname with a hard link never replaces an existing .env.
      if ! ln -- "$task_docker_env_staging" "$task_install_source/.env" 2>/dev/null; then
        if [[ ! -f "$task_install_source/.env" ]]; then
          printf '%s\n' 'Could not save access credentials to .env.' >&2
          exit 1
        fi
      fi
      unlink -- "$task_docker_env_staging"
      task_docker_env_staging=''
      unset task_docker_token
    fi
  fi
  # Compose resolves dotenv quoting and interpolation; never source .env as shell code.
  "${task_docker_compose[@]}" config --quiet
  task_docker_interpolation="$("${task_docker_compose[@]}" config --environment)"
  task_docker_effective_source=''
  task_docker_effective_token=''
  while IFS= read -r task_docker_entry; do
    case "$task_docker_entry" in
      BACKUP_SOURCE_DIR=*) task_docker_effective_source="${task_docker_entry#BACKUP_SOURCE_DIR=}" ;;
      BACKUP_WEB_TOKEN=*) task_docker_effective_token="${task_docker_entry#BACKUP_WEB_TOKEN=}" ;;
    esac
  done <<< "$task_docker_interpolation"
  unset task_docker_interpolation task_docker_entry
  if [[ -z "$task_docker_effective_token" ]]; then
    printf '%s\n' 'BACKUP_WEB_TOKEN must not be empty. Existing .env was left unchanged.' >&2
    exit 1
  fi
  unset task_docker_effective_token
  if [[ -z "$task_docker_effective_source" ]]; then
    mkdir -p -- "$task_install_source/sources"
  fi
  "${task_docker_compose[@]}" up --build -d
  task_docker_endpoint="$("${task_docker_compose[@]}" port backup-manager 8787 2>/dev/null || true)"
  task_docker_endpoint="${task_docker_endpoint:-127.0.0.1:${BACKUP_WEB_PORT:-8787}}"
  printf '管理界面：http://%s\n' "$task_docker_endpoint"
  if [[ -n "${BACKUP_WEB_TOKEN:-}" ]]; then
    printf '%s\n' '访问密码使用当前 BACKUP_WEB_TOKEN 环境变量。'
  else
    printf '访问密码保存在 %s/.env，请在本机查看该文件后登录。\n' "$task_install_source"
  fi
  printf '%s\n' '项目来源填写容器路径 /source 或其子目录；现有配置和备份卷会保留。'
  exit 0
fi

if [[ "$task_install_prefix" != /* || "$task_install_root" != /* ]]; then
  printf '%s\n' '--prefix and --root must be absolute paths.' >&2
  exit 2
fi
if [[ -z "$task_install_binary" ]]; then
  bash "$task_install_source/scripts/build.sh"
  task_install_binary="$task_install_source/bin/backupctl"
fi
if [[ ! -f "$task_install_binary" || ! -x "$task_install_binary" ]]; then
  printf 'Executable not found: %s\n' "$task_install_binary" >&2
  exit 1
fi

mkdir -p -- "$task_install_prefix/bin" "$task_install_prefix/lib/backup-manager"
task_install_destination="$task_install_prefix/lib/backup-manager/backupctl"
task_install_staged="$(mktemp "$task_install_prefix/lib/backup-manager/.backupctl.XXXXXX")"
task_install_launcher="$(mktemp "$task_install_prefix/bin/.backupctl.XXXXXX")"
trap 'rm -f -- "$task_install_staged" "$task_install_launcher"' EXIT
install -m 0755 -- "$task_install_binary" "$task_install_staged"
{
  printf '#!/usr/bin/env bash\nset -e\n'
  printf 'default_root=%q\n' "$task_install_root"
  printf 'export BACKUP_MANAGER_ROOT="${BACKUP_MANAGER_ROOT:-$default_root}"\n'
  printf 'exec %q "$@"\n' "$task_install_destination"
} > "$task_install_launcher"
chmod 0755 "$task_install_launcher"
mv -f -- "$task_install_staged" "$task_install_destination"
mv -f -- "$task_install_launcher" "$task_install_prefix/bin/backupctl"
printf 'Installed %s/bin/backupctl\nConfig root: %s\n' "$task_install_prefix" "$task_install_root"
printf 'Start the GUI: %q web\n' "$task_install_prefix/bin/backupctl"
