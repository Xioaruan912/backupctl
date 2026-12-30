# 部署说明

## 构建和运行

`bash scripts/build.sh` 先执行 `npm ci` 与前端构建，再将产物复制到 Go 嵌入目录，输出 `bin/backupctl`。可以用 `bash scripts/build.sh /absolute/path/backupctl` 指定输出。源码构建使用 Node.js 与 Go；编译后的运行环境需要 `tar`、`gzip`、可选 Hook 所需的 Bash，以及同步用的 rclone。

安装脚本只接受本地源码或通过 `--binary` 明确指定的文件。它不下载未知托管地址，不修改 `backup.conf`，不启动备份，不自动设置或迁移现有 systemd 任务。安装时通过同目录临时文件替换可执行文件，已有进程可以继续使用原文件。

`bash install.sh --docker` 是 Docker 的首次部署入口。安装器要求 Docker 与 Compose 插件，默认创建 `sources/`；若没有访问密码且 `.env` 不存在，会生成 256 位随机密码并以 600 权限保存 `.env`。已有 `.env` 不会被替换或作为 Shell 执行，非空环境变量密码会优先使用。若已有 `.env` 未设置密码，需要在该文件中填写 `BACKUP_WEB_TOKEN`，或通过环境变量传入；安装器会保留原文件。允许使用自己选择的非空密码，不强制密码长度。随后执行 Compose 构建与启动，打印仅宿主机本地可访问的地址。该模式不运行本机源码构建、不安装本机可执行文件，也不重建或删除现有数据卷。

`BACKUP_MANAGER_ROOT` 指定配置根目录。直接运行二进制时默认兼容 `/root/backup-manager`；源码目录的 `backup.sh` 和安装后的 `backupctl` 启动器设置相应根目录。根目录保存 `backup.conf`、`backup.conf.bak`、`state/`、`cache/`、`logs/` 和 `restore-history/`；快照存储位置由 `backup_dir` 单独配置。

## 配置安全和旧版本回退

INI 配置按普通文本解析，读取配置不会执行 Shell 表达式。显式填写的备份或恢复 Hook 由引擎在对应操作阶段执行。GUI 修改保留原有注释、未修改参数、排除/保护重复项和 Hook；写入采用 0600 权限与原子替换，并通过同一备份锁和版本摘要防止覆盖其他操作。

兼容位置的备份锁为 `/run/lock/backup-manager.lock`，其他配置根目录使用其 `state/run.lock`。`BACKUP_MANAGER_LOCK_FILE` 可以指定明确的共享锁位置。同一份配置的所有执行方式应使用相同的根目录及锁设置。

保留的 `backup.sh.pre-web-gui` 可以显式运行原 Bash 引擎：

```bash
bash /root/backup-manager/backup.sh.pre-web-gui check
bash /root/backup-manager/backup.sh.pre-web-gui run
```

回退前关闭 Go 界面，并确保只有一个调度入口执行备份。使用 `backupctl config rollback` 只回滚最近的配置备份；该操作不会替换程序或恢复数据快照。

## Docker 的目录映射

默认 Compose 使用三个持久化卷：

| 容器路径 | 内容 |
| --- | --- |
| `/data/config` | 配置、状态、日志及内部定时任务 |
| `/data/backups` | 本地备份快照 |
| `/data/rclone` | `rclone.conf` 与 OAuth 授权 |
| `/source` | 通过 `BACKUP_SOURCE_DIR` 指定的宿主机源目录，只读 |

源路径按容器内部的路径填写。若原配置是 `source=/srv/service/data`，可以通过自己的 Compose 覆盖文件保留同名映射：

```yaml
services:
  backup-manager:
    volumes:
      - /srv/service/data:/srv/service/data:ro
```

用 `docker compose -f compose.yaml -f compose.local.yaml up --build -d` 启动。只挂载具体需要备份的目录；默认不挂载宿主机根目录，也不挂载 Docker Socket。宿主机服务的 `systemctl`、`docker stop` 等 Hook 无法直接控制宿主机服务，需要根据自身部署明确设计 Hook 与权限。

只读挂载适合备份。若要从界面恢复到该目录，需要明确将对应来源挂载改为可写并确认恢复内容；否则可以使用本机 CLI 恢复。不要把整个宿主机目录树设为可写来绕过权限。

