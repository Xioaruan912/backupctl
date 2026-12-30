#!/usr/bin/env bash
set -euo pipefail

ROOT="/root/backup-manager"
ENV_FILE="$ROOT/.codex-autofix.env"
STATE_DIR="$ROOT/state"
LOG_DIR="$ROOT/logs"
LOCK_FILE="/run/backup-manager-autofix.lock"
COOLDOWN_FILE="$STATE_DIR/autofix-last-run"
CODEX_BIN="/root/.local/bin/codex"
ISOLATED_CODEX_HOME="$STATE_DIR/codex-home"

DRY_RUN=0
FORCE=0
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY_RUN=1 ;;
    --force) FORCE=1 ;;
    *) echo "Unknown arg: $arg" >&2; exit 2 ;;
  esac
done

export PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/root/.local/bin"

if [[ -f "$ENV_FILE" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "$ENV_FILE"
  set +a
fi

CODEX_MODEL="${CODEX_MODEL:-gpt-6.3-astra}"
CODEX_REASONING_EFFORT="${CODEX_REASONING_EFFORT:-low}"
AUTOFIX_COOLDOWN_SECONDS="${AUTOFIX_COOLDOWN_SECONDS:-43200}"
AUTOFIX_TIMEOUT_SECONDS="${AUTOFIX_TIMEOUT_SECONDS:-600}"

if [[ -z "${OPENAI_API_KEY:-}" ]]; then
  echo "OPENAI_API_KEY is not set in $ENV_FILE" >&2
  exit 1
fi

if [[ ! -x "$CODEX_BIN" ]]; then
  echo "Codex binary not found at $CODEX_BIN" >&2
  exit 1
fi

mkdir -p "$STATE_DIR" "$LOG_DIR" "$ISOLATED_CODEX_HOME"
chmod 700 "$ISOLATED_CODEX_HOME"
if [[ ! -s "$ISOLATED_CODEX_HOME/auth.json" || "$ENV_FILE" -nt "$ISOLATED_CODEX_HOME/auth.json" ]]; then
  printf '%s\n' "$OPENAI_API_KEY" | CODEX_HOME="$ISOLATED_CODEX_HOME" "$CODEX_BIN" login --with-api-key >/dev/null
  chmod 600 "$ISOLATED_CODEX_HOME/auth.json" 2>/dev/null || true
fi

exec 9>"$LOCK_FILE"
if ! flock -n 9; then
  echo "[autofix] another autofix instance is already running; skipping"
  exit 0
fi

NOW="$(date +%s)"
if [[ "$DRY_RUN" -eq 0 && "$FORCE" -eq 0 && -f "$COOLDOWN_FILE" ]]; then
  LAST_TS="$(cat "$COOLDOWN_FILE" 2>/dev/null || echo 0)"
  if [[ "$LAST_TS" =~ ^[0-9]+$ ]] && (( NOW - LAST_TS < AUTOFIX_COOLDOWN_SECONDS )); then
    echo "[autofix] within cooldown window (${AUTOFIX_COOLDOWN_SECONDS}s); skipping"
    exit 0
  fi
fi

STAMP="$(date -u +%Y%m%d-%H%M%S)"
LOG_FILE="$LOG_DIR/autofix-${STAMP}.log"
SUMMARY_FILE="$LOG_DIR/autofix-${STAMP}.summary.txt"

if [[ "$DRY_RUN" -eq 0 ]]; then
  printf '%s\n' "$NOW" > "$COOLDOWN_FILE"
  chmod 600 "$COOLDOWN_FILE"
fi

LATEST_BACKUP_LOG="$(ls -1t "$LOG_DIR"/backup-*.log 2>/dev/null | head -n 1 || true)"

PROMPT_FILE="$(mktemp)"
trap 'rm -f "$PROMPT_FILE"' EXIT

{
  if [[ "$DRY_RUN" -eq 1 ]]; then
    echo "这是一次只读自检（DRY-RUN）：请仅检查当前备份系统状态，不要修改任何文件、配置或重启服务，最后用简短中文汇报当前健康状况。"
  else
    cat <<'PROMPT_RULES'
VPS 上的 backup-manager 定时备份任务刚刚失败了。请你作为运维工程师直接排查并自动修复故障，然后验证修复结果。

严格遵守以下安全规则：
1. 允许的操作：
   - 排查日志、本地磁盘空间、OneDrive 容量、rclone 连通性与服务状态。
   - 修改 /root/backup-manager/backup.conf 前必须先备份为 backup.conf.pre-autofix-<时间戳> 并保持 600 权限。
   - 若因快照过大导致 CAPACITY_ERROR，可检查各项目目录大小，仅把明确的非核心文件（缓存、日志、安装包、临时目录、旧备份副本）加入对应项目的 exclude 规则。
   - 若因服务/容器挂掉或 hook 失败导致报错，可排查并恢复服务或修正配置。
   - 修复完成后，先运行 `/usr/local/bin/backupctl check`，确认通过后再运行**最多一次** `/usr/local/bin/backupctl run --automatic` 验证（禁止循环反复重跑）。
2. 严禁的操作：
   - 严禁删除任何源项目的业务数据、数据库文件（*.db / *.sqlite*）、配置文件或证书密钥。
   - 严禁删除带有 RUN_COMPLETE 标记的本地/云端历史成功快照（除非云端已有 >=2 份成功快照且只释放最旧 1 份，且优先通过排除大体积缓存解决）。
   - 严禁输出或泄露任何 API Key、密码或 token。
3. 最后用简洁中文总结：故障原因、执行了哪些修复操作、验证结果。
PROMPT_RULES
  fi

  echo ""
  echo "=== state/last-run.conf ==="
  cat "$STATE_DIR/last-run.conf" 2>/dev/null || echo "(missing)"
  echo ""
  echo "=== state/last-success.conf ==="
  cat "$STATE_DIR/last-success.conf" 2>/dev/null || echo "(missing)"
  echo ""
  echo "=== df -h / ==="
  df -h / 2>/dev/null || true
  echo ""
  echo "=== rclone about myonedrive: ==="
  rclone about myonedrive: 2>&1 || true
  echo ""
  echo "=== backup.conf ==="
  cat "$ROOT/backup.conf" 2>/dev/null || true
  echo ""
  echo "=== latest backup log ($LATEST_BACKUP_LOG) ==="
  if [[ -n "$LATEST_BACKUP_LOG" && -f "$LATEST_BACKUP_LOG" ]]; then
    tail -n 100 "$LATEST_BACKUP_LOG"
  else
    echo "(no backup log found)"
  fi
} > "$PROMPT_FILE"

SANDBOX_MODE="danger-full-access"
if [[ "$DRY_RUN" -eq 1 ]]; then
  SANDBOX_MODE="read-only"
fi

echo "[autofix] start=$STAMP model=$CODEX_MODEL effort=$CODEX_REASONING_EFFORT sandbox=$SANDBOX_MODE dry_run=$DRY_RUN" | tee -a "$LOG_FILE"

set +e
CODEX_HOME="$ISOLATED_CODEX_HOME" \
  timeout "$AUTOFIX_TIMEOUT_SECONDS" \
  "$CODEX_BIN" exec \
    --ignore-user-config \
    --ephemeral \
    --skip-git-repo-check \
    -C "$ROOT" \
    -m "$CODEX_MODEL" \
    -c "model_reasoning_effort=\"$CODEX_REASONING_EFFORT\"" \
    -s "$SANDBOX_MODE" \
    --color never \
    -o "$SUMMARY_FILE" \
    - < "$PROMPT_FILE" >> "$LOG_FILE" 2>&1
RC=$?
set -e

echo "[autofix] finished exit_code=$RC summary=$SUMMARY_FILE" | tee -a "$LOG_FILE"
if [[ -f "$SUMMARY_FILE" ]]; then
  echo "=== AUTOFIX SUMMARY ==="
  cat "$SUMMARY_FILE"
fi

# Prune autofix logs older than 30 days
find "$LOG_DIR" -maxdepth 1 -type f -name 'autofix-*' -mtime +30 -delete 2>/dev/null || true

exit "$RC"
