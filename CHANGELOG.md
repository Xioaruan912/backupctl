# 更新日志

本项目所有值得记录的改动都会写在这里。

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，
版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [未发布]

### 界面调整

- 总览聚焦最近结果和三个管理入口，移除重复统计、图表、项目列表与日志流。
- 快速配置改为内容、位置、保留时间三步切换，保存后保留当前步骤。
- 日志按项目折叠展示过程，错误默认展开；云盘页集中展示当前连接，新增账号按需打开。
- 项目详情突出备份、编辑与删除入口，排除和保护规则默认折叠。
- 页面切换使用平移和淡入，修复模糊动画导致的手机横向溢出。

- 新增项目配置删除与名称确认，保留来源文件和历史快照。
- 左侧显示项目备份树；快照仓库和详情按日期、运行时间、项目浏览真实归档目录。
- 日志和任务结果改为中文步骤与结果摘要，原始日志按需展开或导出，兼容历史 Bash 日志。
- 命令行显示项目、备份目的地、执行阶段与结果，支持原始日志输出。
- 修复编辑弹窗滚动和底部按钮布局，快照、任务详情使用宽屏布局。
- 放大中文正文、导航、表单和日志字体，精简侧栏与装饰性小标签。
- 快速配置改为三个清晰的设置区，保留现有配置与保存行为。
- 快照主视觉加入分层展开、鼠标视差、轨道流光和离屏暂停；尊重系统的减少动态效果设置。
- 页面切换回到顶部，主题切换使用柔和的揭示动画；移动页面保持无横向滚动。

## [3.0.0] - 2026-10-12

### 新增

- Go 备份与恢复核心，兼容现有 INI 配置和 v2 快照清单。
- `./backup.sh -web` 简化配置和日志界面；原子保存与版本冲突检测。
- rclone 检测、官方安装、OneDrive 配置引导及上传回传验证。
- 内嵌前端资源的独立 Go 可执行文件，运行时无需 Node.js。
- Docker Compose、容器内定时器与本地一键构建安装脚本。

### 变更

- `backup.sh` 改为 Go 启动入口；原 Bash 版本保存在 `backup.sh.pre-web-gui`。
- 前端以简单配置为默认入口，高级规则按需展开。

## [2.1.1] - 2026-09-16

### 修复

- 交互菜单执行操作后输出被立即清屏：现在每个操作后显示「按回车返回菜单...」，
  等用户确认后再清屏重绘，`status` / `check` / `logs` / `run` 等结果都能看清。
- 无效选择不再瞬间被清屏。
- `backupctl run --project <id>` 参数解析错误（把项目 ID 当成未知参数）。
- 单项目备份不再更新 `last-success`、不执行历史清理、远端标记为 `RUN_PARTIAL`
  而不是 `RUN_COMPLETE`（状态显示为 `PROJECT_ONLY`）。
- 清理达到「最少保留数量」时不再误报为警告/退出码 10。
- `status` / `check` 按进程存活判断锁状态，不再把陈旧锁信息显示为「有任务运行中」。

## [2.1.0] - 2026-09-16

### 新增

- 全局字段 `cleanup_legacy`（默认 `false`）：开启后，过期的旧版扁平日期目录
  （legacy 备份）会像普通快照一样按保留策略清理，并可用于上传前的容量预清理。
  清理时始终保留至少 1 个快照。
- `backupctl remote purge --legacy <YYYY-MM-DD>` 与 `--legacy-expired`，用于手动
  清理旧扁平备份；`--yes` 支持非交互。
- `ui_reset()`：交互菜单与表单在 TTY 下清屏重绘（`BM_NO_CLEAR=1` 可关闭）。
- `project list` 增加「名称」列，便于确认修改。
- `AGENTS.md`，面向 AI 二次开发的说明文档。

### 变更

- `project edit` / `project add` 改为清屏表单，输入后重绘当前值，不再堆叠滚动
  输出。
- 远端清理预览会区分 legacy 目录的「将清理 / 保留」状态。

### 修复

- 旧扁平备份此前只能永久保留，无法通过 CLI 清理。

## [2.0.0] - 2026-09-16

完整重构。原先那个 `while true` 无限重试的脚本，被一个以安全为先、可无人
值守的备份管理器取代。

### 新增

- 单文件 Bash 核心（`backup.sh`），不依赖 Python / jq / 数据库。
- 安全 INI 配置解析器（绝不 `source`）、严格的字段与类型校验、`root:600`
  权限强制、原子写入与 `config rollback`。
- 项目模型，支持 `dir` 与 `file` 两种类型，以及 `exclude` / `protect`
  相对路径列表。
- 备份引擎：`RUN_ID` 目录、`.partial` → `tar` → 完整性校验 → SHA256 →
  原子重命名，带退避的有限重试。
- 钩子生命周期（`backup_pre` / `backup_post` / `restore_pre` /
  `restore_post`），带 `timeout`，并用 trap 保证 POST 在成功、失败、
  `SIGINT`、`SIGTERM` 下都会执行。
- 每次运行的 `manifest.conf`、`manifest.sha256` 与 `summary.txt`。
- 启发式容量管理：目录打分、文件类型抽样、硬保护（数据库、密钥、`.env`、
  用户 `protect`）以及容量感知的自动排除（五个必要条件）。
- OneDrive + rclone 集成：`rclone about` 容量解析、上传、`rclone check`
  校验，以及 `RUN_COMPLETE` / `RUN_PARTIAL` 标记。
- 安全保留策略，保证最少成功快照数量；失败运行绝不删除历史；legacy 备份受
  保护。
- 本地与 OneDrive 恢复，带 SHA256 校验、`before-restore` 重命名、失败回滚
  和恢复历史。
- systemd timer 管理（安装 / 修改 / 查看 / 执行 / 删除），带
  `Persistent=true`。
- 中文交互 CLI，以及完整的非交互命令集和稳定的退出码。
- `flock` 单实例锁。
- 对管理器自身的元数据备份。
- 带 fake rclone 和 `BACKUPCTL_TEST_MODE=1` 的测试套件。
- 文档、CI 工作流与打包文件。

### 安全

- 配置只作为惰性数据解析；没有 `eval`、命令替换或 shell 展开。
- `umask 077`，受保护的递归删除（`safe_remove_tree`）。
- `tar --one-file-system` 与 `du -x`，避免跨越文件系统。
- 默认拒绝符号链接来源。

[未发布]: https://github.com/Xioaruan912/backupctl/compare/v2.1.1...HEAD
[2.1.1]: https://github.com/Xioaruan912/backupctl/releases/tag/v2.1.1
[2.1.0]: https://github.com/Xioaruan912/backupctl/releases/tag/v2.1.0
[2.0.0]: https://github.com/Xioaruan912/backupctl/releases/tag/v2.0.0
