# 扫描、编辑与整理

[开发速查](../development.md) · [第一次入库](../operations.md#第一次入库) · [编辑与系列](../operations.md#编辑与系列) · [工作库和后台任务](workspace.md) · [打包和恢复](packing.md)

[状态和分组](#状态和分组) · [本地来源](#本地来源首扫和复扫) · [EhViewer](#ehviewer-首扫和复扫) · [CBZ 核验](#两类来源共用的-cbz-核验) · [标签和编辑](#标签和编辑) · [分组和批量范围](#分组和批量范围) · [系列归属与章序](#系列归属与章序)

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

1. [`scanFolders` 和 `skipConflicts`](../../internal/library/scan.go) 只看形如 `数字-标题` 的直接子目录。例如 `123-山间的风/` 对应 `gid=ehv:123`。同一 GID 出现多个目录时整组跳过，连该本的状态核对和清理也跳过。
2. [`loadExport`](../../internal/library/export.go) 只读查询 `DOWNLOADS` 和 `Gallery_Tags`。导出库未配置或不存在时可继续。文件存在但无法正常读取时扫描失败，避免错误清理。
3. [`importGallery`](../../internal/library/scan.go) 按 GID 建档。新书写入原始标题、`source_path`、待整理状态与时间戳。优先取导出库的非空标题，缺少时用目录名去掉编号前缀。扫描不会分组、创建系列或填写章节。
4. 已有记录缺少导出资料时只更新变化的来源路径。有下载记录时可同步令牌、分类、非空原始标题、日文标题和语言，并补齐缺少的标签。保留整理后标题、子标题、备注、目标分组和系列关系。空 `source_path` 的记录单独走[接回原件](packing.md#接回原件)，当次跳过导出资料同步。

深扫时，下载目录未配置或不存在可跳过同步。若因权限或链接问题无法在写入前完成[来源路径保护检查](../../internal/library/sources.go)，整次任务失败。

**哪些记录会消失？** 仅在成功读取 EhViewer 下载目录的扫描中，原先登记了来源路径、现确认该路径不存在，且当前没有登记包或同一书库中的登记包也确认缺失，才清理该 EhViewer 作品及其标签、系列关联。空来源路径不算丢源。书库不可访问或登记书库不同都不能证明旧包已丢失。同步和缺源清理都不涉及本地原件。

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
