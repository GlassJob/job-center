#!/usr/bin/env bash
# 安装/更新到与发布包同级的 job-center 目录（二进制 + 配置同目录），并注册 systemd（需 root）。
# 用法：在发布包根目录执行  sudo bash deployments/systemd/install.sh
# 再次执行即为更新：覆盖二进制与 unit，保留已有 config.yaml；服务已在跑则自动 restart。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# 发布包在 /var/www/job-center-linux-... 时，默认装到同级 /var/www/job-center
APP_DIR="${APP_DIR:-$(cd "$ROOT/.." && pwd)/job-center}"
if [[ ! -d "$APP_DIR" ]]; then
  echo "job-center 目录不存在: $APP_DIR" >&2
  exit 1
fi
if [[ -z "${BIN_SRC:-}" ]]; then
  if [[ -f "$ROOT/bin/job-center" ]]; then
    BIN_SRC="$ROOT/bin/job-center"
  else
    BIN_SRC="$APP_DIR/bin/job-center"
  fi
fi
BIN_BACKUP_KEEP="${BIN_BACKUP_KEEP:-5}" # 保留最近 N 份旧二进制；0=不备份
CFG_SRC="${CFG_SRC:-}"
if [[ -z "$CFG_SRC" ]]; then
  if [[ -f "$ROOT/config.yaml" ]]; then
    CFG_SRC="$ROOT/config.yaml"
  else
    CFG_SRC="$ROOT/configs/config.example.yaml"
  fi
fi

same_path() {
  local a b
  a="$(readlink -f "$1" 2>/dev/null || realpath "$1" 2>/dev/null || echo "$1")"
  b="$(readlink -f "$2" 2>/dev/null || realpath "$2" 2>/dev/null || echo "$2")"
  [[ "$a" == "$b" ]]
}

backup_bin() {
  local src="$1"
  local bak_dir="$APP_DIR/bin/backup"
  local stamp bak
  [[ "$BIN_BACKUP_KEEP" -gt 0 ]] || return 0
  [[ -f "$src" ]] || return 0
  install -d -o job-center -g job-center -m 0750 "$bak_dir"
  stamp="$(date +%Y%m%d-%H%M%S)"
  bak="$bak_dir/job-center.$stamp"
  install -m 0755 -o job-center -g job-center "$src" "$bak"
  echo "backed up old binary: $bak"
  # 只保留最新 N 份
  # shellcheck disable=SC2012
  ls -1t "$bak_dir"/job-center.* 2>/dev/null | tail -n +"$((BIN_BACKUP_KEEP + 1))" | while read -r old; do
    rm -f "$old"
  done
}

# 若 config 中 bootstrap_client_secret 为空，调用 job-center gen-secret 写入（不进应用日志）。
ensure_bootstrap_secret() {
  local cfg="$1"
  local bin="$2"
  local line val secret tmp
  line="$(grep -E '^[[:space:]]*bootstrap_client_secret:' "$cfg" | head -n1 || true)"
  if [[ -z "$line" ]]; then
    echo "config missing bootstrap_client_secret key: $cfg" >&2
    return 1
  fi
  val="$(printf '%s\n' "$line" | sed -E 's/^[[:space:]]*bootstrap_client_secret:[[:space:]]*//; s/[[:space:]]+#.*$//; s/^["'\'']//; s/["'\'']$//; s/[[:space:]]*$//')"
  if [[ -n "$val" ]]; then
    echo "keep existing bootstrap_client_secret"
    return 0
  fi
  secret="$("$bin" gen-secret)"
  if [[ -z "$secret" ]]; then
    echo "gen-secret returned empty" >&2
    return 1
  fi
  tmp="$(mktemp)"
  awk -v s="$secret" '
    BEGIN { done = 0 }
    /^[[:space:]]*bootstrap_client_secret:/ && !done {
      match($0, /^[[:space:]]*/)
      indent = substr($0, RSTART, RLENGTH)
      print indent "bootstrap_client_secret: \"" s "\""
      done = 1
      next
    }
    { print }
  ' "$cfg" > "$tmp"
  cat "$tmp" > "$cfg"
  rm -f "$tmp"
  chown root:job-center "$cfg"
  chmod 0640 "$cfg"
  echo "wrote bootstrap_client_secret via gen-secret into $cfg"
}

# 若 DSN 已配置，创建 bootstrap client 并在终端打印 client_id + secret。
try_bootstrap_admin() {
  local cfg="$1"
  local bin="$2"
  local dsn_line dsn
  dsn_line="$(grep -E '^[[:space:]]*dsn:' "$cfg" | head -n1 || true)"
  dsn="$(printf '%s\n' "$dsn_line" | sed -E 's/^[[:space:]]*dsn:[[:space:]]*//; s/[[:space:]]+#.*$//; s/^["'\'']//; s/["'\'']$//; s/[[:space:]]*$//')"
  if [[ -z "$dsn" ]]; then
    echo "database.dsn empty — after editing config, run:"
    echo "  $bin bootstrap -config $cfg"
    echo "to create admin client and print client_id + secret"
    return 0
  fi
  echo "running: $bin bootstrap -config $cfg"
  if ! "$bin" bootstrap -config "$cfg"; then
    echo "bootstrap failed (check DSN / pepper); you can retry later:" >&2
    echo "  $bin bootstrap -config $cfg" >&2
    return 0
  fi
}

