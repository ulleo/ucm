# 扫描、编辑与整理

[开发速查](../development.md) · [第一次入库](../operations.md#第一次入库) · [编辑与系列](../operations.md#编辑与系列) · [工作库和后台任务](workspace.md) · [打包和恢复](packing.md)

[状态和分组](#状态和分组) · [本地来源](#本地来源首扫和复扫) · [EhViewer](#ehviewer-首扫和复扫) · [手机增量同步](#手机增量同步) · [CBZ 核验](#两类来源共用的-cbz-核验) · [标签和编辑](#标签和编辑) · [分组和批量范围](#分组和批量范围) · [系列归属与章序](#系列归属与章序)

## 状态和分组

[整理工具栏](../../frontend/src/App.vue)将「漫画来源」作为主要入口，未配置目标时可直接进入现有设置。「批量打包」提供全库打包和指定漫画重打，均需确认，任务期间保持写入限制。为给列表和详情留出宽度，[整理界面](../../frontend/src/LibraryBrowser.vue)在窗口宽度不足 1040 像素时将左栏筛选移到顶部，来源按钮和下拉框共用选项及查询状态。列表自身不足 760 像素时排序下拉框与列头并排，仍可按隐藏列排序。验证见[来源测试](../../frontend/src/LocalSources.test.ts)和[启动测试](../../frontend/src/Resume.test.ts)。

[列表筛选](../../frontend/src/LibraryBrowser.vue)用成功返回的页码、来源、状态、关键词和[排序条件](reading.md#列表排序与跳页)标识[漫画列表](../../frontend/src/MangaList.vue)。条件变化后重建列表以显示首条结果，输入中、查询失败和原条件刷新不重置滚动。进入目录树前记录列表滚动位置，返回时等列表渲染后恢复。换页、条件变化或切换标签时清除记录。切换标签时先隐藏旧列表，失败可重试。列表错误只在列表视图显示。保存后保留原作品详情，若当前页不再包含该作品，详情会注明「当前作品不在本页」。验证见[浏览测试](../../frontend/src/browse.test.ts)。

**判断是否进入全库打包，先看 `manga.target_folder`。** [`allPackGIDs`](../../internal/library/pack_batch.go) 选取目标分组非 `NULL` 且非 `_unknown` 的记录，不按 `status` 筛选。实际写包还需要有效的候选路径、可用内容和明确的文件归属。

| 操作 | 整理状态 | 目标分组及入库路径 |
| --- | --- | --- |
| 首次从 EhViewer 下载目录建档或确认导入本地新书 | 待整理 `pending` | 无分组、无入库路径。即使已有作者标签或建议分组也一样 |
| 待整理时按标签或目录移动 | 仍为 `pending` | 写入目标分组，已可进入全库打包 |
| 自动整理但找不到分组 | 已整理 `organized` | 写入 `_unknown`，不能打包 |
| 打包提交成功或扫描核验通过并登记 | 已入库 `packed` | `packed_path` 记录相对所属书库的路径 |
| 已入库作品的目标路径或包内描述需要更新 | 退回 `organized` | 保留原 `packed_path`，界面提示待重打 |
| 成功移除当前 CBZ | `packed` 退回 `organized`，其他状态不变 | 释放入库路径，保留分组和整理资料。仍有来源时，全库打包可能重新生成该包 |

编辑可设置 `pending`、`organized`、`error`（有错误）。[`SaveManga`](../../internal/library/edit.go) 忽略表单传回的 `packed`。对原先已入库的作品，`MarkChanged` 比较修改前后的候选路径和 ComicInfo 字节，输出有变化时调用 `MarkStale`。系列变更还有[单独的回退规则](#整理和系列)。

**作品错误**　[错误记录](../../internal/library/book_issues.go)使用现有 `config` 的 `desktop.book_issue.<kind>:<gid>`，每种检查只保留最近一次未解决的原因。[列表和统计](../../internal/library/list.go)、[目录树](../../internal/library/tree.go)对有记录的作品统一显示 `error`，每本只计一次。树的待整理归属、打包资格和阅读仍按原数据判断。[详情](../../internal/library/detail.go)分别返回 `status` 和 `issues`，保存编辑不会把自动错误写成手动标记。删除作品时清除其记录。

- EhViewer 扫描、[本地复扫](../../internal/library/local_scan.go)、原件 WebP、登记包核验、[目标书库扫描](../../internal/library/target_scan.go)分别记录。只关联已有作品，目标包无法读出编号时还可按当前书库登记路径核对。目录离线、未核验、正常待重打或需手动确认的差异不单独标错。来源解除关联时清除对应的原件检查。可定位的扫描事务失败在回滚后记录。
- 单本和批量打包只记录该本最终失败。成功提交或批量完整核验后跳过时，清除打包及登记包错误。其他检查须分别重试。清除[会话记录](workspace.md#服务与后台任务)不影响这些错误。
- 验证见[分类与多项错误](../../internal/library/book_issues_test.go)、[扫描与重试](../../internal/library/scan_issues_test.go)、[打包与回滚](../../internal/library/pack_issues_test.go)和[详情测试](../../frontend/src/edit.test.ts)。

**目录树与数据库的差别**　[`readTree`](../../internal/library/tree.go) 把 `pending` 放在「待整理」节点下。其他状态缺少分组时，树可以按标签推算显示目录，计算结果不会写回 `target_folder`。

验证见 [TestPackAllGroupedRegardlessOfStatus](../../internal/library/pack_batch_test.go)、[TestMoveToFolderOnlyChangesPlacement](../../internal/library/organize_test.go) 和 [TestEditStatusCannotGrantPackedOrWriteToReadOnly](../../internal/library/edit_test.go)。

## 扫描和建档

通过[漫画来源](../../frontend/src/MangaSources.vue)添加待整理的原件。每个工作库可添加多个本地目录和一个 EhViewer 下载目录。[`Configure(save)`](../../internal/library/setup.go) 将 EhViewer 下载目录和可选的导出库路径保存到[当前工作库](workspace.md#设置与启动)，保留目标书库、翻译路径和网络设置。

[主界面](../../frontend/src/App.vue)在打开可写工作库或保存设置后读取路径。工作库保存整理进度，目标目录（`kavita_library`）存放打包后的 CBZ。未设置目标时可扫描、编辑和分组，单本、目录和全库打包及从 CBZ 恢复均不可用。已有 CBZ 可通过目标书库扫描恢复，条件见[打包和恢复](packing.md#打包和恢复)。

| 界面入口 | Go 方法 | 读取范围和工作库变化 |
| --- | --- | --- |
| 漫画来源 → 本地目录 → 快速扫描并预览 | [`StartLocalPreview`、`LocalPreviewResult`、`StartLocalApply`](../../internal/library/local_tasks.go) | 后台盘点图片目录和 ZIP，核验本来源登记包并同步状态，按任务编号读取候选。确认时后台重扫并[复核预览、整批提交勾选项](../../internal/library/local_apply.go) |
| 漫画来源 → EhViewer → 快速扫描 | [`StartScan`](../../internal/library/scan.go) | 同步下载源和可选的导出库。维持同一书库的已入库状态且无登记包错误时只查路径、ZIP 结构和根级 `ComicInfo.xml`。恢复已入库状态仍需完整核验 |
| 更多工具 → 深度扫描 | [`StartDeepScanWithWebP`、`StartDeepScan`](../../internal/library/scan.go) | 下载源可用时同步 EhViewer。对两类来源已登记且路径和 XML 匹配的包逐项校验 CRC、比对内容指纹。默认再检查原件 WebP，取消勾选时用原入口跳过原件解码 |
| 更多工具 → 从 CBZ 恢复 | [`StartTargetScan`](../../internal/library/target_scan.go) | 独立递归盘点 CBZ，复扫也完整核验。可重建或补录工作库，保留已有整理资料，不同步下载记录、不清理作品、不改写 CBZ |

入口验证见[首次添加与复扫](../../frontend/src/LocalSources.test.ts)、[工作库设置](../../frontend/src/Settings.test.ts)、[恢复与目标切换](../../frontend/src/TargetScan.test.ts)和[任务与切库草稿](../../frontend/src/tasks.test.ts)。

### 本地来源首扫和复扫

需求背景见[本地来源 #33](https://github.com/ulleo/ucm/issues/33)。

1. [来源设置](../../internal/library/local_sources.go)按来源 ID 保存根目录和规则。[扫描](../../internal/local/scan.go)默认每层图片一本、每个含图 ZIP 一本。导入前可合并目录图片，ZIP 仍单列。已导入作品不能改为合并或拆分。单本忽略按相对路径和图片内容生效，目录忽略跳过整棵子树。
2. [预览](../../frontend/src/LocalScan.vue)可修正资料。自动识别优先取[原件 XML](../../internal/local/metadata.go)，缺项参考规则和原件名称。确认导入新书时生成 `local:<UUID>`，不沿用外来编号，不分组或加入系列。已有作品仅在勾选「重用资料规则」时重新应用，保留手改字段和单本标签排除记录。
3. 按来源 ID 和相对路径定位原件，按页序比较图片内容。预览筛选同时查找已确定的 `gid` 和 `matches` 中的候选编号，方便定位重复项与接回冲突。换图默认跳过。接受替换保留编号和整理结果，已入库的退回待重打。另建新书会解除旧记录的来源关联，保留旧记录与旧包。
4. 仅在可靠扫描范围内确认原件缺失且无入库登记时可勾选清理。停用保留全部记录。[移除来源](../../internal/library/local_books.go)按 `packed_path` 统计去留，确认后仅删除无登记的关联作品，有登记的解除来源关联。两种操作都保留原件和 CBZ。

**后台复扫与入库登记**　先在事务外读取原件，再在同一事务中[核对本来源登记包](../../internal/library/reconcile.go)、读取最新记录并生成预览令牌。同步 `PreviewLocal` 保持只读。后台复扫失败或返回 `library_changed`、状态回退或恢复时[刷新列表和详情](../../frontend/src/tasks.ts)。确认时发现预览令牌已失效，只提交本次复核的原件检查结果，不提交任何选择。验证见[后台复扫](../../internal/library/local_tasks_test.go)和[界面测试](../../frontend/src/LocalSources.test.ts)。

**进度和预览的有效期**　`local_preview` 和 `local_apply` 共用[任务栏](../../frontend/src/TaskBar.vue)。[扫描进度](../../internal/local/progress.go)以根层可扫描的子目录和 ZIP 各一项、根层散图合计一项计数。根层整树合并时按一项计算。无需为统计再遍历原件。工作库比对阶段总量未知，确认写入时按所选项计数。

进度事件只携带摘要。最近成功的预览留在当前服务内存中，标记任务已读不消费候选。重载窗口后「漫画来源」用 `PendingLocalPreview` 取回任务和来源编号，切库或退出后不会恢复。点「查看预览」才由[预览弹窗](../../frontend/src/LocalPreviewDialog.vue)按任务编号取回候选。后台确认失败时，原窗口保留勾选和资料修改，重载窗口后只能恢复原始候选。同步的 `PreviewLocal` 和 `ApplyLocal` 始终完整读取原件。

「漫画来源」切换子页和「扫描预览」加载完成时，焦点移到标题。静态标题用 `outline-none!` 覆盖全局 `:focus-visible` 样式。用键盘打开弹窗，确认标题没有外框，按 Tab 后首个可用控件仍显示焦点框。

关闭预览前由 [LocalScan](../../frontend/src/LocalScan.vue) 统一处理按钮和弹窗的取消事件。清理确认先退回选择。退出时检查所有页的勾选、处理方式、接回编号、单本修正和批量设置，仍有改动才询问是否放弃，避免误关后恢复默认勾选。筛选和翻页不算改动。

**确认时复用哈希**　[后台预览任务](../../internal/library/local_tasks.go)只在内存中保留本次[文件状态与摘要](../../internal/local/cache.go)。工作库、来源、根目录身份和预览令牌匹配，且整批只导入或忽略新书和重复项时，才允许复用。换版另建新书会解除旧记录的关联，也要整批完整复核。成功提交后释放缓存，重试仍基于原预览。确认时始终重新枚举目录、读取资料和规则、比对工作库、重建重复与接回候选。任一影响预览的变化都会使整批确认失效。

- [文件版本](../../internal/local/version.go)取自已打开的文件。核对卷、文件编号、大小、模式、修改及状态变更时间。预览读取前后必须一致，两个时间均早于预览开始的那一秒。网络卷、无法辨认的卷、状态不完整或时间过近时重读。文件系统若隐瞒全部变化，快速复核可能漏判，打包始终独立核验。
- 散图按文件复用摘要，重新按页序和输出名称组合指纹。ZIP 还要按原始顺序核对完整条目清单，变化或存疑时重新读取整包图片。进度中「已读」和「复用」分别统计。每次实际读取一页只算一次内容摘要，[按原格式](../../internal/cbz/payload.go)分别生成图片内容和包含输出名的两种指纹。

验证见 [单页与整包复核](../../internal/local/cache_test.go)、[预览缓存的使用条件](../../internal/library/local_cache_test.go)、[扫描进度](../../internal/local/progress_test.go)、[后台预览与确认](../../internal/library/local_tasks_test.go)、[候选与规则](../../internal/library/local_ingest_test.go)、[复扫与确认](../../internal/library/local_scan_test.go) 和 [来源管理界面](../../frontend/src/LocalSources.test.ts)。

### EhViewer 首扫和复扫

1. [`scanFolders` 和 `skipConflicts`](../../internal/library/scan.go) 识别 `数字-标题` 或纯数字的直接子目录。例如 `123-山间的风/` 和 `123/` 都对应 `gid=ehv:123`。同一 GID 出现多个目录时整组跳过，连该本的状态核对和清理也跳过。
2. [`loadExport`](../../internal/library/export.go) 只读打开 SQLite，以 `DOWNLOADS` 的 GID 为准，兼容可选列、`GALLERIES` 分表和可选的 `Gallery_Tags`。普通扫描只按原件目录建档，导出库多出的下载记录不进入整理列表。导出库未配置或不存在时可继续。文件存在但无法正常读取时扫描失败，避免错误清理。
3. [`importGallery`](../../internal/library/scan.go) 按 GID 建档。新书写入原始标题、`source_path`、待整理状态与时间戳。优先取导出库的非空标题，缺少时用目录名去掉编号前缀，纯编号目录沿用编号。扫描不会分组、创建系列或填写章节。
4. 已有记录缺少导出资料时只更新变化的来源路径。有下载记录时可同步令牌、分类、非空原始标题、日文标题和语言，并补齐缺少的标签。精简表缺少令牌或分类列时分别保留原值，列存在但值为空时按原行为处理。保留整理后标题、子标题、备注、目标分组和系列关系。空 `source_path` 的记录单独走[接回原件](packing.md#接回原件)，当次跳过导出资料同步。

深扫时，下载目录未配置或不存在可跳过同步。若因权限或链接问题无法在写入前完成[来源路径保护检查](../../internal/library/sources.go)，整次任务失败。

**哪些记录会消失？** 仅在成功读取 EhViewer 下载目录的扫描中，原先登记了来源路径、现确认该路径不存在，且当前没有登记包或同一书库中的登记包也确认缺失，才清理该 EhViewer 作品及其标签、系列关联。空来源路径不算丢源。书库不可访问或登记书库不同都不能证明旧包已丢失。同步和缺源清理都不涉及本地原件。

### 手机增量同步

[领域边界](../agents/domain.md#手机-viewer-同步-ehviewer) · [操作与限制](../operations.md#从手机同步-ehviewer) · [手机实现](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/sync/) · [电脑接收面板](../../frontend/src/EHSync.vue)

**取数和预览**　手机通过系统文件选择器保留只读授权。EhFiles 把本次导出写入应用私有临时副本，只读打开 SQLite，先确认没有同名侧文件，再分别记录主副本和 SQLite 首次读取产生的侧文件身份。关闭后只清理能逐件核实归属的文件。EhDatabase 按实际列读取 DOWNLOADS，可关联 GALLERIES、DOWNLOAD_DIRNAME、Gallery_Tags。完成状态需有明确依据，例如 STATE 为 3、完成标志为真或下载页数等于正的总页数。LEGACY 非零、状态或页数矛盾、同表或跨表的非空目录名冲突时不能传原件。仅建档无需手机目录。先把下载记录与手机直接子目录按 GID 合并，再用[工作库快照](../../internal/library/eh_preview.go)匹配电脑目录和已登记路径。只检查登记包是否仍可定位，不对目标书库做全盘扫描。传输候选另查文件名、数量、大小、修改时间和已知页数。导出库明确的总页数或已下载页数用于识别两端的缺尾页。编号比对后先显示可选清单，按目录分批补充大小、页数异常和文件名限制。手机预览优先读取 `DOWNLOADS.TIME`，缺失或无效时再读同一行的 `DOWNLOAD_TIME`，两列都支持秒或毫秒时间戳，按完整时间倒序排列同类漫画，可见行按手机本地时区显示日期。时间缺失或无效时排在末尾。统计刷新复用排序结果，时间字段不写入批次清单。即使提前请求，先查完入选项中未检查的目录。只为最终入选的传输项读取内容，按清单顺序汇总每个文件的 SHA-256，每本保存一个汇总摘要。手机另保留首图摘要，用来核对生成缩略图的字节。压缩时复用输入流核对摘要和文件头，阻止换图或来自另一文件提供者的 SQLite 别名随原件发送。手机预览只为可见行读取本地缩略图。电脑核对「仅建档」时从已核实的电脑目录取图，已接收的书也从电脑原件取图。

**手机横屏**　[逐本清单](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/sync/PhonePreview.kt)在宽度足够、高度不足时与导出库确认区左右分栏，分别滚动。键盘挤占空间时优先保留搜索和列表，整份导出库的说明随确认按钮一同恢复。用[清单与进度测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/sync/PhonePreviewTest.kt)检查长文件名、统计与提示、逐本勾选、暂停和终止确认。

**协议**　[HTTPS 路由](../../internal/remote/eh_http.go)复用远程阅读的服务证书、网络许可和设备令牌。手机 SyncWire 绑定当前 Wi-Fi，只访问原地址，禁用代理和跳转。桌面核对监听地址和来源子网。所有请求都是带 Bearer 的 POST，前缀为 `/v1/sync/`。批次由手机生成 UUID，每条 GID 都是无前缀的十进制字符串。

| 操作 | 请求与响应 |
| --- | --- |
| `source` | 空对象，返回作用域标识、工作库和下载目录末段、工作库是否为空 |
| `claim`、`release` | `batch` 和 `scope`，申请、续期或释放尚未成批的预览占用。成功返回空对象，冲突返回 409 和 `occupied` |
| `preview` | `batch`、`scope` 和 `gids`，手机每次提交至多 256 个编号。返回单本 `kind`、身份、电脑原件图片数 `pages` 和异常原因。手机再合并本地异常 |
| `prepare` | `batch`、`scope`、`gid` 和预览的 `identity`，仅建档逐本返回带内容校验的身份。单本原件变化返回 `originalChanged`，只取消该本勾选。工作库或来源变化返回 `changed`，不归为单本错误 |
| `request` | `X-Batch` 与请求体中的 `batch` 一致。提交初始 `scope`、导出库描述 `export`（`name`、`bytes`、`sha256`）和仅勾选的 `items`。空数组表示仅更新导出库。补回原件的清单省略标签、令牌、分类、语言和日文标题。进入 waiting 后仅电脑本机的 EHSync 可以同意接收 |
| `export` | 电脑同意后，用 `X-Batch` 和 Content-Length 发送整份 DB 原文件，最大 8 GiB。响应及后续状态以 `exportReady`、`exportBytes` 和切换后的 `effectiveScope` 标记进度和回执。未切换不能接收漫画或完成本批 |
| `book` | 用 `X-Batch`、`X-Gid` 和 Content-Length 发送完整 ZIP，仅建档用空请求体。只返当前一本的结果 |
| `status`、`pause`、`resume`、`stop`、`failed`、`finish` | 按 `batch` 查询或控制。返回状态、处理中标记、待清理标记、电脑实际暂存漫画数 `staged`、提示 `warning` 和逐本结果。仅建档不算暂存。心跳可用 `brief` 省略结果。手机用 `clean` 确认已清理，电脑回 `phoneClean`。手机用 `failed` 即时上报压缩失败，断线时随核对或终止请求补报。`received` 累加实际读取的 ZIP 字节，包括失败重试 |

**接收确认缩略图**　[电脑清单](../../frontend/src/EHSync.vue)通过本机 `EHPhoneCovers` 更新本批可见且缺图的 GID。仅在等待确认时，[接收端](../../internal/remote/eh_covers.go)随原手机的非简略 `status` 返回 `coverGids`，每次至多 8 本。手机限于已选的待同步和补回原件，逐张读取首图（最多 16 MiB）并核对目录和内容。后续 `status` 请求的 `covers` 按 GID 带回 Base64 编码的 JPEG，每张最多 168 × 232 像素、32 KiB，空串表示缺图。手机串行解码，每次轮询先回传已经读完的小图，仍可见的慢图继续读取。只接收仍在请求范围内的有效小图，失败不影响审批。小图不写入批次和回执，不计入 ZIP 传输量。电脑端只在内存中保留当前页所需的小图。页面隐藏、关闭清单或结束等待时撤销请求，恢复显示时重新检查可见范围，可见范围超过 5 秒未刷新则失效。见[缩略图测试](../../internal/remote/eh_covers_test.go)。

**单手机占用**　[接收端](../../internal/remote/eh_claim.go)在同一把锁内管理预览与正式批次。普通阅读和 `source` 不占位。手机先申请再读导出库，预览占用按设备、批次和工作库范围绑定，约每 12 秒续期，最后一次成功后 45 秒过期。离开预览、闲置两分钟、取消或准备失败时释放，保留的清单再次请求前重新申请。释放会取消仍在读取的建档校验。手机取消时先停续期并发出释放，保存清单期间也可取消。电脑尚未收到批次时，手机先重新占位再复核本地 DB 和目录。正式批次落盘后不再依赖预览续期，等待确认、暂停、断线和重启均保留原手机独占。终态且电脑已核对和清理后可换手机，旧手机可以稍后核对自己的回执。已有后续批次时，旧回执带 `superseded`，原批次不能再重试。

**准备与取消**　手机按操作顺序把本次涉及的 GID 和选中意图合并到最新的有效勾选中，保留筛选范围外的选择。提交时再比对清单。手机把正在准备的勾选范围保存为草稿，重启时核对原设备、工作库、导出库和书目分类后恢复有效勾选。准备和发送共用前台服务，取消准备时返回预览，尚未向电脑发出确认请求。手机先检查两个标题各 16,384 字节、令牌 256 字节、标签 4,096 项等单本上限及资料体积下限，单本内容或大小异常只取消该本勾选。固化批次前用与发送相同的 UTF-8 编码器核算实际请求体，超过 32 MiB 可直接缩减勾选。暂停后服务退出，由进程内的批次状态观察器清除过期的通知操作。

**确认与恢复**　[接收服务](../../internal/remote/eh_sync.go)每次接受一批，固定设备授权、工作库和下载目录身份、来源配置代次与选择。清单和进度分别在受保护的 Viewer 设置目录中保存。切换清单前先写备用文件，按清单摘要和批次关联。等待确认、批准、暂停、终止和结束对应 waiting、ready、paused、stopped、done。暂停释放后台任务互斥，重启时 ready 变为 paused。done 可在下一批到来前重试失败项，stopped 拒绝续传。原盘暂不可用时暂停，确认身份变化才撤销。手机 SyncLedger 在私有 SQLite 中按本记账。第 5 版用 `books.retry` 记录本次重试的每本进度，同一原因再失败也记作本轮已处理，累计回执继续用于核对。离线终止再选新批次时，保留批次所属电脑、工作库、GID 和逐本结果供重连核对。已核对的旧结果在标记已读后移除。唯一登录成功替换、删除、退出或确认撤权后，按原电脑和原授权标记尚未核对的记录为 `unverified`。未获局域网权限时，用户确认删除连接才从本地读取尚未载入的登录，既不连接电脑也不恢复阅读会话。更换电脑只处理本机记录，只有在同一电脑重新配对后才向该电脑注销被替换的登录。原电脑的接收详情区分明确撤权与暂时离线，未收到原手机清理确认时不显示两端均已清理。本地清理完毕后可确认收起为 `local`。这两种状态均保留已知结果，不再联网核对，也不写入电脑已确认的标记。前台服务不随阅读页或进度页的生命周期重建批次。

**整份 DB**　[接收端](../../internal/remote/eh_export.go)将原始描述绑定到清单，先持久化接收意图，再在写锁外[独占暂存](../../internal/library/eh_export_stage.go)。对照 SHA-256 和长度复核上传及文件，检查 SQLite、可读结构和所选 GID、资料。电脑按批次生成文件名，保存到 `desktop.yaml` 同级的 `ehviewer-exports/`。当前配置文件内容完全相同且身份可核实则复用。暂时无法核实时暂停，保留配置和回退路径。外部链接按实际目标路径和文件版本核对，只用于读取和回退。手机和电脑各最多一份导出库临时副本。续传或重试时，仅在电脑已确认本批切换、字节数相符且待处理项的目录证据完整时，手机可省去临时复制与 SQLite 查询。仍须从用户原授权文件读满并核对长度和摘要，重新列举并核对目录映射。旧记录缺少目录证据时仍执行完整快照校验。

[切换事务](../../internal/library/eh_export.go)在原工作库中一起写入 `desktop.workspace_settings` 和 `desktop.eh_export_receipt`，保留其他选项。确认时的作用域保持不变，只有匹配本批的切换回执能提供新作用域。重启先查事务回执再核对来源，继续和提交前还会复核已切换文件的身份及变化时间。手动回退或变更来源会撤销旧授权。桌面刷新设置，旧表单以 `expected_ehviewer_database` 避免覆盖新路径。点击「改用上一份」时还保留 `EHHistory` 同一快照的回退标识，保存事务按 `ehviewer_rollback_key`、目标路径和文件身份复核，期间切库或换回执必须重新选择。手动输入或选择文件仍按普通设置处理。仅在 done 时提示下载根下不同 GID 数量少于导出记录。计数沿用预览的编号归一化，排除文件和链接。重试清空旧统计，完成后重新计算。

[回退候选核验](../../internal/library/eh_export_history.go)在工作库写锁外调用[扫描读取器](../../internal/library/export.go)，缺少 DOWNLOADS 表或 GID 列、明确损坏的文件不能成为上一份。离线、占用、读盘失败和取消不当作格式错误。提交前复核原回执、回退方向与手选文件版本。详情查询、回退保存和清理使用相同的文件身份和版本。内存只缓存最近一次外部文件的确定判断，每次仍检查文件身份、链接目标和日志。旧回执中的无效外部文件不能作为清理更早副本的依据。见[手选与回退测试](../../internal/library/eh_export_validity_test.go)和[历史核验测试](../../internal/library/eh_export_check_test.go)。

历史清理按本机记录的工作库、目录、文件身份、版本和摘要核实归属。手动改选或清空路径时，当前配置与上次回执的两份文件都受保护，仍可重试清理早于这份回执的旧副本。复用手选文件时，回执按最近使用顺序保留一份内容不同的历史。若旧外部文件上次因大小不同未计算摘要，且回退后改选的文件可能是其副本，则在写锁外补核对。只在已确认的自建目录内区分文件确已移走或更换和暂时不可访问。完成切换和回执持久化后，只处理本功能创建且没有其他库选用的更早副本。其他库通过本机配置选用过、用户改动过或无法确认的文件均保留，提示可重试。外部原始文件不在清理范围。

接收详情刷新只调用一次 `EHHistory`，将可用的上一份路径与本批回执比对。重试同时核对批次和界面显示时的历史标识，拒绝配置变化前的旧操作。工作库快照只取回执和设置，桌面配置读取、历史文件核验和待清理文件检查在快照外完成，显示前再核对工作库和配置代次。来源设置通过 `EHHistory` 查询当前库待清理状态，`RetryEHHistory` 核对当前工作库、配置代次和切换回执，独立于全机最近批次。普通扫描和刷新标签沿用同一读取器。

**逐本提交**　电脑先保存当前一本的批次和编号，再在[源外暂存](../../internal/library/eh_stage.go)。读完 ZIP 即持久化累计字节与本次已计量标记，重启时依据标记避免重复计量。解压只接受 `GID/单层文件名`，核对数量、解压大小、文件名冲突、类型和 CRC。只允许一台手机传当前一本。从暂存开始到清理完毕，暂存目录及归属记录均参与新增和修改来源的路径检查。重启时从已核实的清单恢复在途路径保留，即使磁盘离线也不能提前释放。上传和解压不持有工作库写锁。提交时复核授权、目录、历史来源边界、同 GID 占用和最新登记。仅建档核对目录身份、文件清单和各文件版本。[仅建档校验](../../internal/library/eh_registration.go)在预览时只记录版本，选择后才为刚改动或缺少可靠版本的文件取内容摘要。接收时在写锁外重新读取并核对摘要，逐块检查取消和批次授权，短事务内复核目录和文件身份、变更时间、大小及清单。清单和文件上传使用约 30 秒空闲期限，收到数据才续期。清单上传只续本人仍有效的占用。仅建档核对、收完 DB 后的本地摘要读取和 ZIP 解压读取会按实际进度每隔约 8 秒发送 JSON 前导空白并延长响应期限。响应已开始后的错误由客户端读取最终 JSON 中的错误码。补回只更新来源关联，新建和仅建档须保持待整理。三种操作都比对直接写入行数与 SQLite 总变化数，触发器引起额外写入则回滚。[工作库事务](../../internal/library/eh_receive.go)把资料和该 GID 的最近一次接收标记一起提交。发布前在同一事务内读回回执键值，缺失或被改写则回滚。最后重查当前和历史来源的别名，整本目录通过平台独占重命名追加，绝不覆盖或回滚删除已有目录。若事务已成功而进度未落盘，按批次、作用域和 GID 回查标记。确认成功后只重试清理和回执。清理前检查暂存边界和创建时的身份，未知文件留在原处并暂停。

**事务中断**　[接收事务日志](../../internal/library/eh_journal.go)在工作库写锁内先记录空文件身份，再独占放到 SQLite 回滚日志位置。Windows 可能沿用刚删除的同名日志的创建时间。改名后从原句柄重新取得身份，核对目标仍为同一份单链接空文件。身份有变化时先更新持久记录，再让 SQLite 写入。在同一事务内用原值设置 `user_version`，使 SQLite 提前把提交所需的数据库头页纳入回滚日志。写入书目与回执后记录日志内容摘要，排除 SQLite 提交时改写的头部 12 字节。重新打开原工作库或查询中断事务时，仅在工作库、日志文件身份、日志头、已记录的内容摘要、来源边界和侧文件检查通过后交给 SQLite 恢复。未进入提交阶段的日志由 SQLite 写事务回滚收尾。见[头页与版本保持测试](../../internal/library/eh_header_test.go)。

WAL 模式沿用原工作库设置。打开前检查没有遗留侧文件，在写锁内分别登记 SQLite 创建的 WAL 和共享内存文件身份。中断后只接受原库及同一对侧文件，由 SQLite 处理已提交内容。应用不直接删除包含事务数据的日志。未知日志和只读打开仍沿用原有保护。见[子进程中断和触发器测试](../../internal/library/eh_journal_test.go)。

**验证**　运行下列合成测试。另按[Viewer 构建和测试](../development.md#验证与试用)检查 JVM 测试和设备测试编译，设备端用隔离数据核对导出库、预压、暂存归属、锁屏与阅读并行、双端退出、断线终止和重连对账。[双设备回归](../../internal/remote/eh_exclusive_test.go)覆盖同时申请、暂停、重启和旧回执。[导出库回归](../../internal/library/eh_export_test.go)覆盖回退与保护、分表扫描和刷新标签。[手选导出库回归](../../internal/library/eh_export_manual_test.go)覆盖不同路径同内容、切回、重启和待清理提醒。[接收回归](../../internal/remote/eh_export_test.go)覆盖零本更新、失败、回执丢失和 32 MiB 边界。千本用例使用独立 HTTPS 服务和真实逐本事务，每本仅 3 字节，用于检查提交和清理。手机读取量另以 1,000 本各 1 MiB 的内存流测量，不含 DB、网络、缩略图或实际绘制。

```sh
go test -race ./internal/library ./internal/remote -run EH
UCM_TEST_EH_THOUSAND=1 go test -count=1 ./internal/remote -run 'TestEHSyncThousandBooks|TestEHSelection32MiBBoundary'
npm test -- src/EHSync.test.ts src/Desktop.test.ts src/shelf/ShelfView.test.ts
UCM_EH_PROFILE=1 gradle -p viewer :app:testDebugUnitTest --rerun-tasks
```

### 两类来源共用的 CBZ 核验

[`scanScope` 和 `reconcile`](../../internal/library/reconcile.go) 统一选择登记、检查目标书库可用性和处理核验结果。快速扫描限定来源，检查 `packed` 和 `organized`。深度扫描还覆盖已登记的无源作品以及 `pending` 和 `error` 的登记包，保留这两种手动状态。手动状态不能转移书库归属，异库同路径文件记为未核验，不补写指纹。没有登记路径时无需读取标签、系列或生成 XML，异常的 `packed` 仍回退。旧库有触发器时，先枚举扫描范围内的作品，逐本计数和清理前再检查当前登记，避免漏掉前一本触发器补登的包。扣除预期的状态、指纹和书库归属写入后，若 `total_changes()` 仍有变化，下次核对登记包前重建路径占用表。提交前复核退回和恢复的状态、路径及所属书库，恢复时另核对输出是否改变，清理时检查作品和登记键是否已删除。结果不符则整次回滚。

EhViewer 同步期间，若已入库作品因书库离线或单包路径不安全而未核验，[扫描任务](../../internal/library/scan.go)用只读连接读取同步前的已提交资料，通过与 `MarkChanged` 共用的 [`packedOutputChanged`](../../internal/library/edit.go) 比较本次事务生成的目标路径和 XML。只有实际输出变化才退回已整理。可正常核验的包直接与同步后资料比较。

[核验与状态更新](../../internal/library/archive_check.go)共用路径、ZIP、[描述比较](../../internal/cbz/verify.go)和指纹判定。快扫仅在维持同库 `packed` 状态且没有登记包错误时跳过正文。重试登记包核验、恢复 `organized` 或转移书库归属须完整核验。[接回 EhViewer 原件](../../internal/library/source_match.go)另行逐项比对内容，快扫也会读完整包。EhViewer 允许附件，本地另查[根级图片、重名和页序](../../internal/local/archive.go)，从同一数据流计算原件与成品指纹。已确认换版时，即使成品指纹仍匹配，也不能把旧包恢复为已入库。见[本地快扫和联合深扫测试](../../internal/library/local_archive_test.go)、[混合来源验收](../../acceptance/local_sources_test.go)及[WebP 验收](../../acceptance/webp_test.go)。

验证见 [下载源扫描与清理](../../internal/library/scan_test.go)、[目标书库复扫和冲突保护](../../internal/library/target_scan_test.go) 和 [目标扫描界面](../../frontend/src/TargetScan.test.ts)。

## 标签和编辑

同一个 `artist:示例作者` 可以在甲书上手动添加，在乙书上由扫描补入。两本书共享词条和译名，各自保留关联来源。[表结构](../../internal/library/schema.go) 中有两个不同的字段。

- **`tag_definitions.source`** 记录词条的创建来源。全库按 `(namespace, name)` 唯一，`display_name` 是共享译名。复用已有词条时保留原来源。
- **`tags.origin`** 记录这本漫画与词条的关联来源。网络刷新按此字段保护 `manual`。作者 `artist`、社团 `group`、角色扮演者 `cosplayer` 都能参与分组。社团标签与目标分组是两个字段。

| 写入入口 | 新词条 `source` | 新关联 `origin` | 已有关联如何处理 |
| --- | --- | --- | --- |
| [EhViewer 扫描](../../internal/library/scan.go) | `ehtagtranslation` | `ehviewer` | 只补缺，保留同键关联。手动删掉的导出标签可能在复扫时补回 |
| [本地导入与重用规则](../../internal/library/local_metadata.go) | 自动为 `local`，手动新增为 `user` | `local` 或 `manual` | 只更新本地自动关联。手动删除的标签按作品排除，主动加回后解除排除 |
| [详情手动添加](../../internal/library/edit.go) | `user` | `manual` | 按命名空间和原名去重，保留未修改的关联 |
| [ExHentai 网络刷新](../../internal/library/fetch.go) | `ehtagtranslation` | `exhentai` | 保留手动标签。其余按网页结果增删，同键自动标签改为 `exhentai` |
| [从 CBZ 新建记录](../../internal/library/target_description.go) | `cbz` | `NULL` | 从 XML 的 `Tags` 恢复词条，无法恢复原来的手动标记 |
| [同步标签翻译](../../internal/library/translations.go) | `ehtagtranslation` | 无 | `ImportTranslations` 使用本次选择的文件，`SyncTags` 使用原配置。按 `namespace:name` 更新共享译名，不给漫画新增标签 |

**编辑顺序**　[详情面板](../../frontend/src/MangaDetail.vue) 进入编辑时回到顶部，聚焦封面旁的整理后标题，常用标签排在其余资料之前。重开已有草稿时不抢焦点，浏览时仍优先展示目标分组。列表按 GID 读取现有编辑会话的 `hasDraft`，标出未保存的资料、未添加的标签输入和待更新的章节，不为列表行创建编辑器。

**保存时点**　[详情编辑器](../../frontend/src/editor.ts) 把资料和标签增删放入草稿。保存时以 `original_tags` 为基准合并修改，避免覆盖后台新加的标签。省略 `tags` 时不改关联。已保存标签切换手动或自动时立即调用 `SetTagManual`，取消手动时本地漫画写入 `local`，其余写入 `NULL`，放弃草稿不会撤销这次切换。

**批量设置**　[目录树](../../frontend/src/DirectoryPanel.vue)把勾选的 GID 交给 [`BatchSetTags`](../../internal/library/batch_tags.go) 去重后整批写入。[扫描预览](../../frontend/src/LocalScan.vue)只为筛选内已勾选的导入和重用项暂存操作，确认时在同一事务内先应用单本修正，再按顺序执行批量设置。两处均按命名空间追加或替换，语言和分类分别补空或覆盖，未填的字段不动。验证见[目录批量设置](../../internal/library/batch_tags_test.go)和[本地扫描批量设置](../../internal/library/local_batch_tags_test.go)。

**查找**　[列表搜索](../../internal/library/list.go) 支持标题、GID、标签原名和译名。默认顺序下，点击标签调用 `SearchByTag`，选定来源类型或具体本地来源时调用 `SearchSource`。指定排序时统一调用 `SearchSorted`。标签精确匹配命名空间和原名，可叠加来源和状态。导出库的 `FEMALE`、`MALE`、`MISC`、`MIXED`、`OTHER` 列统一[映射](../../internal/library/export.go)到 `tag`，网页刷新则保留[网页分类](../../internal/library/website.go)。同名但命名空间不同的标签不会互相命中。

**联网刷新**　全库补全调用 `StartFetchTags(nil)`，只选没有任何标签的 EhViewer 作品。传入 GID 列表会刷新指定的 EhViewer 作品，跳过本地漫画，空列表不处理任何作品。联网需要导出记录、令牌和网络凭据。[`saveGallery`](../../internal/library/fetch.go) 同时用网页非空标题更新原标题和日文标题，保留整理后标题，按打包输出变化判断是否待重打。

**译名与入库状态**　[`FormatTag`](../../internal/cbz/book.go) 生成 `namespace:name` 或 `译名(namespace:name)`。译名同步只让实际输出变化的关联作品退回待重打。仅切换关联来源不改变包内描述。

验证见 [草稿与标签合并](../../internal/library/edit_test.go)、[翻译同步](../../internal/library/tags_test.go)、[网络刷新](../../internal/library/fetch_test.go) 和 [前端编辑](../../frontend/src/edit.test.ts)。

## 整理和系列

### 分组和批量范围

[`Organize` 和 `StartOrganize`](../../internal/library/organize.go) 使用已保存的资料。仅当 `final_title` 为空时才生成整理后标题，优先采用日文标题，回退到原标题，清理首尾的标记和多余空白。分组由 `suggestedFolder` 按以下顺序确定。

1. 本地漫画有建议分组时，优先沿用已有有效分组，未分组才采用建议值。
2. 多个候选标签且已有有效分组时，沿用原分组。
3. 否则，任一候选类别下有多个标签时，使用「多作者」。
4. 其余按作者、社团、角色扮演者依次选取。有译名时目录名采用 `译名 (原名)`，没有候选时为 `_unknown`。

在[详情整理面板](../../frontend/src/OrganizeManga.vue)中，`MoveToTag` 只接受本书已有的分组候选标签。按目录移动调用 `MoveManga` 指定目标分组。两者都不搬动下载源，也不代替自动整理生成标题。

在[目录面板](../../frontend/src/DirectoryPanel.vue)中，作品按 GID 去重。整理和识别系列优先处理勾选项，无勾选时处理整目录。刷新目录标签处理整个目录中的 EhViewer 漫画，打包整个目录处理所有作品。目录树筛选限制「重打所选」的候选范围，不改变其余目录操作。选择栏根据页数和树筛选状态说明全选范围，始终对整个目录生效。见[整理测试](../../frontend/src/organize.test.ts)。

[目录树](../../internal/library/tree.go)只为可写工作库中已分组的分类目录返回 `packed_dirs`。按上次登记的书库根和包路径的首层目录去重，根下的 CBZ 直接取书库根。分类和系列共用[目标目录按钮](../../frontend/src/PackedFolder.vue)，路径仅供显示。打开分类目录时按代表作品的 GID 调用 [RevealPackedGroup](../../internal/library/dialogs.go)，重新核对登记，解析并验证物理路径后取分类目录。见[目录测试](../../internal/library/browse_test.go)、[路径检查](../../internal/library/archive_root_test.go)和[操作测试](../../frontend/src/tasks.test.ts)。

可写时，目录面板的勾选清单独立滚动。底部将「刷新目录标签」和「打包整个目录」单独放在一行，标明范围，避免与「重打所选」混淆。部分勾选时可以直接全选或清除。选择栏提供键盘跳转，焦点移到底部后再按 Tab 即可选用操作。整理和标签的勾选数组按操作顺序提交，全选按目录顺序，取消后重选排到末尾。每次选择变化只构建一次 GID 集合，供各行判断勾选状态，避免全选时逐行遍历勾选数组。见[目录勾选和批量标签测试](../../frontend/src/directoryTags.test.ts)。

[指定漫画重打](../../frontend/src/BatchPackDialog.vue)只接受已完成的筛选。列表通过 [RepackCandidates](../../internal/library/list.go) 在同一快照复用列表的查询和排序，取全部页的编号、标题、实际分组、状态和警告标记。树视图按匹配的作品叶子取数，忽略展开状态，多系列按 GID 去重。已有目录勾选时取交集并预选。目标分组取实际保存值，排除空分组和 `_unknown`。目录树刷新中或失败时拒绝使用旧筛选。提交时按候选显示顺序传入勾选编号，只有右侧菜单的「强制转换打包」才开启本次强制转换。见[候选测试](../../internal/library/repack_candidates_test.go)和[界面回归](../../frontend/src/tasks.test.ts)。

打包警告筛选使用 `warning` 和 `original`，与来源、标签、关键词组合。列表和树保留原状态，`warning_count` 和 `original_count` 统计全库有记录的作品数。详见[打包警告](packing.md#目录和全库打包流水线)。

### 系列归属与章序

- [本地系列识别](../../internal/library/local_detect.go)优先采用原始系列和卷章，缺项再参考标题和路径。整卷可按章处理，卷内分章时将卷号并入系列名。合包可识别为范围，特典保留编号。见[卷章与特典测试](../../internal/library/local_detect_test.go)。
- [系列识别](../../internal/library/detect.go) 按目标分组生成预览，跳过已在系列中的作品。跨目录系列不参与自动匹配。[系列名](../../internal/library/detect_title.go) 忽略大小写和空白后，只要一方是另一方的前缀即可成为候选。多个候选时需指定具体系列或改名新建。`ApplyDetectedSeries` 会复核预览，预览失效时整批拒绝。
- [系列目录](../../internal/library/series.go) 由成员实际分组决定，只有空系列使用 `series.target_folder`。一本漫画可加入多个系列，打包按 `manga_series.sort_order, series_id` 取第一条。界面按章序展示不改变该选择。
- [系列详情](../../frontend/src/SeriesPanel.vue)按全系列章序取首本封面。只读工作库按本目录成员显示本数和已入库数，用[目录树](../../internal/library/tree.go)的 `cover_gid` 定位全系列首本，包含其他目录和待整理成员。树中只传编号，打开详情才[读取封面](../../internal/library/cover.go)。
- [系列打包](../../frontend/src/SeriesPacking.vue)取 `Series.members` 中已保存实际分组的全部成员，跨目录和分页，不受目录树筛选影响。主按钮走 `StartBatchPack`，核验通过则跳过。进入「管理系列」后，顶部保留「目标目录」，隐藏底部打包组合按钮。`packed_dirs` 按已登记书库根和包的父目录去重，旧记录缺根时回退到当前书库。路径只供显示，打开时按代表作品编号调用 [RevealPacked](../../internal/library/dialogs.go) 重新核对登记和路径。写入、目录树或系列刷新期间停用这两个入口。见[系列测试](../../internal/library/series_test.go)。
- [成员关系](../../internal/library/series_members.go) 按作品和系列保存。单章 `1`、范围 `2-3` 均存为 `chapter` 字符串。特典标志 `manga.is_special` 属于作品，编号 `4` 输出为 `SP04`。退出最后一个系列才自动清除此标志。
- [更新编号](../../frontend/src/SeriesMembership.vue)和回车走同一条 [`ReorderSeries` 调用](../../frontend/src/series.ts)。只提交有变化的 `chapter` 和 `is_special`，同一事务校验成员关系并保存，保留 `manga_series.sort_order`。省略编号沿用原值，空字符串清空编号，`false` 取消特典。[编辑器](../../frontend/src/editor.ts)有编号草稿时不把特典标记单独交给 `SaveManga`。保存失败可重试，其他系列的编号和资料草稿保留。
- 章号和特典标记参与详情展示和连读排序。修改编号或特典标记、增删成员关系、系列改名会让相关的已入库作品待重打。仅改排序时，打包选中的系列发生变化才回退。移出成员或删除系列会保留作品和原 CBZ。

验证见 [自动整理与移动](../../internal/library/organize_test.go)、[预览失效与同名候选](../../internal/library/detect_test.go)、[系列成员变更](../../internal/library/series_test.go) 和 [界面章序与草稿](../../frontend/src/series.test.ts)。
