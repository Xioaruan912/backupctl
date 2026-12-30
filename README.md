# Backup Manager

Go 备份引擎与中文 Web 管理界面：项目配置、排除和保护规则、本地快照、OneDrive 同步、恢复、日志及每日定时任务。前端打包进 Go 可执行文件，运行时无需 Node.js。

原来的 `backup.conf`、快照目录和 Hook 配置继续使用。保存配置会保留未修改的注释与高级参数，原文件写入 `backup.conf.bak`。历史 Bash 程序保存在 `backup.sh.pre-web-gui`，可用于回退。

## 当前服务器访问

公网入口：[https://backup.example.com](https://backup.example.com)。Nginx 在 443 提供 HTTPS，转发到仅监听 `127.0.0.1:8787` 的 Go 服务。HTTP 自动跳转 HTTPS；Certbot 负责证书续期。界面要求口令登录，现有 rclone 配置与 `myonedrive` 连接继续使用。

Web 服务由 `backup-manager-web.service` 常驻并开机启动；原有 `backup-manager.timer` 独立负责备份。停止或重启 Web 服务不会删除已保存配置。

```bash
systemctl status backup-manager-web.service
systemctl restart backup-manager-web.service
```

## 本机启动

从当前目录运行：

```bash
bash scripts/build.sh
./backup.sh -web
```

构建需要 Go 1.24 或更新版本、Node.js 24 和 npm。运行备份需要 `tar`、`gzip`；同步 OneDrive 需要 `rclone`。Go 界面内提供 rclone 检查、安装、OneDrive 配置及上传验证流程；Hook 使用 Bash 执行。

默认打开 [http://127.0.0.1:8787](http://127.0.0.1:8787)。也可以直接运行：

```bash
bin/backupctl web
bin/backupctl run
bin/backupctl check
```

“快速配置”按备份内容、保存位置、保留时间三步切换；通过“项目”添加或编辑项目。配置保存后命令行立即使用。已有配置不会在构建、安装或启动界面时被覆盖；首次启动空目录时生成无项目的配置，随后在界面添加项目。

在“备份项目”打开“编辑配置”，底部可“删除配置”，确认项目名称后保存。删除只移除这个项目的配置，来源文件与历史备份保留；重新添加对应项目配置后才能直接恢复到来源位置。

左侧“备份树”显示项目与最近备份时间。“快照仓库”按日期、运行时间和项目浏览，右侧显示备份来源和真实归档目录；点击文件夹可逐级查看文件列表。这里浏览的是备份时的文件副本。

“运行日志”和任务结果先展示结果及项目摘要，点击项目展开中文步骤；错误和告警默认展开，原始输出可展开或导出。命令行也显示本次项目、目的地和执行阶段；`backupctl logs --raw` 与 `backupctl config show --raw` 可查看原始内容。

服务器没有桌面时，在自己的电脑建立 SSH 转发：

```bash
ssh -N -L 8787:127.0.0.1:8787 user@server
```

再访问本机浏览器地址。需要通过非本机地址提供服务时，设置 `BACKUP_WEB_TOKEN` 并使用 `web --listen 0.0.0.0:8787`。

## 一条命令安装

在当前源码目录执行：

```bash
bash install.sh
```

这会构建并安装到 `/usr/local`，安装后的 `backupctl` 继续读取当前源码目录的配置。安装程序不会运行备份、修改配置或启用 systemd。没有系统目录写入权限时可以指定个人目录；也可安装自己提供的预编译文件：

```bash
bash install.sh --prefix "$HOME/.local" --root "$HOME/.local/share/backup-manager"
bash install.sh --prefix /usr/local --root /root/backup-manager --binary ./bin/backupctl
```

## Docker Compose

已有 Docker 和 Compose 插件时，一条命令完成首次部署：

```bash
bash install.sh --docker
```

安装器创建默认 `sources/` 目录，在首次没有访问密码时生成随机密码并保存到权限为 600 的 `.env`，然后运行 `docker compose up --build -d`。已有 `.env` 或环境变量中的密码会保留；已有配置、备份卷和源数据不会被清空。登录前在本机查看 `.env` 中的 `BACKUP_WEB_TOKEN`。自定义密码也可通过该环境变量传入。

访问 [http://127.0.0.1:8787](http://127.0.0.1:8787)，输入访问密码。将需要备份的文件放到 `sources/`，或直接指定已有宿主机目录再部署：

```bash
BACKUP_SOURCE_DIR=/srv/my-data bash install.sh --docker
```

界面内项目来源填写 `/source` 或其具体子目录，例如 `/source/photos`。配置、备份和 rclone 授权分别保存在 Docker 卷中，镜像不会读取当前目录的生产 `backup.conf`。容器运行期间使用 Go 内置每日调度；停止容器会停止调度。需要手动管理时也可直接使用 `docker compose up --build -d`。

默认只向宿主机本地开放 8787 端口，源目录只读挂载。需要保留既有绝对来源路径、配置 OneDrive 无界面授权、容器恢复写入或设置 systemd，见 [部署说明](docs/deployment.md)。

## 常用操作

```bash
backupctl init
backupctl check
backupctl config rollback
backupctl schedule set 03:30
backupctl schedule status
backupctl schedule remove
```

本机 `schedule set` 写入并启用 `backup-manager.service` 与 `backup-manager.timer`，需要系统权限。明确执行此命令才会启用系统定时任务。Hook 按配置执行外部命令，保留原有命令的含义；运行位置与权限应与被管理服务一致。

构建与验证：

```bash
bash scripts/build.sh
go test ./...
```
