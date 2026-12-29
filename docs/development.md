# ucm 开发速查

本文随桌面版实现更新，列出处理流程、写入条件和回归测试。操作步骤和构建命令见 [README](../README.md)，关键决策见[领域文档](agents/domain.md)，数据保护约定见 [AGENTS.md](../AGENTS.md)。

| 要查的问题 | 阅读入口 |
| --- | --- |
| 独立阅读窗口如何选原件、翻页和换书？ | [浏览漫画](#浏览漫画) |
| 为什么待整理的书会参与全库打包，已整理的书却可能无法打包？ | [状态和分组](#状态和分组) |
| 首扫写什么，复扫覆盖什么，什么时候会清理记录？ | [扫描和建档](#扫描和建档) |
| 标签从哪里来，哪些会被刷新，译名改动影响哪些书？ | [标签和编辑](#标签和编辑) |
| 自动整理如何选目录，批量操作影响哪些书，多系列作品按哪个系列打包？ | [整理和系列](#整理和系列) |
| CBZ 如何命名、校验、重建、移除，如何接回下载源？ | [打包和恢复](#打包和恢复) |
| 如何转码、试转、备份和还原旧包？ | [WebP 转换](#webp-转换) |
| 切换书库会发生什么，后台任务如何提交，如何验证改动？ | [工作库和后台任务](#工作库和后台任务) |
| 设置和日志里的版本从哪里来，怎样发版？ | [应用版本](#应用版本) |

## 应用版本

[`package.mjs`](../package.mjs) 调用 [版本解析](../version.mjs)，将完整版本写入 Go 程序。开发版系统版本为 `0.0.0`，构建号为 `1`。发布版使用标签中的三段数字，构建号取预览序号，正式版为 `9999`。macOS 分开存储版本和构建号，Windows 将它们组成四段数字，并保留完整版本字符串。

[`appBuild`](../internal/library/activity.go) 为设置和启动日志提供同一个版本，直接运行开发代码时从 Go 构建信息读取提交号和修改状态。打包、双平台验收和标签发布见 [版本与发布](../README.md#版本与发布) 和 [Desktop 工作流](../.github/workflows/desktop.yml)。

手动构建和标签构建按架构输出 macOS 镜像。启动与重开测试只运行构建机的原生架构。`package.mjs` 总是写入 `build/ucm.app`，因此先把验收过的应用封装成 DMG，再复用前端产物交叉编译。两份应用分别用 `lipo -archs` 核对唯一架构（`arm64` 对应 Apple 芯片，Go 的 `amd64` 对应 Intel 的 `x86_64` 和文件名中的 `x64`），用 `codesign --verify --strict` 校验签名，再用 `hdiutil verify` 校验各自的镜像。发布前检查两份 DMG 和 Windows ZIP 均非空，按最终文件名生成三条 SHA-256 校验记录。

## 状态和分组

[列表筛选](../frontend/src/LibraryBrowser.vue)用成功返回的页码、来源、状态和关键词标识[漫画列表](../frontend/src/MangaList.vue)。条件变化后重建列表以显示首条结果，输入中、查询失败和原条件刷新不重置滚动。进入目录树前记录列表滚动位置，返回时等列表渲染后恢复。换页、条件变化或切换标签时清除记录。切换标签时先隐藏旧列表，失败可重试。列表错误只在列表视图显示。验证见[浏览测试](../frontend/src/browse.test.ts)。

**判断是否进入全库打包，先看 `manga.target_folder`。** [`allPackGIDs`](../internal/library/pack_batch.go) 选取目标分组非 `NULL` 且非 `_unknown` 的记录，不按 `status` 筛选。实际写包还需要有效的候选路径、可用内容和明确的文件归属。

| 操作 | 整理状态 | 目标分组及入库路径 |
| --- | --- | --- |
| 首次从 EhViewer 下载目录建档或确认导入本地新书 | 待整理 `pending` | 无分组、无入库路径。即使已有作者标签或建议分组也一样 |
| 待整理时按标签或目录移动 | 仍为 `pending` | 写入目标分组，已可进入全库打包 |
| 自动整理但找不到分组 | 已整理 `organized` | 写入 `_unknown`，不能打包 |
| 打包提交成功或扫描核验通过并登记 | 已入库 `packed` | `packed_path` 记录相对所属书库的路径 |
| 已入库作品的目标路径或包内描述需要更新 | 退回 `organized` | 保留原 `packed_path`，界面提示待重打 |
| 成功移除当前 CBZ | `packed` 退回 `organized`，其他状态不变 | 释放入库路径，保留分组和整理资料。仍有来源时，全库打包可能重新生成该包 |

编辑可设置 `pending`、`organized`、`error`（有错误）。[`SaveManga`](../internal/library/edit.go) 忽略表单传回的 `packed`。对原先已入库的作品，`MarkChanged` 比较修改前后的候选路径和 ComicInfo 字节，输出有变化时调用 `MarkStale`。系列变更还有[单独的回退规则](#整理和系列)。

**目录树与数据库的差别**　[`readTree`](../internal/library/tree.go) 把 `pending` 放在「待整理」节点下。其他状态缺少分组时，树可以按标签推算显示目录，计算结果不会写回 `target_folder`。

验证见 [TestPackAllGroupedRegardlessOfStatus](../internal/library/pack_batch_test.go)、[TestMoveToFolderOnlyChangesPlacement](../internal/library/organize_test.go) 和 [TestEditStatusCannotGrantPackedOrWriteToReadOnly](../internal/library/edit_test.go)。

## 扫描和建档

通过[漫画来源](../frontend/src/MangaSources.vue)添加待整理的原件。本地目录按工作库保存，可添加多个。EhViewer 下载目录和可选的导出库通过 `Configure(save)` 保存到桌面设置，沿用当前工作库、书库、翻译路径及网络设置，只支持一个下载目录。

[主界面](../frontend/src/App.vue)在打开可写工作库或保存设置后读取路径。工作库保存整理进度，目标目录（`kavita_library`）存放打包后的 CBZ。未设置目标时可扫描、编辑和分组，单本、目录和全库打包及从 CBZ 恢复均不可用。已有 CBZ 可通过目标书库扫描恢复，条件见[打包和恢复](#打包和恢复)。

| 界面入口 | Go 方法 | 读取范围和工作库变化 |
| --- | --- | --- |
| 漫画来源 → 本地目录 → 扫描预览 | [`StartLocalPreview`、`LocalPreviewResult`、`StartLocalApply`](../internal/library/local_tasks.go) | 后台预览图片目录和 ZIP，按任务编号读取候选。确认时后台重扫并[复核预览、整批提交勾选项](../internal/library/local_apply.go) |
| 漫画来源 → 扫描 EhViewer | [`StartScan`](../internal/library/scan.go) | 同步下载源和可选的导出库。维持同一书库的已入库状态时只查路径、ZIP 结构和根级 `ComicInfo.xml`。恢复已入库状态仍需完整核验 |
| 更多工具 → EhViewer 深度校验 | [`StartDeepScan`](../internal/library/scan.go) | 同样同步下载源。对路径和 XML 匹配的包逐项校验 CRC，计算内容指纹并与已有记录比较 |
| 更多工具 → 从 CBZ 恢复 | [`StartTargetScan`](../internal/library/target_scan.go) | 独立递归盘点 CBZ，复扫也完整核验。可重建或补录工作库，保留已有整理资料，不同步下载记录、不清理作品、不改写 CBZ |

入口验证见[首次添加与复扫](../frontend/src/LocalSources.test.ts)、[工作库设置](../frontend/src/Settings.test.ts)、[恢复与目标切换](../frontend/src/TargetScan.test.ts)和[任务与切库草稿](../frontend/src/tasks.test.ts)。

### 本地来源首扫和复扫

需求背景见[本地来源 #33](https://github.com/ulleo/ucm/issues/33)。

1. [来源设置](../internal/library/local_sources.go)按来源 ID 保存根目录和规则。[扫描](../internal/local/scan.go)默认每层图片一本、每个含图 ZIP 一本。导入前可合并目录图片，ZIP 仍单列。已导入作品不能改为合并或拆分。单本忽略按相对路径和图片内容生效，目录忽略跳过整棵子树。
2. [预览](../frontend/src/LocalScan.vue)可修正资料。自动识别优先取[原件 XML](../internal/local/metadata.go)，缺项参考规则和原件名称。确认导入新书时生成 `local:<UUID>`，不沿用外来编号，不分组或加入系列。已有作品仅在勾选「重用资料规则」时重新应用，保留手改字段和单本标签排除记录。
3. 按来源 ID 和相对路径定位原件，按页序比较图片内容。预览筛选同时查找已确定的 `gid` 和 `matches` 中的候选编号，方便定位重复项与接回冲突。换图默认跳过。接受替换保留编号和整理结果，已入库的退回待重打。另建新书会解除旧记录的来源关联，保留旧记录与旧包。
4. 仅在可靠扫描范围内确认原件缺失且无入库登记时可勾选清理。停用保留全部记录。[移除来源](../internal/library/local_books.go)按 `packed_path` 统计去留，确认后仅删除无登记的关联作品，有登记的解除来源关联。两种操作都保留原件和 CBZ。

**进度和预览的有效期**　`local_preview` 和 `local_apply` 共用[任务栏](../frontend/src/TaskBar.vue)。[扫描进度](../internal/local/progress.go)以根层可扫描的子目录和 ZIP 各一项、根层散图合计一项计数。根层整树合并时按一项计算。无需为统计再遍历原件。工作库比对阶段总量未知，确认写入时按所选项计数。

进度事件只携带摘要。最近成功的预览留在当前服务内存中，标记任务已读不消费候选。重载窗口后「漫画来源」用 `PendingLocalPreview` 取回任务和来源编号，切库或退出后不会恢复。点「查看预览」才由[预览弹窗](../frontend/src/LocalPreviewDialog.vue)按任务编号取回候选。后台确认失败时，原窗口保留勾选和资料修改，重载窗口后只能恢复原始候选。同步的 `PreviewLocal` 和 `ApplyLocal` 始终完整读取原件。

「漫画来源」切换子页和「扫描预览」加载完成时，焦点移到标题。静态标题用 `outline-none!` 覆盖全局 `:focus-visible` 样式。用键盘打开弹窗，确认标题没有外框，按 Tab 后首个可用控件仍显示焦点框。

关闭预览前由 [LocalScan](../frontend/src/LocalScan.vue) 统一处理按钮和弹窗的取消事件。清理确认先退回选择。退出时检查所有页的勾选、处理方式、接回编号、单本修正和批量设置，仍有改动才询问是否放弃，避免误关后恢复默认勾选。筛选和翻页不算改动。

**确认时复用哈希**　[后台预览任务](../internal/library/local_tasks.go)只在内存中保留本次[文件状态与摘要](../internal/local/cache.go)。工作库、来源、根目录身份和预览令牌匹配，且整批只导入或忽略新书和重复项时，才允许复用。换版另建新书会解除旧记录的关联，也要整批完整复核。成功提交后释放缓存，重试仍基于原预览。确认时始终重新枚举目录、读取资料和规则、比对工作库、重建重复与接回候选。任一影响预览的变化都会使整批确认失效。

- [文件版本](../internal/local/version.go)取自已打开的文件。核对卷、文件编号、大小、模式、修改及状态变更时间。预览读取前后必须一致，两个时间均早于预览开始的那一秒。网络卷、无法辨认的卷、状态不完整或时间过近时重读。文件系统若隐瞒全部变化，快速复核可能漏判，打包始终独立核验。
- 散图按文件复用摘要，重新按页序和输出名称组合指纹。ZIP 还要按原始顺序核对完整条目清单，变化或存疑时重新读取整包图片。进度中「已读」和「复用」分别统计。每次实际读取一页只算一次内容摘要，[按原格式](../internal/cbz/payload.go)分别生成图片内容和包含输出名的两种指纹。

验证见 [单页与整包复核](../internal/local/cache_test.go)、[预览缓存的使用条件](../internal/library/local_cache_test.go)、[扫描进度](../internal/local/progress_test.go)、[后台预览与确认](../internal/library/local_tasks_test.go)、[候选与规则](../internal/library/local_ingest_test.go)、[复扫与确认](../internal/library/local_scan_test.go) 和 [来源管理界面](../frontend/src/LocalSources.test.ts)。

### EhViewer 首扫和复扫

1. [`scanFolders` 和 `skipConflicts`](../internal/library/scan.go) 只看形如 `数字-标题` 的直接子目录。例如 `123-山间的风/` 对应 `gid=ehv:123`。同一 GID 出现多个目录时整组跳过，连该本的状态核对和清理也跳过。
2. [`loadExport`](../internal/library/export.go) 只读查询 `DOWNLOADS` 和 `Gallery_Tags`。导出库未配置或不存在时可继续。文件存在但无法正常读取时扫描失败，避免错误清理。
3. [`importGallery`](../internal/library/scan.go) 按 GID 建档。新书写入原始标题、`source_path`、待整理状态与时间戳。优先取导出库的非空标题，缺少时用目录名去掉编号前缀。扫描不会分组、创建系列或填写章节。
4. 已有记录缺少导出资料时只更新变化的来源路径。有下载记录时可同步令牌、分类、非空原始标题、日文标题和语言，并补齐缺少的标签。保留整理后标题、子标题、备注、目标分组和系列关系。空 `source_path` 的记录单独走[接回原件](#接回原件)，当次跳过导出资料同步。

**哪些记录会消失？** 离线扫描和深度校验的 [`reconcile`](../internal/library/reconcile.go) 跳过本地漫画。原先登记了来源路径、现确认该路径不存在，且当前没有登记包或同一书库中的登记包也确认缺失，才清理作品及其标签、系列关联。空来源路径不算丢源。书库不可访问或登记书库不同都不能证明旧包已丢失。

**哪些书会核验 CBZ？** 清理判断之后，`reconcile` 只核验 `packed` 和 `organized`。没有登记路径时省去读取标签、系列和生成 XML 的步骤，异常的 `packed` 仍会回退。旧库触发器可能在核对前一本时改动后一本的路径，有触发器且书库可用时仍逐本重读。即使留有路径，`pending` 和 `error` 也会跳过核验。接回原件另行比对内容，离线扫描也可能读完整个包。

验证见 [下载源扫描与清理](../internal/library/scan_test.go)、[目标书库复扫和冲突保护](../internal/library/target_scan_test.go) 和 [目标扫描界面](../frontend/src/TargetScan.test.ts)。

## 标签和编辑

同一个 `artist:示例作者` 可以在甲书上手动添加，在乙书上由扫描补入。两本书共享词条和译名，各自保留关联来源。[表结构](../internal/library/schema.go) 中有两个不同的字段。

- **`tag_definitions.source`** 记录词条的创建来源。全库按 `(namespace, name)` 唯一，`display_name` 是共享译名。复用已有词条时保留原来源。
- **`tags.origin`** 记录这本漫画与词条的关联来源。网络刷新按此字段保护 `manual`。作者 `artist`、社团 `group`、角色扮演者 `cosplayer` 都能参与分组。社团标签与目标分组是两个字段。

| 写入入口 | 新词条 `source` | 新关联 `origin` | 已有关联如何处理 |
| --- | --- | --- | --- |
| [EhViewer 扫描](../internal/library/scan.go) | `ehtagtranslation` | `ehviewer` | 只补缺，保留同键关联。手动删掉的导出标签可能在复扫时补回 |
| [本地导入与重用规则](../internal/library/local_metadata.go) | 自动为 `local`，手动新增为 `user` | `local` 或 `manual` | 只更新本地自动关联。手动删除的标签按作品排除，主动加回后解除排除 |
| [详情手动添加](../internal/library/edit.go) | `user` | `manual` | 按命名空间和原名去重，保留未修改的关联 |
| [ExHentai 网络刷新](../internal/library/fetch.go) | `ehtagtranslation` | `exhentai` | 保留手动标签。其余按网页结果增删，同键自动标签改为 `exhentai` |
| [从 CBZ 新建记录](../internal/library/target_description.go) | `cbz` | `NULL` | 从 XML 的 `Tags` 恢复词条，无法恢复原来的手动标记 |
| [同步标签翻译](../internal/library/translations.go) | `ehtagtranslation` | 无 | 按 `namespace:name` 更新共享译名，不给漫画新增标签 |

**编辑顺序**　[详情面板](../frontend/src/MangaDetail.vue) 进入编辑时回到顶部，聚焦封面旁的整理后标题，常用标签排在其余资料之前。重开已有草稿时不抢焦点，浏览时仍优先展示目标分组。列表按 GID 读取现有编辑会话的 `hasDraft`，标出未保存的资料、未添加的标签输入和待更新的章节，不为列表行创建编辑器。

**保存时点**　[详情编辑器](../frontend/src/editor.ts) 把资料和标签增删放入草稿。保存时以 `original_tags` 为基准合并修改，避免覆盖后台新加的标签。省略 `tags` 时不改关联。已保存标签切换手动或自动时立即调用 `SetTagManual`，取消手动时本地漫画写入 `local`，其余写入 `NULL`，放弃草稿不会撤销这次切换。

**批量设置**　[目录树](../frontend/src/DirectoryPanel.vue)把勾选的 GID 交给 [`BatchSetTags`](../internal/library/batch_tags.go) 去重后整批写入。[扫描预览](../frontend/src/LocalScan.vue)只为筛选内已勾选的导入和重用项暂存操作，确认时在同一事务内先应用单本修正，再按顺序执行批量设置。两处均按命名空间追加或替换，语言和分类分别补空或覆盖，未填的字段不动。验证见[目录批量设置](../internal/library/batch_tags_test.go)和[本地扫描批量设置](../internal/library/local_batch_tags_test.go)。

**查找**　[列表搜索](../internal/library/list.go) 支持标题、GID、标签原名和译名。点击标签调用 `SearchByTag`，精确匹配命名空间和原名。选定来源类型或具体本地来源时调用 `SearchSource`，可叠加状态和精确标签。导出库的 `FEMALE`、`MALE`、`MISC`、`MIXED`、`OTHER` 列统一[映射](../internal/library/export.go)到 `tag`，网页刷新则保留[网页分类](../internal/library/website.go)。同名但命名空间不同的标签不会互相命中。

**联网刷新**　全库补全调用 `StartFetchTags(nil)`，只选没有任何标签的 EhViewer 作品。传入 GID 列表会刷新指定的 EhViewer 作品，跳过本地漫画，空列表不处理任何作品。联网需要导出记录、令牌和网络凭据。[`saveGallery`](../internal/library/fetch.go) 同时用网页非空标题更新原标题和日文标题，保留整理后标题，按打包输出变化判断是否待重打。

**译名与入库状态**　[`FormatTag`](../internal/cbz/book.go) 生成 `namespace:name` 或 `译名(namespace:name)`。译名同步只让实际输出变化的关联作品退回待重打。仅切换关联来源不改变包内描述。

验证见 [草稿与标签合并](../internal/library/edit_test.go)、[翻译同步](../internal/library/tags_test.go)、[网络刷新](../internal/library/fetch_test.go) 和 [前端编辑](../frontend/src/edit.test.ts)。

## 整理和系列

### 分组和批量范围

[`Organize` 和 `StartOrganize`](../internal/library/organize.go) 使用已保存的资料。仅当 `final_title` 为空时才生成整理后标题，优先采用日文标题，回退到原标题，清理首尾的标记和多余空白。分组由 `suggestedFolder` 按以下顺序确定。

1. 本地漫画有建议分组时，优先沿用已有有效分组，未分组才采用建议值。
2. 多个候选标签且已有有效分组时，沿用原分组。
3. 否则，任一候选类别下有多个标签时，使用「多作者」。
4. 其余按作者、社团、角色扮演者依次选取。有译名时目录名采用 `译名 (原名)`，没有候选时为 `_unknown`。

在[详情整理面板](../frontend/src/OrganizeManga.vue)中，`MoveToTag` 只接受本书已有的分组候选标签。按目录移动调用 `MoveManga` 指定目标分组。两者都不搬动下载源，也不代替自动整理生成标题。

在[目录面板](../frontend/src/DirectoryPanel.vue)中，作品按 GID 去重。整理和识别系列优先处理勾选项，无勾选时处理整目录。刷新目录标签处理整个目录中的 EhViewer 漫画，打包整个目录处理所有作品。目录树搜索和状态筛选只改变显示范围。

可写时，目录面板把整目录操作、独立滚动的勾选清单和底部批量操作分开。部分勾选时可以直接全选或清除。选择栏提供键盘跳转，焦点移到底部后再按 Tab 即可选用操作。勾选数组按操作顺序提交，全选按目录顺序，取消后重选排到末尾。每次选择变化只构建一次 GID 集合，供各行判断勾选状态，避免全选时逐行遍历勾选数组。见[目录勾选和批量标签测试](../frontend/src/directoryTags.test.ts)。

### 系列归属与章序

- [本地系列识别](../internal/library/local_detect.go)优先采用原始系列和卷章，缺项再参考标题和路径。整卷可按章处理，卷内分章时将卷号并入系列名。合包可识别为范围，特典保留编号。见[卷章与特典测试](../internal/library/local_detect_test.go)。
- [系列识别](../internal/library/detect.go) 按目标分组生成预览，跳过已在系列中的作品。跨目录系列不参与自动匹配。[系列名](../internal/library/detect_title.go) 忽略大小写和空白后，只要一方是另一方的前缀即可成为候选。多个候选时需指定具体系列或改名新建。`ApplyDetectedSeries` 会复核预览，预览失效时整批拒绝。
- [系列目录](../internal/library/series.go) 由成员实际分组决定，只有空系列使用 `series.target_folder`。一本漫画可加入多个系列，打包按 `manga_series.sort_order, series_id` 取第一条。界面按章序展示不改变该选择。
- [系列详情](../frontend/src/SeriesPanel.vue)按全系列章序取首本封面。只读工作库按本目录成员显示本数和已入库数，用[目录树](../internal/library/tree.go)的 `cover_gid` 定位全系列首本，包含其他目录和待整理成员。树中只传编号，打开详情才[读取封面](../internal/library/cover.go)。
- [成员关系](../internal/library/series_members.go) 按作品和系列保存。单章 `1`、范围 `2-3` 均存为 `chapter` 字符串。特典标志 `manga.is_special` 属于作品，编号 `4` 输出为 `SP04`。退出最后一个系列才自动清除此标志。
- [界面改章](../frontend/src/series.ts)只提交作品编号和章节，保留 `manga_series.sort_order`。章号参与详情展示和连读排序。章节实际变化、增删成员关系、系列改名会让相关的已入库作品待重打。仅改排序时，打包选中的系列发生变化才回退。移出成员或删除系列会保留作品和原 CBZ。

验证见 [自动整理与移动](../internal/library/organize_test.go)、[预览失效与同名候选](../internal/library/detect_test.go)、[系列成员变更](../internal/library/series_test.go) 和 [界面章序与草稿](../frontend/src/series.test.ts)。

## 浏览漫画

操作见[独立窗口浏览漫画](../README.md#独立窗口浏览漫画)。关于选书、来源和章序的取舍见[阅读与整理](agents/domain.md#阅读与整理)。

### 打开与跨章

1. 单本与系列详情共用[封面按钮](../frontend/src/MangaCover.vue)。[目录树](../frontend/src/tree.ts)保留用户选中的系列编号，点击封面或占位图时将它和 GID 传给 `OpenReader`。系列封面取全系列首本，即使只读库的当前分支只显示部分成员。
2. [ReadingOrder](../internal/library/reader_series.go)在打开时记录全系列的 GID 和书名。未指定系列时采用打包的首条归属。指定的归属失效或旧库缺少系列表时按单本阅读。[章序比较](../internal/library/chapters.go)将旧库的空字符串和 `NULL` 都视为未编号。
3. [桌面窗口](../reader.go)复用同一窗口。[前端入口](../frontend/src/main.ts)根据 `?reader` 加载[窗口组件](../frontend/src/ReaderWindow.vue)，先订阅 `ucm:reader-changed` 再调用 `CurrentBook`。跨章时 `Adjacent` 校验当前会话和方向，只打开相邻一本。成功后释放原书，失败时保留原页供重试。重新点封面或切库会使未完成的换章请求失效。

### 按页读取

- [OpenBook](../internal/library/reader.go)与[封面](../internal/library/cover.go)共享来源定位和 CBZ 归属校验。释放数据库快照后再建[页索引](../internal/local/reader.go)。目录与 ZIP 按原件范围和自然序枚举当前图片，CBZ 保留包内顺序。浏览不逐页比对导入指纹，单页损坏不切换来源。
- [页面请求](../frontend/src/reader.ts)通过 Wails 内置资源处理器读取 `GET /reader-pages/{会话编号}/{页码}`。仅接受当前会话和从 1 开始的有效页码，换书、关窗或切库后旧地址失效。[预览](../internal/pagecodec/preview.go)和封面共用两路解码，每页最多 24 MiB 和 2400 万像素。静图返回 JPEG，阅读长边最多 3840 像素，封面最多 480 像素。静态 WebP 由 `x/image/webp.Decode` 在解码像素前核对 VP8X 画布和 VP8、VP8L 实际尺寸，[动态 WebP](../internal/pagecodec/preview_webp.go)逐帧核对。
- GIF、APNG 和动态 WebP 在结构、长边及[动画开销](../internal/pagecodec/animation.go)检查通过后返回原字节。[ReaderImage](../frontend/src/ReaderImage.vue)预读静图时可提前解码，预读动图只保留 Blob。仅在当前页创建动图 URL，离页释放，翻回重新播放。WebView 播放失败时请求 `?still=1`。后端用 `X-Ucm-First-Frame: 1` 标记静态首帧，前端显示原因。未能安全取得首帧则按坏页处理。
- [单页阅读组件](../frontend/src/MangaReader.vue)在当前页加载成功后预读相邻页，拖动进度条只预览页码，松手才跳页。换章回到第 1 页，保留工具栏的隐藏状态，并阻止按键重复和触控板惯性跳过首页。页码常显、页码位置和进度条位置保存在 `localStorage`，存储不可用时仍可在当前窗口调整。

### 阅读回归验证

[阅读窗口](../frontend/src/ReaderWindow.vue)将按钮上的回车交给原生按钮处理，拦截长按的重复事件。其他位置的回车仍切换全屏。坏页时可用键盘选择重试或跳过。

| 核对行为 | 测试入口 |
| --- | --- |
| 单本与系列封面、只读库跨目录首本、多系列归属和旧库空章号 | [详情与目录树](../frontend/src/browse.test.ts)、[连读章序](../internal/library/reader_series_test.go) |
| 目录边界、ZIP 与 CBZ 页序、按需校验、坏页保留位置和文件归属 | [页索引](../internal/local/reader_test.go)、[来源选择](../internal/library/reader_test.go) |
| 过期地址、换章失败、切库和重复打开 | [会话与资源](../reader_test.go)、[窗口事件](../frontend/src/ReaderWindow.test.ts) |
| 动画在原件和 CBZ 间的格式变化、首帧合成、播放限制和翻回重播 | [预览测试](../internal/pagecodec/preview_test.go)、[阅读来源](../internal/library/reader_test.go)、[动图预读与回退](../frontend/src/MangaReader.test.ts) |
| 两侧单击、横划、跨章首页、跳页、工具栏显隐和四种位置组合 | [翻页与阅读设置](../frontend/src/MangaReader.test.ts) |

## 打包和恢复

### 从整理记录到 CBZ

| 阶段 | 规则 | 实现入口 |
| --- | --- | --- |
| 生成路径和描述 | 单本通常为 `分组/标题.cbz`，系列有章号时如 `作者/四季/2-3.cbz`。同名可追加 GID，已登记的带编号路径仍符合规则时优先沿用 | [`cbz.Load`](../internal/cbz/book.go)、[`chooseArchive`](../internal/library/pack_target.go) |
| EhViewer 内容 | 按自然顺序读取作品目录顶层非隐藏普通文件，含附件。跳过子目录、文件符号链接和任意大小写的根级 `ComicInfo.xml`，在根目录生成一份新描述 | [`sourceFiles` 和 `writePayload`](../internal/library/pack_archive.go) |
| 本地来源内容 | 只收录图片并生成一份根级描述。跨目录时根层在前，按目录和文件名自然排序后统一编号。按页序核对已确认的图片内容，另行核对旧包登记的内容指纹，拒绝写入未确认的新图 | [页序](../internal/local/pages.go)、[本地打包](../internal/library/local_pack.go) |
| 缺源重建 | 来源不存在或没有可用图片时，可从当前书库能核实归属的旧包重建。保留页名、内容、顺序及原件指纹，校验旧包并更新描述。跳过转码，避免用残留附件替换唯一存本 | [旧件归属](../internal/library/pack_target.go)、[重建测试](../internal/library/pack_rebuild_test.go) |
| 写入与提交 | 同步临时包后复查整理记录、目录、旧件和占用。发布新包，提交路径、书库归属、内容指纹和状态，复核通过后才清理旧件。失败时保留或恢复可用副本 | [`finish`](../internal/library/pack.go)、[提交](../internal/library/pack_catalog.go)、[失败恢复](../internal/library/pack_publish.go) |
| 移除当前包 | `PrepareRemoval` 展示上次登记的文件及风险，`RemoveArchive` 再次核对确认信息。优先使用系统回收，明确不支持时才单独确认永久删除 | [移除流程](../internal/library/remove.go)、[换版测试](../internal/library/remove_version_test.go) |

### 校验能证明什么

- [`VerifyMetadata`](../internal/cbz/verify.go) 检查登记路径、ZIP 结构、唯一的根级 `ComicInfo.xml` 和至少一个其他普通文件。描述与工作库生成结果逐字节比较。批量打包跳过已入库作品前通过 [`verifyForPacking`](../internal/library/archive_check.go) 额外核对 CRC 和已登记的内容指纹。旧 EhViewer 包允许尚未登记指纹。
- [内容指纹](../internal/cbz/payload.go) 依据普通文件名、内容和顺序计算，忽略目录条目、根级 `ComicInfo.xml`、压缩方式和时间戳。其他 XML 按附件处理。日常打包用 `EhViewerFingerprint` 核验所有普通文件，允许在仅有附件的旧包上补齐图片，原件只剩附件时仍保留旧包中的图片。[完整扫描核验](../internal/library/archive_check.go) 发现指纹与上次记录不同时，保护存疑路径。已入库状态、CRC 和包内指纹都不能单独证明原件已收齐或图片可解码。
- [`SetOrigin` 和 `CheckOrigin`](../internal/cbz/origin.go)用 ZIP 注释 `ucm:webp:1:` 保存原件指纹及校验和。校验和覆盖原件指纹、成品指纹和描述，工作库登记前两者的组合摘要，元数据另核对。更新描述时重新计算注释。旧包没有这项注释时沿用原校验。校验和不提供数字签名，空库无法识别连同校验和一起重新生成的伪造包。
- [目标书库盘点](../internal/library/target_inventory.go) 先查路径和 GID 冲突，再逐包核验。[新建记录](../internal/library/target_description.go) 要求规范的目录层级、`ComicInfo.xml` 中唯一的 `ehv:数字` 或 `local:UUID` 编号，以及可还原的路径和描述。EhViewer 包调用 `PayloadFingerprint`，额外要求至少一个文件具有受支持的图片扩展名。[本地包](../internal/local/archive.go)除描述外只允许根级图片，检查重名和页序。核验通过才登记为已入库。
- [目标复扫](../internal/library/target_scan.go) 确认缺包时保留路径并让已入库作品待重打。目录不可访问时单列未核验。自动跟随分组移动要求同库完整盘点、旧位置已空、内容指纹一致、分组以下的相对路径不变，且没有多系列或待重打的分组冲突。
- [描述读取](../internal/library/target_description.go)遇到错误时保留首个错误，继续读取其余根级描述中的编号供盘点查重。每份描述仍要求普通文件、最多 8 MiB 且 CRC 正确。多份或损坏的描述不能用于登记。见[描述顺序与重复编号测试](../internal/library/target_scan_test.go)。

### 接回原件

从目标 CBZ 恢复的新记录以空 `source_path` 表示尚未关联原件。[本地来源预览](../internal/library/local_scan.go)按图片内容和顺序匹配无源记录或本次确认缺失的原件。双向唯一时预选接回或更新位置，有歧义时需手选。见[本地打包和恢复测试](../internal/library/local_pack_test.go)。

扫描 EhViewer 下载源时，[`reconnectSource`](../internal/library/source_match.go) 只在同 GID 来源唯一、登记包归属明确、图片和附件的名称、内容及顺序与原件指纹一致时自动接回。两类来源都优先用转码前的指纹，旧包才从包内文件计算原件指纹。

有差异的候选通过[核对原件对话框](../frontend/src/SourceCandidates.vue)确认。`ConfirmSource` 要求候选仍在最近的任务结果中，重新检查来源唯一性、路径和指纹。确认只补来源，不改整理状态或现有包。若要用新来源更新已入库的包，可单本重打。[批量打包](../internal/library/pack_catalog.go)仍会跳过核验通过的已入库作品。

验证见 [路径与 XML](../internal/cbz/book_test.go)、[写入回滚](../internal/library/pack_faults_test.go)、[接回原件](../internal/library/source_match_test.go) 和 [整库恢复验收](../acceptance/target_scan_test.go)。

## WebP 转换

### 日常打包与编码

[设置](../frontend/src/Settings.vue)将「转换图片为 WebP」映射到 `!paths.disable_webp`，缺省开启。[`Configure`](../internal/library/setup.go)在保存当前工作库设置时接受变更，换库沿用已有偏好。单本、目录和全库打包共用 [`writePage`](../internal/library/webp_page.go)。按[图片后缀](../internal/cbz/payload.go)确定收录范围，再按[编码特征](../internal/pagecodec/format.go)识别真实格式。只给图片从 1 起补零编号。已有 WebP 和超过 64 MiB 的页流式复制，其他页调用 [`pagecodec.Convert`](../internal/pagecodec/convert.go)。完整读入但无法转码的页保留原字节，警告经 `PackResult.Skipped` 或任务结果返回。

正文为空、读取不全、解码器检出截断、ZIP 条目或 PNG/APNG 数据块校验失败会让该本失败。遇到尺寸、颜色或动画时长等限制时，[`CopyPNG`](../internal/pagecodec/png.go) 逐块核对 CRC，检查图像数据、动画帧数和结束块。超过 64 MiB 的 PNG/APNG 边复制边校验，只用 32 KiB 缓冲区，无需解码像素。已有 WebP 在复制和[旧包盘点](../internal/library/webp_archive.go)时都检查 RIFF 声明长度。声明长度超出实际大小时，规范编号的旧包也会列为异常。见[回退测试](../internal/pagecodec/convert_test.go)、[动画测试](../internal/pagecodec/png_test.go)和[损坏页测试](../internal/library/webp_batch_test.go)。

[桌面构建](../package.mjs)和开发启动都使用 `nodynamic`，编解码器随程序离线交付。[编码](../internal/pagecodec/webp.go)采用质量 90、Method 0。JPEG 和支持的 [AVIF、HEIC/HEIF、JXL 静图](../internal/pagecodec/modern.go)使用有损模式，其余可转码的输入使用无损模式。[元数据处理](../internal/pagecodec/metadata.go)应用方向并保留支持的 RGB ICC 配置。GIF、APNG [逐帧合成](../internal/pagecodec/animation.go)，写入完整画布、毫秒时长和播放次数。无法精确表示的时长、无法可靠保留的多帧或色彩格式会回退。

[GIF 合成](../internal/pagecodec/gif.go)跟踪首帧及清屏后可能露出的背景区域，恢复上一帧时保留原区域。图形控制扩展只作用于下一帧，无此扩展的帧按默认方式保留画面。对应帧未声明透明索引且背景未被不透明像素完全覆盖时保留原 GIF。用 [TestGIFBackground](../internal/pagecodec/convert_test.go) 验证局部首帧、清屏、恢复、完整覆盖与透明索引。

转码边长最多 16383 像素，画布像素数上限取物理内存字节数除以 `6 × 112` 与 `32 × 1024²` 的较小值，内存未知时取 `8 × 1024²`。大图、动画或 `GOMAXPROCS < 4` 时独占编码，其他情况可由两路打包并行。动画转码和播放均最多 1024 帧，画布面积乘以帧数最多 `64 × 1024²` 像素。阅读端的单页限制单独生效。

### 旧包转换与还原

[选择与确认](../frontend/src/WebPDialog.vue)通过 [WebP 调用](../frontend/src/webp.ts)传递盘点任务编号和明确勾选的 GID。首次加载盘点结果、进入或退出确认页时，焦点移到静态标题。标题用 `outline-none!` 隐藏外框，按 Tab 后首个可用控件仍显示焦点框。[任务栏](../frontend/src/TaskBar.vue)从事件和快照显示进度、警告和统计。

旧包盘点和转换按阅读器与封面共用的 [`ArchiveImage`](../internal/local/reader.go) 判定正文页。EhViewer 旧包中的隐藏文件、`__MACOSX` 目录内文件和路径含 `..` 分量的文件即使带图片后缀，也只按附件原名原样复制，不占页码。见[附件与页序测试](../internal/library/webp_attachments_test.go)。

| 阶段 | 读取与提交边界 |
| --- | --- |
| [盘点](../internal/library/webp_inventory.go) | 先查目标书库冲突，再逐本核对当前库已入库作品的归属、路径、描述、CRC 和内容。缺少成品指纹时只兼容旧 EhViewer 包。记录整包校验和，连重新压缩也会使确认失效。最近一次成功盘点只留在服务内存，切库或退出后重扫 |
| [试转与正式转换](../internal/library/webp_batch.go) | 重验所选包，按[原包页序](../internal/library/webp_archive.go)转换。试转在系统临时目录生成并清理结果。正式转换在原包旁准备临时文件，有变化才核验、按需备份并通过 `finish` 逐本提交。发布前再次核对旧包、临时包和备份或免备份条件 |
| [备份](../internal/library/webp_backup.go) | 核对实际原件和包内内容，证据不足就先独立复制旧包并校验。记住备份根目录前重新解析设置目录，[防止设置覆盖工作库或写入当前及历史来源、书库和备份目录](../internal/library/webp_backup_test.go)。`.ucm-webp-backups` 标记专用目录。以 `.cbz.bak` 隔离副本，在提交登记的同一事务中保存还原依据 |
| [还原](../internal/library/webp_restore.go) | 校验备份、转换后的整包、GID、目标书库、相对路径和工作库记录版本。复核临时副本后按同一发布流程恢复旧包及其指纹，保留备份 |

切换标签的手动保护或调整系列排序时，`manga.updated_at` 和 ComicInfo 可能都不变。备份登记还会按本书 GID 记录标签来源和各系列的排序值，分别按关联 ID 和系列 ID 排列。还原前和发布事务中都要复核这些值。见[还原冲突与复扫测试](../internal/library/webp_restore_test.go)。

[`commitArchive`](../internal/library/pack_catalog.go) 在 WebP 转换和还原事务首次写入前读取本地作品已确认的原件指纹。缺少指纹时才从转换前的正式包或还原临时包补存已核验的原件指纹，避免覆盖用户确认的新版。补存后立即读回核对，防止触发器跳过补存却写入其他记录，使总写入行数仍符合预期。补存和备份登记各计一次预期写入，避免每备份一本就重读全库路径。

触发器额外写入时，提交前用 [`cbz.Load`](../internal/cbz/book.go) 重读本书的来源路径、入库状态与路径、系列数、候选路径和 ComicInfo，逐项比对替换前的记录。所属书库、本地原件指纹、成品指纹和新增备份登记也须符合预期。不符时回滚并停止，见[转换与还原故障测试](../internal/library/webp_batch_test.go)。其他作品的路径占用仍由原有的目录缓存刷新处理。

试转和转换开始时复用[书库盘点](../internal/library/target_inventory.go)，遍历每项前检查停止请求。重扫中止时丢弃不完整的冲突索引，保留所选总数，不保存备份目录。开始逐本转换后在两本之间响应停止。单本损坏或独立备份失败时保留旧包并继续，书库或备份盘离线、设备不可用、磁盘空间或配额不足、工作库提交失败时停止整批。

包体大小、保留原图页数和对应提示只汇总成功和跳过的作品。提交失败时报告失败原因，已写入的永久备份仍计入占用。正式操作的净节省为转换前字节数减去转换后字节数和新增备份字节数。

### 验证与样本

[《四季》WebP 验收](../acceptance/webp_test.go)用不同半透明像素标记 EhViewer、ZIP、图片目录和合并目录的页面。逐页解码后核对顺序，断开来源后验证标签编辑、试转和备份，再从正式书库恢复并接回原件，在原工作库还原旧包。[打包与指纹测试](../internal/library/webp_pack_test.go)从实际 CBZ 解码比原图更大的 WebP，逐像素核对细字和网点。另见[转换与故障测试](../internal/library/webp_batch_test.go)及[选择和确认测试](../frontend/src/WebP.test.ts)。

```sh
go test -tags production,nodynamic ./internal/pagecodec ./internal/library ./acceptance
go test -tags production,nodynamic ./internal/pagecodec -run '^$' -bench '^BenchmarkSamplePages$' -benchtime=1x -benchmem
```

在 Apple M4、Go 1.26.12 上对[合成细线、网点、渐变和动画](../internal/pagecodec/samples_test.go)各运行一次。JPEG 的 RGB PSNR 以解码后的输入为基准。分配量是累计分配，峰值内存和实际书库的体积变化需另测。

| 样本 | 输入 → 输出（字节） | 耗时 | 累计分配 | PSNR |
| --- | ---: | ---: | ---: | ---: |
| 黑白 JPEG 1200×1600 | 455838 → 204214 | 96 ms | 38 MB | 46.72 dB |
| 彩色 JPEG 1200×1600 | 480384 → 268922 | 98 ms | 62 MB | 34.99 dB |
| 黑白 PNG 1200×1600 | 36349 → 4344 | 42 ms | 181 MB | — |
| 12 帧 GIF 480×640 | 32451 → 1268 | 69 ms | 239 MB | — |
| 黑白 PNG 4096×6144 | 1015270 → 44682 | 601 ms | 2322 MB | — |

## 工作库和后台任务

[设置弹窗](../frontend/src/Settings.vue)的取消事件和页脚按钮共用返回逻辑。从切换页先退回当前工作库的设置草稿，首次选择或只读模式直接关闭。验证见[设置测试](../frontend/src/Settings.test.ts)。

**工作库与书库**　SQLite 工作库以 `manga.gid` 关联来源、标签、系列和入库记录。目标书库存放 CBZ。[`archiveRoot`](../internal/library/archive_root.go) 优先取单本登记的书库根目录，再回退到工作库的初始书库。解析 `packed_path` 时要使用所属书库。

[新建工作库](../internal/library/schema.go)和[升级导入副本](../internal/library/upgrade.go)时为 `tags(manga_gid)` 建立非唯一索引，避免扫描导入、详情和生成 ComicInfo 时按作品反复遍历所有标签。导入时参考 SQLite 查询计划复用可用索引，遇到同名对象就为新索引加序号。保留已有重复关联，读取仍按标签关联 ID 排序。直接打开或重开工作库不改表结构。验证见[新建与副本升级](../internal/library/setup_test.go)。

| 操作 | 读写边界 |
| --- | --- |
| [只读打开](../internal/library/library.go) | `Open` 只浏览整理库，不升级或替换已保存的工作库设置。拒绝存在未合并日志的数据库 |
| [从旧库导入](../internal/library/import.go) | 先制作并核验备份，再从备份恢复到新文件。只在副本上[升级](../internal/library/upgrade.go)，按 GID 核对升级前后的 `source_path` 与 `packed_path` |
| [在当前工作库保存新书库目录](../internal/library/archive_root.go) | `saveLibrarySwitch` 不打开新目录的 CBZ。登记在其他书库的已入库作品转为待重打，旧归属和路径保留。用户之后可扫描目标书库，或逐本打包重新登记 |
| [打开或导入另一工作库](../internal/library/setup.go) | 工作库或目标路径变化、存在已入库记录且书库可访问时，`activate` 可调用 `verifyLibrarySwitch` 核验异库登记。单独导入没有旧配置的数据库时保留原状态 |

写入、回滚和清理都要保护[当前与历史来源](../internal/library/sources.go)，包括 EhViewer 下载源和本地来源。通过[路径检查](../internal/safepath/)解析物理路径和别名，防止目标与来源相同或互相包含。测试仅用隔离的合成数据。

**服务调用**　[桌面入口](../main.go) 注册 `library.Service`、`library.Dialogs` 和 `main.Reader`，名称与 [Wails 绑定](../frontend/src/bridge.ts) 一致。前端从[作品操作](../frontend/src/library.ts)、[后台任务](../frontend/src/taskApi.ts)和[阅读窗口](../frontend/src/reader.ts)调用对应方法。

**事务与进度**　[前台写入](../internal/library/write.go)与[后台任务](../internal/library/tasks.go)共用写锁。任务期间其他写入和切库请求会被拒绝，浏览通过 `readSnapshot` 读取已提交数据。扫描整批提交，批量整理、网络刷新和打包逐本提交。前端[接收任务事件](../frontend/src/tasks.ts)，按任务编号和序号过滤过期消息，静默 5 秒后补查快照。正常退出等待写入完成，重开可恢复最近一次未读结果。

[任务栏](../frontend/src/TaskBar.vue)将扫描消息与计数分行，按阶段显示 `current / total`。EhViewer 扫描和深度校验先按下载目录、再按工作库记录计数。[书库盘点](../internal/library/target_inventory.go)在一次遍历中对遇到的 CBZ 单独编号，`total` 为 0 表示总数未知，遇到不可读文件也不重复编号。[目标扫描](../internal/library/target_scan.go)随后按候选文件、入库登记分别上报当前序号，两者都可能包含未通过核验的项。任务结果中的 `total` 仍为候选文件总数。验证见[目标书库扫描测试](../internal/library/target_scan_test.go)。

验证见 [切换书库](../internal/library/archive_root_test.go)、[来源保护](../internal/library/protection_test.go)、[任务中浏览](../internal/library/concurrent_test.go)、[进度与结果](../frontend/src/tasks.test.ts) 和 [工作库验收](../acceptance/workflow_test.go)。运行方式见 [README 的测试与验证](../README.md#测试与验证)。