if [[ ! -f "$BIN_SRC" ]]; then
  echo "missing binary: $BIN_SRC" >&2
  exit 1
fi
if [[ ! -f "$CFG_SRC" ]]; then
  echo "missing config template: $CFG_SRC" >&2
  exit 1
fi

if [[ "$(id -u)" -ne 0 ]]; then
  echo "请用 root 执行: sudo bash deployments/systemd/install.sh" >&2
  exit 1
fi

id -u job-center &>/dev/null || useradd --system --home "$APP_DIR" --shell /usr/sbin/nologin job-center

install -d -o job-center -g job-center -m 0750 \
  "$APP_DIR/bin" "$APP_DIR/data" "$APP_DIR/logs" \
  "$APP_DIR/logs/app" "$APP_DIR/logs/error" "$APP_DIR/deployments/systemd"

WAS_ACTIVE=0
if systemctl is-active --quiet job-center.service 2>/dev/null; then
  WAS_ACTIVE=1
fi

BIN_DST="$APP_DIR/bin/job-center"
if same_path "$BIN_SRC" "$BIN_DST"; then
  chmod 0755 "$BIN_DST"
  echo "binary already in place: $BIN_DST (无法备份：源与目标相同，请从临时目录安装包更新)"
else
  # 运行中更新：先停再覆盖，避免部分平台无法替换正在执行的文件
  if [[ "$WAS_ACTIVE" -eq 1 ]]; then
    systemctl stop job-center.service
  fi
  if [[ -f "$BIN_DST" ]]; then
    backup_bin "$BIN_DST"
  fi
  install -m 0755 "$BIN_SRC" "$BIN_DST"
  echo "updated binary: $BIN_DST"
fi

CFG_DST="$APP_DIR/config.yaml"
if [[ -f "$CFG_DST" ]]; then
  echo "keep existing $CFG_DST"
elif same_path "$CFG_SRC" "$CFG_DST"; then
  chmod 0640 "$CFG_DST" || true
  chown root:job-center "$CFG_DST" || true
  echo "config already in place: $CFG_DST"
else
  install -m 0640 -o root -g job-center "$CFG_SRC" "$CFG_DST"
  echo "wrote $CFG_DST — edit DSN / credential_pepper before start"
fi
ensure_bootstrap_secret "$CFG_DST" "$BIN_DST"
try_bootstrap_admin "$CFG_DST" "$BIN_DST"

# 同步 unit / install 脚本到 APP_DIR，便于下次原地更新
UNIT_SRC="$ROOT/deployments/systemd/job-center.service"
INSTALL_SRC="$ROOT/deployments/systemd/install.sh"
if [[ ! -f "$UNIT_SRC" ]]; then
  echo "missing unit: $UNIT_SRC" >&2
  exit 1
fi
# unit 模板里的 /var/www/job-center 换成实际 APP_DIR
UNIT_DST="$APP_DIR/deployments/systemd/job-center.service"
unit_body="$(tr -d '\r' < "$UNIT_SRC")"
unit_body="${unit_body//\/var\/www\/job-center/$APP_DIR}"
printf '%s\n' "$unit_body" > "$UNIT_DST"
chmod 0644 "$UNIT_DST"
if [[ -f "$INSTALL_SRC" ]] && ! same_path "$INSTALL_SRC" "$APP_DIR/deployments/systemd/install.sh"; then
  # 保持 LF
  tr -d '\r' < "$INSTALL_SRC" > "$APP_DIR/deployments/systemd/install.sh"
  chmod 0755 "$APP_DIR/deployments/systemd/install.sh"
fi

chown -R job-center:job-center "$APP_DIR/bin" "$APP_DIR/data" "$APP_DIR/logs"
chown root:job-center "$CFG_DST"
chmod 0640 "$CFG_DST"

install -m 0644 "$UNIT_DST" /etc/systemd/system/job-center.service
systemctl daemon-reload
systemctl enable job-center.service

if [[ "$WAS_ACTIVE" -eq 1 ]]; then
  systemctl restart job-center.service
  echo "updated under $APP_DIR and restarted job-center"
elif systemctl is-enabled --quiet job-center.service 2>/dev/null; then
  echo "installed/updated under $APP_DIR"
  echo "next: systemctl start job-center   # 若尚未启动"
else
  echo "installed under $APP_DIR"
  echo "next: edit $CFG_DST && systemctl start job-center"
fi