修改端口可设置 `BACKUP_WEB_PORT`；修改时区可设置 `TZ`，例如 `Asia/Shanghai`。`docker compose down` 保留数据卷，`docker compose down -v` 会删除卷中的配置、授权和备份。镜像构建通过 `.dockerignore` 排除生产配置、日志、快照、缓存、Node 依赖和本地 `.env`。

## OneDrive 和无桌面授权

Web 界面里的 OneDrive 向导检查 rclone、提供安装与授权流程，并在完成前进行上传验证。宿主机已有 rclone 时也可设置 `RCLONE_CONFIG` 使用明确的配置文件；容器固定使用 `/data/rclone/rclone.conf`，授权随 Docker 卷保留。

rclone 的浏览器 OAuth 回调默认监听其运行环境的 `127.0.0.1:53682`。容器的这个地址属于容器，简单发布宿主机端口并不能连到容器的回环监听。容器或远程服务器可使用向导提供的无界面 Token 流程：在有浏览器的本机执行向导给出的 `rclone authorize onedrive` 命令，完成微软登录，将输出的授权 Token 粘贴回向导。保持授权参数与界面提示一致，Token 属于敏感信息，应仅粘贴到自己的管理界面。

容器也可在终端中使用 rclone 自带的配置流程：

```bash
docker compose exec backup-manager rclone config --config /data/rclone/rclone.conf
```

创建远端名后，备份设置中的远端位置使用 `远端名:backup`。向导的上传验证只验证所选测试路径，不代替实际项目备份与恢复检查。

## 每日调度

本机显式运行 `backupctl schedule set 03:30` 会原子写入 systemd 服务与定时器，服务调用当前 Go 可执行文件，包含明确的配置根目录，随后执行 `daemon-reload`、启用及重启 timer。`schedule status` 查看时间，`schedule remove` 停用并删除单元。操作需要能写入 `/etc/systemd/system` 及管理系统服务的权限。

容器设置 `BACKUP_MANAGER_SCHEDULE_BACKEND=internal`。定时设置保存在 `/data/config/state/schedule.json`，由 Web 服务内的 Go 调度器执行，不依赖 systemd。保持容器和 Web 服务运行才能触发任务。日期和每日时间按 `TZ` 解释，容器默认 UTC；内部调度器在容器停止期间不会执行任务。

## 管理界面访问

本机默认监听 `127.0.0.1:8787`；Compose 将容器的 8787 端口发布到宿主机 `127.0.0.1`。Compose 要求明确设置 `BACKUP_WEB_TOKEN`；请使用随机长令牌。远程管理优先通过 SSH 转发，浏览器访问本机的 8787。

需要自行开放公网时，应配置 HTTPS 入口，并继续使用访问令牌。备份源路径、日志、OAuth Token 与恢复操作均属于管理功能，访问权限应限于管理员。


## 本服务器的 HTTPS 入口

域名 `backup.example.com` 使用现有 Nginx 与 Certbot。站点配置是 `/etc/nginx/sites-available/backup.example.com`，证书在 `/etc/letsencrypt/live/backup.example.com/`；续期成功后通过 `/etc/letsencrypt/renewal-hooks/deploy/backup-manager-nginx.sh` 检查并重新加载 Nginx。

`backup-manager-web.service` 以 `BACKUP_WEB_PUBLIC_HOST=backup.example.com` 启动 Go 服务，仅监听 `127.0.0.1:8787`。反向代理保留 Host，并传递 `X-Forwarded-Proto=https`；Go 仅信任回环连接提供的该头，将登录 Cookie 标记为 Secure。公网不需要开放 8787。

本机访问口令通过 `backupctl web-password` 的标准输入设置，保存为加盐派生值，位于 `state/web-password.json`，权限 0600。需要更换口令时通过标准输入向 `backupctl web-password` 传入新口令，随后重启 Web 服务。命令行备份仍使用同一份 `backup.conf`；原有备份服务及 timer 独立运行。


本次部署验收：HTTPS 首页 200、HTTP 301 跳转、未登录管理接口 401；实际口令登录 200，并验证 Secure/HttpOnly/SameSite Cookie。浏览器读取 7 个项目及现有 myonedrive，桌面与 390px 手机布局、日志搜索与 ERROR 筛选正常。原 backup.conf 校验摘要保持一致。Go 全套测试、vet、React 生产构建和最终 Docker 镜像构建通过。上一轮自动备份中的内部绝对符号链接兼容问题已修复，历史 PARTIAL 状态保留，未手动触发生产备份。
