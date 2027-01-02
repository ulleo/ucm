# 工作库和后台任务

[开发速查](../development.md) · [备份与日志](../operations.md#备份与日志) · [定位扫描或打包耗时](../development.md#定位扫描或打包耗时)

[设置与启动](#设置与启动) · [备份与恢复](#备份与恢复) · [工作库读写边界](#工作库读写边界) · [服务与后台任务](#服务与后台任务) · [扫描检查与进度估算](#扫描检查与进度估算)

## 设置与启动

[设置页](../../frontend/src/Settings.vue)保留一个铺满视口的模态框，左侧纵向分页，保持主窗口列表、详情和编辑状态。打开时焦点落在无边框的「设置」标题，按 Tab 后当前分类显示焦点框。工作库与打包、网络与代理共享草稿，仅打开网络页才调用 `NetworkSettings`，未修改的凭据不回传。返回编辑时定位有更改的分页。切库页返回恢复原草稿。打开设置时若有任务，先显示远程阅读，任务结束后再读取工作库设置，保持当前页。[远程阅读和 Viewer](../../frontend/src/RemoteSettings.vue)共用状态轮询，切换时清空上一页的操作提示，操作独立生效。见[设置测试](../../frontend/src/Settings.test.ts)、[远程设置测试](../../frontend/src/RemoteSettings.test.ts)。用合成数据在 820 × 520 和 1120 × 760 检查导航、键盘切页、滚动、保存、放弃更改与重试。

**同机升级**　[桌面入口](../../main.go)取得单实例锁后，先调用 [PrepareDesktop](../../internal/library/migrate_desktop.go)，再初始化 Viewer。从旧版 EHV Organizer 配置找到原库，先检查路径、历史来源保护和 SQLite 文件，再在同级临时目录备份并还原。仅在副本中写入配置，按 GID 核对原件与 CBZ 对应关系。[Viewer 迁移](../../internal/library/migrate_viewer.go)只接回物理路径与文件身份完全匹配的绑定。全部通过后整体改名为 ucm，已有新版配置优先。迁移失败时禁止回退到空库。用 `go test -race ./internal/library -run "Migrat|WorkspaceSettings|WorkspaceBackup"` 检查隔离副本和故障恢复。

**设置归属**　工作库的 `config` 表使用 [`desktop.workspace_settings`](../../internal/library/workspace_settings.go) 保存目标书库、EhViewer 下载目录和导出库、翻译同步路径、WebP 开关和请求间隔。手动离开最近两份导出库时，内部字段 `ehviewer_from_rollback` 记下离开前是否使用回退版本，供[下次同步保留历史](library.md#手机增量同步)使用。已入库 CBZ 归属仍由 `desktop.archive_root` 独立记录。桌面配置只保留当前库位置、本机凭据、历史来源保护、手机同步授权变更标识 `sync_generation`、本机自建导出库的归属记录 `managed_ehviewer_exports` 和 WebP 转换备份位置。切库或手动更换来源会撤销授权。每批经确认的整份 DB 自动切换用工作库事务回执延续本批授权。旧工作库仍依赖 YAML 时，只读切换保留旧设置。历史本地来源单独存入 `protected_local_roots`，随备份保留，防止同一路径在另一工作库中作为下载根时失去保护。旧配置与旧备份仍有独立的非画廊子目录记录时，保留其本地来源角色，不能仅凭它位于下载根下一层就忽略。旧格式完全没有双重角色证据时无法还原该角色。普通重开只读配置，恢复旧版备份时在新副本中写入核对过的路径。

**启动界面**　[启动偏好](../../frontend/src/desktopMode.ts)随选择写入本机 `localStorage`，独立于工作库和网络草稿。[桌面主窗口](../../frontend/src/Desktop.vue)区分固定的启动界面、上一次界面和上一次书架来源。默认跟随上一次界面。固定书架时优先恢复上次来源，远程断线保留重试入口。没有本地配置和配对时保留首次引导。见[启动与切换测试](../../frontend/src/Desktop.test.ts)。

**首次启动**　[Resume](../../internal/library/settings.go)只在前台首次进入整理或本地书架且没有已保存的数据库时尝试创建设置目录下的 `workspace.db`。沿用路径检查、排他建库和激活流程。手动切库、已有库离线、损坏设置或占用的文件和日志不能触发替代建库。[桌面主窗口](../../frontend/src/Desktop.vue)在用户选择远程书架时推迟挂载整理页，不调用本机 `Resume`。后台登录只恢复已有库。原库重新联机后，重试会重新检查配置，若上次迁移失败则先重试迁移。未指定目标的空库分别显示[工作库备份与 CBZ 的恢复入口](../../frontend/src/MangaList.vue)。见[空库引导](../../frontend/src/TargetScan.test.ts)、[启动冲突测试](../../internal/library/setup_test.go)与[主窗口测试](../../frontend/src/Resume.test.ts)。

## 备份与恢复

[备份页](../../frontend/src/BackupSettings.vue)通过 [Wails 绑定](../../frontend/src/settings.ts)调用[备份服务](../../internal/library/backup.go)。导出持有工作库写锁，读取无待合并日志的 SQLite 文件和已保存设置。[归档](../../internal/library/backup_archive.go)为两个不压缩的 ZIP 条目 `workspace.db` 和 `settings.json`。版本 1 清单上限 32 MiB。旧版缺少 `protected_local_roots` 时，重新序列化保留字段缺省状态，确保原始设置与备份一致。新备份即使没有历史本地来源也显式保存空数组。见[旧版清单恢复测试](../../internal/library/eh_backup_test.go)。预览使用只读 SQLite VFS，校验格式、摘要、数据库完整性和外键。切换设置分页保留预览和路径，清除密码和确认。恢复时核对指纹、双方历史来源、目录身份及写入位置。避开当前书库、备份记录的书库和带标记的 WebP 备份目录。排他创建副本，按 GID 比较源路径和入库路径。默认直接打开新副本。上次工作库未打开且无法读取库内设置时，仍可恢复到本机设置目录。

**[覆盖当前工作库](../../internal/library/overwrite.go)**　预览另返回当前可写库的数量、指纹和自动备份目录。覆盖要求传回两份指纹且数据库路径为空。写锁内在当前库同目录创建临时副本。两种恢复方式都在副本事务内完成目标书库变更核验，再按 GID 检查来源和 CBZ 路径。覆盖前导出并核验旧库，桌面配置只写最终位置。用原设置目录句柄保存或回退配置，再次核对原库可写性、内容、自动备份、文件及目录身份后同目录重命名替换。创建自动备份前再次检查原设置目录身份和两边的来源别名。替换失败时通过原目录句柄回退配置，若设置文件或目录本身被外部替换，则停止写入并报错。成功后刷新工作库会话。见[原位覆盖与失败保护](../../internal/library/overwrite_test.go)和[发布前的备份、目录变更](../../internal/library/overwrite_guard_test.go)。

**与手机接收交叉**　预览和执行覆盖都会检查[在途接收](../../internal/remote/eh_backup_test.go)。正在接收、尚有 DB 或逐本回执未核对时，保留对应工作库的物理文件身份，仍可恢复为副本。重启后按进度重新建立保护，核对结果和清理进度落盘后释放。恢复副本或覆盖时保留本机的导出库副本归属和共享标记，用恢复副本自身的文件身份核对所选的导出库。备份不能赋予删除权限。见[恢复后跨库清理测试](../../internal/library/eh_backup_history_test.go)。

**[可选 Cookie](../../internal/library/backup_cookie.go)**　普通导出与自动备份不携带 Cookie。仅 `ExportBackupWithCookie` 使用已保存的 Cookie 和独立密码。可选字段 `encrypted_cookie` 的第 1 版用随机盐、Argon2id 和随机 nonce 的 AES-256-GCM 加密，并绑定数据库摘要和原始可迁移设置。导出后试解核对。预览只返回是否含 Cookie。仅 `RestoreBackupWithCookie` 在写入前解密校验，成功时替换本机 Cookie 并移除旧文件引用。旧版与跳过解密的路径仍能读库。代理、设备授权和密码不进入备份。

用 `go test -race ./internal/library -run 'WorkspaceBackup|BackupArchive|BackupCookie|DesktopInitialWorkspace|DesktopMissingSavedWorkspace|ImportTranslations|TagSync'` 和[备份界面测试](../../frontend/src/BackupSettings.test.ts)验证。独立测试见[归档](../../internal/library/backup_archive_test.go)、[凭据迁移](../../internal/library/backup_cookie_test.go)和[跨库恢复](../../internal/library/backup_test.go)。

## 工作库读写边界

**工作库与书库**　SQLite 工作库以 `manga.gid` 关联来源、标签、系列和入库记录。目标书库存放 CBZ。[`archiveRoot`](../../internal/library/archive_root.go) 优先取单本登记的书库根目录，再回退到工作库的初始书库。解析 `packed_path` 时要使用所属书库。

[新建工作库](../../internal/library/schema.go)和[升级导入副本](../../internal/library/upgrade.go)时为 `tags(manga_gid)` 建立非唯一索引，避免扫描导入、详情和生成 ComicInfo 时按作品反复遍历所有标签。导入时参考 SQLite 查询计划复用可用索引，遇到同名对象就为新索引加序号。保留已有重复关联，读取仍按标签关联 ID 排序。直接打开或重开工作库不改表结构。验证见[新建与副本升级](../../internal/library/setup_test.go)。

| 操作 | 读写边界 |
| --- | --- |
| [只读打开](../../internal/library/library.go) | `Open` 只浏览整理库，不升级或替换已保存的工作库设置。拒绝存在未合并日志的数据库。Viewer 与日志共用一次来源扫描，只读浏览时确认缺少 `source_path` 列才跳过逐册来源，仍检查 `config` 的本地来源，见[只读精简库测试](../../internal/library/viewer_test.go) |
| [从旧库导入](../../internal/library/import.go) | 先制作并核验备份，再从备份恢复到新文件。只在副本上[升级](../../internal/library/upgrade.go)，按 GID 核对升级前后的 `source_path` 与 `packed_path` |
| [在当前工作库保存新书库目录](../../internal/library/archive_root.go) | `saveLibrarySwitch` 不打开新目录的 CBZ。登记在其他书库的已入库作品转为待重打，旧归属和路径保留。用户之后可扫描目标书库，或逐本打包重新登记 |
| [打开或导入另一工作库](../../internal/library/setup.go) | 工作库或目标路径变化、存在已入库记录且书库可访问时，`activate` 可调用 `verifyLibrarySwitch` 核验异库登记。单独导入没有旧配置的数据库时保留原状态 |

写入、回滚和清理都要保护[当前与历史来源](../../internal/library/sources.go)，包括 EhViewer 下载源和本地来源。通过[路径检查](../../internal/safepath/)解析物理路径和别名，防止目标与来源相同或互相包含。唯一例外是[手机增量同步](library.md#手机增量同步)按电脑确认范围向当前 EhViewer 下载目录追加整本新目录。所有暂存和清理都在漫画来源之外。同步创建的导出库路径与用户外部文件分开，旧副本只在核实归属且没有保留或共享要求后才可移除。测试仅用隔离的合成数据。

## 服务与后台任务

**服务调用**　[桌面入口](../../main.go) 注册 `library.Service`、`library.Dialogs`、`main.Reader`、`main.DesktopShelf` 和 `remote.Service`，名称与 [Wails 绑定](../../frontend/src/bridge.ts) 一致。前端从[作品操作](../../frontend/src/library.ts)、[后台任务](../../frontend/src/taskApi.ts)、[阅读窗口](../../frontend/src/reader.ts)和[远程阅读](../../frontend/src/remote.ts)调用对应方法。

**从任务结果打开详情**　[任务消息](../../frontend/src/TaskMessage.vue)在纯文本中识别行首、扫描分项、WebP 作品名后和本地登记提示中的完整 GID，保留原文及换行。[任务栏](../../frontend/src/TaskBar.vue)和[本地预览](../../frontend/src/LocalPreviewDialog.vue)通过主窗口调用 [LibraryBrowser.showDetail](../../frontend/src/LibraryBrowser.vue)，无需先查询列表。打开详情时隐藏本地预览并保留选择。见[任务结果测试](../../frontend/src/tasks.test.ts)及[预览返回测试](../../frontend/src/LocalSources.test.ts)。

**事务与进度**　[前台写入](../../internal/library/write.go)与[后台任务](../../internal/library/tasks.go)共用写锁。任务期间其他写入和切库请求会被拒绝，浏览通过 `readSnapshot` 读取已提交数据。扫描整批提交，批量整理、网络刷新和打包逐本提交。前端[接收任务事件](../../frontend/src/tasks.ts)，按任务编号和序号过滤过期消息，静默 5 秒后补查快照。正常退出等待写入完成，重开可恢复最近一次未读结果。手机同步异常退出时，只有已验证归属的[接收事务日志](library.md#手机增量同步)可由 SQLite 恢复。

**警告和错误**　[待处理的作品错误](library.md#状态和分组)保存在工作库，重试成功后逐项移除。[前端任务状态](../../frontend/src/tasks.ts)在内存中按后台任务类型或单本 GID 保留警告和错误。组内按类别和原文去重，后续成功不清除，切库或退出时清空。[会话问题列表](../../frontend/src/TaskIssues.vue)单独渲染，更新进度时无需遍历旧消息。保留这些消息不影响 `taskSeen` 和未读结果恢复。[任务栏](../../frontend/src/TaskBar.vue)的操作按钮只对应当前任务。「关闭提示」只收起当前结果，「清除警告和错误」清空所有后台任务的警告和错误。[单本打包](../../frontend/src/PackButton.vue)与[移除当前 CBZ](../../frontend/src/RemoveArchive.vue)共用详情提示区，点「清除此书的警告和错误」只清除当前 GID 的会话消息。单本打包的历史失败默认折叠。见[任务结果测试](../../frontend/src/tasks.test.ts)和[单本操作测试](../../frontend/src/edit.test.ts)。

## 扫描检查与进度估算

[原件 WebP 检查](../../internal/library/source_webp.go)在核对登记后一次取出关联，提交扫描事务后再读原件。按作品并发，按 GID 和阅读页序合并报告。[`OpenPages`、`InspectPage`](../../internal/local/reader.go)沿用阅读范围，最多预读 64 字节，识别为 WebP 且不超过 24 MiB 才从同一流继续读取。完整读取的 ZIP 页校验 CRC。[`CheckWebP`](../../internal/pagecodec/check_webp.go)核对数据块、画布和帧尺寸，在深度扫描预算内解码，共用转码像素预算。动画长边超过 3840、超过 1024 帧或累计画布超过 67,108,864 像素后仍核对帧头，安全时解码首帧。这些限制只影响扫描。原件检查阶段按已完成作品数上报进度。结果和日志的 `source_webp.checked` 包含 `damaged` 页，`unverified` 按未核验的作品或页面计数。未启用时省略整项。见[原件核验测试](../../internal/library/source_webp_test.go)、[按需读取测试](../../internal/local/reader_test.go)和[帧损坏测试](../../internal/pagecodec/check_webp_test.go)。

[任务栏](../../frontend/src/TaskBar.vue)将扫描消息与计数分行，按阶段显示 `current / total`。同步 EhViewer 时先按下载目录计数，再按工作库记录计数。深度扫描的 `total` 仅统计同步的下载目录，`ehv_archives` 和 `local_archives` 分别统计纳入核对的两类登记包，`verified` 仅统计完整通过的包。[书库盘点](../../internal/library/target_inventory.go)在一次遍历中对遇到的 CBZ 单独编号，`total` 为 0 表示总数未知，遇到不可读文件也不重复编号。[目标扫描](../../internal/library/target_scan.go)随后按候选文件、入库登记分别上报当前序号，两者都可能包含未通过核验的项。任务结果中的 `total` 仍为候选文件总数。验证见[目标书库扫描测试](../../internal/library/target_scan_test.go)。

[阶段估算](../../internal/tasks/estimate.go)在合并事件前取本阶段首次上报为起点。上报已完成数的阶段从 0 开始，进入一项时上报序号的阶段从 1 开始。进度推进且用时至少一秒后，按已完成项的平均用时计算预计结束时间，随事件和快照返回 Unix 毫秒值 `estimated_end_ms`。总数变化、变为未知或计数回退时放弃旧估算。只更新文案不会延长预计时间。[倒计时](../../frontend/src/TaskRemaining.vue)在前端刷新，不增加后台查询。[批量和全库打包](../../frontend/src/PackProgressBar.vue)使用整批的 `fraction` 和 `elapsed_ms`，至少三秒且已有进展才估算。重载时根据打包进度的 `reported_at_ms` 扣除上次上报后的等待时间。已请求安全停止的 WebP 任务通过[任务快照](../../internal/library/tasks.go)恢复等待停止状态，隐藏整批估算。见[阶段计时测试](../../internal/tasks/estimate_test.go)和 [WebP 停止测试](../../frontend/src/WebP.test.ts)。

验证见 [切换书库](../../internal/library/archive_root_test.go)、[来源保护](../../internal/library/protection_test.go)、[任务中浏览](../../internal/library/concurrent_test.go)、[进度与结果](../../frontend/src/tasks.test.ts) 和 [工作库验收](../../acceptance/workflow_test.go)。运行方式见 [测试与验证](../development.md#测试与验证)。
