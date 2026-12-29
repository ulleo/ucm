# 领域文档

本仓库采用单一领域上下文。

## 领域规则与验证入口

- **工作库**是保存整理记录的 SQLite 数据库，按 `gid` 关联原件和目标 CBZ。可配置一个 EhViewer 下载源和多个本地来源，均可留空。导入时先备份原库，从备份恢复到新文件，核对路径对应关系后只升级副本。见 [工作库测试](../../internal/library/setup_test.go) 和 [导入与恢复验收](../../acceptance/workflow_test.go)。
- **标签关联**按作品查询，按关联 ID 读取。ComicInfo 的 `Tags` 按命名空间首次出现的顺序分组，组内保留读取顺序。只在新建工作库或导入副本时建立查询索引，保留旧库的重复关联和手动标记。见[标签输出测试](../../internal/cbz/book_test.go)和[工作库和后台任务](../development.md#工作库和后台任务)。
- **下载源**是 EhViewer 的只读目录，文件夹开头的数字转换为 `ehv:<数字>`。有导出库时读取其中的元数据，缺少导出库时仍可从文件夹名建档。离线扫描、深度校验和网络补全跳过本地漫画。打包只收录作品目录顶层非隐藏普通文件，含附件，已有的 `ComicInfo.xml` 由系统重新生成。见 `internal/library/scan_test.go` 和 `internal/library/protection_test.go`。
- **分组和系列**决定目标目录。未分组或 `_unknown` 的漫画不能打包。系列目录以现有成员为准，空系列使用保存的目录。跨目录系列可保留，不参与自动匹配。同目录有多个候选时必须选择具体系列或改名新建。普通章节、章节范围和特典（SP）分别处理。改章会影响显示和连读顺序，保留成员关系中的 `sort_order`。见 `internal/library/series_test.go` 和 `internal/cbz/book_test.go`。
- **状态**包括待整理（`pending`）、已整理（`organized`）、已入库（`packed`）和有错误（`error`）。待重打使用 `organized` 并保留旧路径。仅打包成功或扫描核验通过能授予已入库状态。见 `internal/library/edit_test.go` 和 `internal/library/scan_test.go`。
- **书库**中每部漫画对应一份 CBZ，根目录内含一份 `ComicInfo.xml`。路径冲突时尝试带 GID 的文件名。即使文件暂缺，数据库记录也占用原路径。重打失败应保留旧件供重试。扫描时，源已消失但旧 CBZ 仍在的作品继续保留。见 `internal/library/pack_test.go`、`internal/library/pack_rebuild_test.go` 和 `acceptance/workflow_test.go`。
- **目标书库盘点**先查重再登记。异常包中可读的编号也能证明存在冲突，不能凭另一份包的描述完整就判定它是唯一存本。见[目标书库扫描测试](../../internal/library/target_scan_test.go)。

## WebP 与原件版本

[《四季》WebP 验收](../../acceptance/webp_test.go)贯穿四种来源的日常打包、合包缺源重打、主动转换、空库恢复、接回原件和还原旧包。操作入口见[使用说明](../../README.md#打包与重打)，实现和测试见[开发速查](../development.md#webp-转换)。

- **打包与主动转换**　打包从原件生成新包时默认转换并编号。开关只影响以后从原件写入的内容，切换时保留现有包和入库状态。缺源编辑重打沿用旧页，防止改标签时改变唯一存本。主动转换始终读取已登记的包，以免误收后来换过的原件。保留章节、页序、附件和原描述。
- **完整优先**　按阅读顺序只给图片编号，避免同名页改后缀后互相覆盖。能可靠转换时即使体积变大也使用 WebP。已有 WebP 保留原字节。完整读入却无法安全转码时保留原图并警告，尤其要避免把动图压成首帧。GIF 露出未明确声明透明的背景时，不同解码器可能显示底色、黑色或透明，因此保留原 GIF。读取、归属或校验失败则停止该本。见[打包测试](../../internal/library/webp_pack_test.go)、[GIF 合成测试](../../internal/pagecodec/convert_test.go)和 [APNG 合成测试](../../internal/pagecodec/png_test.go)。
- **原件指纹与成品指纹**　转码改变页名和字节。判断换版、重复和接回时，本地来源核对转码前的图片内容和顺序，EhViewer 还核对名称及附件。验包时核对实际成品的文件名、内容和顺序。[两种指纹的对应关系](../../internal/cbz/origin.go)随正式 CBZ 保存，不含原件绝对路径。因此仅凭正式书库也可恢复工作库，旧包继续按原规则核验。
- **免备份条件**　主动替换前，只有现存原件与包内实际内容按来源规则完整一致时才免备份。仅有原件指纹匹配不足以证明能重建当前成品。缺源、换图或无法核实时先备份并校验原包。试转不提交，备份独立保留，不计入正式书库。
- **还原转换备份**　撤销单本转换依赖原工作库中记录的转换前后版本。只有备份、成品、归属和登记仍相符时才恢复文件和登记，避免覆盖后续改动。空库恢复只重建正式书库的记录，不能补回转换历史。见[备份还原与失败保护测试](../../internal/library/webp_batch_test.go)。

## 阅读与整理

- **阅读独立于整理**　为便于在副屏核对图片，阅读窗口只在主动点封面或跨章时换书。主窗口改选作品、编辑资料或调整系列都不打断当前阅读。关闭主窗口或切换工作库会结束阅读，防止沿用旧库的页面地址。阅读偏好保存在本机，翻页不向工作库写入进度，也不改变入库状态。见[阅读窗口与会话](../../reader_test.go)。
- **每册固定一个来源**　原件可列出图片时优先读原件，否则尝试已登记且归属匹配的 CBZ。封面可以单独回退，正文遇到坏页则保留页码，避免把两个版本拼在一起。浏览当前原件无需复核导入指纹，打包仍须核对已确认的图片。见[原件与登记包测试](../../internal/library/reader_test.go)。
- **动图仅在当前页播放**　封面取静态首帧，预读邻页不消耗播放次数。翻回从头播放，结束后停在本页。超过安全播放范围时尽量显示首帧并提示。阅读限制独立于打包限制，预览回退不改动图片。见[预览测试](../../internal/pagecodec/preview_test.go)和[翻页测试](../../frontend/src/MangaReader.test.ts)。
- **连读采用全系列章序**　系列封面和连读都覆盖跨目录及待整理成员。作品属于多个系列时，沿用户所选系列阅读。未指定系列时，按打包采用的 `sort_order, series_id` 选定一个系列。打开时固定章序，避免整理过程中跳章。向前或向后换章均从第 1 页开始。见[章序测试](../../internal/library/reader_series_test.go)和[阅读交互测试](../../frontend/src/MangaReader.test.ts)。

## 本地来源

[《四季》跨来源验收](../../acceptance/local_sources_test.go)从已有 EhViewer 第 1 章的旧库开始，导入第 2–3 章 ZIP、第 4 章图片目录和另一来源的特典，验证分组、加入原系列、打包、重开和接回原件。

- **来源与作品**　[来源设置](../../internal/library/local_sources.go)和[单本记录](../../internal/library/local_books.go)保存在工作库中。按来源 ID 和相对路径定位原件，换盘可改根目录。确认导入新书时生成 `local:<UUID>`，不采用外来 XML 编号。当前和历史来源都受只读保护。见[路径保护测试](../../internal/library/local_protection_test.go)。
- **识别与确认**　[本地扫描](../../internal/local/)默认每层图片一本、每个含图 ZIP 一本，导入前可合并目录图片。已导入作品不允许改为合并或拆分。[预览](../../internal/library/local_scan.go)只读，[确认](../../internal/library/local_apply.go)复核来源、原件和记录后整批提交勾选项。见[识别测试](../../internal/library/local_ingest_test.go)和[界面测试](../../frontend/src/LocalSources.test.ts)。
- **资料与整理**　新书待整理、未分组。预览修正优先，其次取可用的 XML 字段、目录规则及原件名称。[重用资料规则](../../internal/library/local_metadata.go)需主动选择，保留手动修改的字段、手动标签和单本排除记录。建议分组供自动整理使用，原始系列和卷章供[系列识别](../../internal/library/local_detect.go)使用，确认后才建立成员关系。见[搜索、整理与标签测试](../../internal/library/local_consumer_test.go)和[卷章测试](../../internal/library/local_detect_test.go)。
- **复扫与移除**　按阅读顺序比较图片内容。移动或接回仅在双向唯一匹配时预选。换图默认跳过，接受替换沿用编号和整理资料，另建新书则解除旧记录的来源关联。仅在可靠扫描范围内确认原件缺失且无入库登记时才可手动清理。停用保留全部记录。移除来源按 `packed_path` 判断，有登记的作品仅解除来源关联，无登记的删除记录。清理和移除都保留原件和 CBZ。见[复扫测试](../../internal/library/local_scan_test.go)和[来源管理测试](../../internal/library/local_sources_test.go)。
- **打包与恢复**　[本地打包](../../internal/library/local_pack.go)只收录图片。跨目录先排根层，再按目录和文件名自然排序，统一编号。已确认原件的图片指纹与上次登记包的内容指纹分开保存，换图未确认时拒绝写入新图。目标书库扫描可按包内完整编号恢复无源作品，核验归属后可从旧包重建。见[打包、恢复与接回测试](../../internal/library/local_pack_test.go)。

## 术语与决策

任务标题、方案、假设和测试名称沿用本文和[使用说明](../../README.md)中的用词。遇到未收录的概念，先核对项目已有表达，再将确有必要补充的术语留给 `/domain-modeling`。

若建议与现行规则或架构决策冲突，注明对应的[项目约定](../../AGENTS.md)、领域规则或决策编号，说明冲突点和重新讨论的理由。
