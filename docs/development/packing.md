# CBZ 打包、恢复与 WebP 转换

[开发速查](../development.md) · [打包与重打](../operations.md#打包与重打) · [转换已有 CBZ](../operations.md#转换已有-cbz) · [耗时日志](../development.md#定位扫描或打包耗时) · [保存和打包基准](../development.md#运行保存和打包基准测试)

[从整理记录到 CBZ](#从整理记录到-cbz) · [批量打包](#目录和全库打包流水线) · [校验范围](#校验能证明什么) · [接回原件](#接回原件) · [日常编码](#日常打包与编码) · [旧包转换与还原](#旧包转换与还原) · [验证与样本](#验证与样本)

## 打包和恢复

### 从整理记录到 CBZ

| 阶段 | 规则 | 实现入口 |
| --- | --- | --- |
| 生成路径和描述 | 单本通常为 `分组/标题.cbz`，系列有章号时如 `作者/四季/2-3.cbz`。同名可追加 GID，已登记的带编号路径仍符合规则时优先沿用 | [`cbz.Load`](../../internal/cbz/book.go)、[`chooseArchive`](../../internal/library/pack_target.go) |
| EhViewer 内容 | 按自然顺序读取作品目录顶层非隐藏普通文件，含附件。跳过子目录、文件符号链接和任意大小写的根级 `ComicInfo.xml`，在根目录生成一份新描述 | [`sourceFiles` 和 `writePayload`](../../internal/library/pack_archive.go) |
| 本地来源内容 | 只收录图片并生成一份根级描述。跨目录时根层在前，按目录和文件名自然排序后统一编号。按页序核对已确认的图片内容，另行核对旧包登记的内容指纹，拒绝写入未确认的新图 | [页序](../../internal/local/pages.go)、[本地打包](../../internal/library/local_pack.go) |
| 缺源重建 | 来源不存在或没有可用图片时，可从当前书库能核实归属的旧包重建。保留页名、内容、顺序及原件指纹，校验旧包并更新描述。跳过转码，避免用残留附件替换唯一存本 | [旧件归属](../../internal/library/pack_target.go)、[重建测试](../../internal/library/pack_rebuild_test.go) |
| 写入与提交 | 同步临时包后复查整理记录、目录、旧件和占用。发布新包，提交路径、书库归属、内容指纹和状态，复核通过后才清理旧件。失败时保留或恢复可用副本 | [`finish`](../../internal/library/pack.go)、[提交](../../internal/library/pack_catalog.go)、[失败恢复](../../internal/library/pack_publish.go) |
| 移除当前包 | `PrepareRemoval` 展示上次登记的文件及风险，`RemoveArchive` 再次核对确认信息。优先使用系统回收，明确不支持时才单独确认永久删除 | [移除流程](../../internal/library/remove.go)、[换版测试](../../internal/library/remove_version_test.go) |

[路径占用检查](../../internal/cbz/paths.go)在每个写入边界重新解析路径。已登记目录达到 32 个时，同时检查来源与目标占用，两项只读检查全部结束后才能返回或修改登记。见[路径和链接变更测试](../../internal/cbz/paths_test.go)。

### 目录和全库打包流水线

[指定漫画重打](../../internal/library/pack_batch.go)的 `StartBatchRepack(gids, forceColor)` 按首次出现的顺序去重并拒绝空列表。指定重打跳过「已入库且完整核验通过」的短路判断，保留原件范围、路径归属、旧包保护和失败恢复。默认按当前 WebP 设置处理。显式传入 `true` 时与单本共用 WebP 开关检查、原件要求和逐页重试。任务结果的 `force_color` 标记本次选择，`forced_color_pages` 只累加成功提交的作品，零页也显示。见[批量重打测试](../../internal/library/pack_batch_test.go)。

[打包警告](../../internal/library/pack_warnings.go)按 `desktop.pack_warning:<gid>` 在工作库保存上次成功打包的消息和 `original` 标记。后者由[逐页转码](../../internal/library/webp_page.go)产生，不解析警告文案。写入或清空随新包一起提交，提交后的清理警告再补记。核验后跳过、失败、主动转换已有 CBZ 和还原备份均不替换这份打包记录。解除包登记或删除作品时清除。见[打包警告测试](../../internal/library/pack_warnings_test.go)。

[`runBatch` 和 `packPipeline`](../../internal/library/pack_batch.go) 共用一个 SQLite 连接，按请求顺序规划、处理跳过、发布、提交和恢复。每组最多 16 本。满组首本提交成功后，主循环检查下一组，先排除与本组待提交作品及下一组已有作品重复的 GID 和相同或互相包含的物理路径，再创建临时文件。若需新建以 `.cbz` 结尾的目录，[等到该本的正式轮次](../../internal/library/pack_target.go)才创建，防止占用前一本重排后的新名字或备用名。遇到依赖、移动、替换、规划失败或目录登记快照变化即停止向后规划。短组不跨过阻断项。

只提前一组，复用两个写入器和既有转码额度。后台仅写临时包并预刷数据。到组边界时等待写入结束，再并行完整同步并关闭本组临时文件。预写组首本也要复查目标和登记快照。前组回滚或触发器改变资料时，按最新书目、本地原件登记和目标重新判断，失效的临时件走原清理和重打流程。重打单本前须等待写入器空闲。见[重叠与上限测试](../../internal/library/pack_pipeline_test.go)、[回滚与路径冲突测试](../../internal/library/pack_pipeline_safety_test.go)和[组内同步测试](../../internal/library/pack_group_test.go)。

[打包进度](../../internal/library/pack_progress.go)按组累计写入字节和进度。提交期间由主循环合并下一组的 `next_group_done` 和 `next_group_size`，切换到该组时接续已有进度，不重复计数。[耗时统计](../development.md#定位扫描或打包耗时)中，`prefetched` 含跨组提前准备的首本。

[打包指标回归](../../internal/library/pack_metrics_test.go)用固定时长核对阶段求和、毫秒换算和最慢项。小样本在 Windows 上可能测得 `write_ms = 0`，实际写入仍须核对 CBZ 文件大小和页数。

### 校验能证明什么

- [`VerifyMetadata`](../../internal/cbz/verify.go) 检查登记路径、ZIP 结构、唯一的根级 `ComicInfo.xml` 和至少一个其他普通文件。描述与工作库生成结果逐字节比较。批量打包跳过已入库作品前通过 [`verifyForPacking`](../../internal/library/archive_check.go) 额外核对 CRC 和已登记的内容指纹。旧 EhViewer 包允许尚未登记指纹。
- [内容指纹](../../internal/cbz/payload.go) 依据普通文件名、内容和顺序计算，忽略目录条目、根级 `ComicInfo.xml`、压缩方式和时间戳。其他 XML 按附件处理。日常打包用 `EhViewerFingerprint` 核验所有普通文件，允许在仅有附件的旧包上补齐图片，原件只剩附件时仍保留旧包中的图片。[完整扫描核验](../../internal/library/archive_check.go) 发现指纹与上次记录不同时，保护存疑路径。已入库状态、CRC 和包内指纹都不能单独证明原件已收齐或图片可解码。
- [`SetOrigin` 和 `CheckOrigin`](../../internal/cbz/origin.go)用 ZIP 注释 `ucm:webp:1:` 保存原件指纹及校验和。校验和覆盖原件指纹、成品指纹和描述，工作库登记前两者的组合摘要，元数据另核对。更新描述时重新计算注释。旧包没有这项注释时沿用原校验。校验和不提供数字签名，空库无法识别连同校验和一起重新生成的伪造包。
- [目标书库盘点](../../internal/library/target_inventory.go) 先查路径和 GID 冲突，再逐包核验。[新建记录](../../internal/library/target_description.go) 要求规范的目录层级、`ComicInfo.xml` 中唯一的 `ehv:数字` 或 `local:UUID` 编号，以及可还原的路径和描述。EhViewer 包调用 `PayloadFingerprint`，额外要求至少一个文件具有受支持的图片扩展名。[本地包](../../internal/local/archive.go)除描述外只允许根级图片，检查重名和页序。核验通过才登记为已入库。
- [目标复扫](../../internal/library/target_scan.go) 确认缺包时保留路径并让已入库作品待重打。目录不可访问时单列未核验。自动跟随分组移动要求同库完整盘点、旧位置已空、内容指纹一致、分组以下的相对路径不变，且没有多系列或待重打的分组冲突。
- [描述读取](../../internal/library/target_description.go)遇到错误时保留首个错误，继续读取其余根级描述中的编号供盘点查重。每份描述仍要求普通文件、最多 8 MiB 且 CRC 正确。多份或损坏的描述不能用于登记。见[描述顺序与重复编号测试](../../internal/library/target_scan_test.go)。

### 接回原件

从目标 CBZ 恢复的新记录以空 `source_path` 表示尚未关联原件。[本地来源预览](../../internal/library/local_scan.go)按图片内容和顺序匹配无源记录或本次确认缺失的原件。双向唯一时预选接回或更新位置，有歧义时需手选。见[本地打包和恢复测试](../../internal/library/local_pack_test.go)。

扫描 EhViewer 下载源时，[`reconnectSource`](../../internal/library/source_match.go) 只在同 GID 来源唯一、登记包归属明确、图片和附件的名称、内容及顺序与原件指纹一致时自动接回。两类来源都优先用转码前的指纹，旧包才从包内文件计算原件指纹。

有差异的候选通过[核对原件对话框](../../frontend/src/SourceCandidates.vue)确认。`ConfirmSource` 要求候选仍在最近的任务结果中，重新检查来源唯一性、路径和指纹。确认只补来源，不改整理状态或现有包。若要用新来源更新已入库的包，可单本重打或在批量打包中选择「指定漫画重打」。[普通目录和全库打包](../../internal/library/pack_catalog.go)仍会跳过核验通过的已入库作品。

验证见 [路径与 XML](../../internal/cbz/book_test.go)、[写入回滚](../../internal/library/pack_faults_test.go)、[接回原件](../../internal/library/source_match_test.go) 和 [整库恢复验收](../../acceptance/target_scan_test.go)。

## WebP 转换

### 日常打包与编码

[设置](../../frontend/src/Settings.vue)将「转换图片为 WebP」映射到 `!paths.disable_webp`，缺省开启。[`Configure`](../../internal/library/setup.go)在保存当前工作库设置时接受变更，按库保存。新建库以之前的开关为初值。单本、目录和全库打包共用 [`writePage`](../../internal/library/webp_page.go)。按[图片后缀](../../internal/cbz/payload.go)确定收录范围，再按[编码特征](../../internal/pagecodec/format.go)识别真实格式。只给图片从 1 起补零编号。已有 WebP 保留原字节。超出单页输入预算的页流式复制，其他需转换的页调用 [`pagecodec.Convert`](../../internal/pagecodec/convert.go)。完整读入但无法转码的页保留原字节，警告经 `PackResult.Skipped` 或任务结果返回。

单本、分类和系列详情共用[底栏样式](../../frontend/src/style.css)和[打包组合按钮](../../frontend/src/PackActions.vue)。批量重打弹窗显式指定主按钮样式，作品数只用于提示范围。主操作始终使用普通转换规则。右侧箭头展开风险提示，点「强制转换打包」后，[单本](../../frontend/src/PackButton.vue)调用 [`PackForceColor`](../../internal/library/pack.go)，指定重打、打包整个目录和系列打包按明确的编号列表调用 `StartBatchRepack(gids, true)`。关闭 WebP 时菜单禁用该项并提示如何开启。选项随本次任务传入[逐页写入器](../../internal/library/webp_page.go)，不写入工作库或设置。WebP 关闭或需要缺源重建时拒绝强制请求。每页先按普通规则处理，只有 `errColor` 进入[静图重试](../../internal/pagecodec/force.go)，释放首轮额度后再独占编码预算。成功写入的强制转换页计入 `forced_color_pages`，其他保留页仍显示原因。见[单本操作](../../frontend/src/edit.test.ts)、[原件和入库测试](../../internal/library/webp_pack_test.go)和[强制转换测试](../../internal/pagecodec/force_test.go)。

正文为空、读取不全、解码器检出截断、ZIP 条目或 PNG/APNG 数据块校验失败会让该本失败。遇到尺寸、颜色或动画时长等限制时，[`CopyPNG`](../../internal/pagecodec/png.go) 逐块核对 CRC，检查图像数据、动画帧数和结束块。超过单页输入预算的 PNG/APNG 边复制边校验，只用 32 KiB 缓冲区，无需解码像素。开启转码时，写包前从 64 字节前缀检查已有 WebP 的首块长度和可见的图像头，未识别到其他格式的 `.webp` 也须通过。已有 WebP 在复制和[旧包盘点](../../internal/library/webp_archive.go)时都检查 RIFF 声明长度。声明长度超出实际大小时，规范编号的旧包也会列为异常。见[回退测试](../../internal/pagecodec/convert_test.go)、[动画测试](../../internal/pagecodec/png_test.go)和[损坏页测试](../../internal/library/webp_batch_test.go)。

仅对无法识别格式的正文页，[`unknownPage`](../../internal/pagecodec/format.go) 检查开头最多 64 字节和末尾 2 字节。开头全零或以 JPEG 结束标记 `FF D9` 结尾时，整页转换和超限流式复制都返回错误。除文件头缺失或损坏的 `.webp` 外，其他未知格式仍保留原字节并警告。该检查在写入临时包时完成，盘点和备份还原沿用原有核验规则。见[流式打包测试](../../internal/library/webp_pack_test.go)和[全库打包、试转与正式转换测试](../../internal/library/webp_batch_test.go)。

[桌面构建](../../package.mjs)、开发启动及桌面测试使用 `nodynamic,nativewebp`。[构建脚本](../../native-webp.mjs)通过 Go 模块缓存获取 libwebp 1.6.0 并核对校验和，用 Go overlay 把 C 源交给 cgo 同架构静态编译，随应用分发 COPYING。Windows 的 libwebp 初始化路径没有 pthread 锁，首批编码前先单次初始化有损、无损和透明通道处理，之后按页并行。[原生编码](../../internal/pagecodec/encode_native.go)一次导入 NRGBA 像素，复制输出后释放原生缓冲区。普通 `go test` 沿用 [Go 编码](../../internal/pagecodec/encode_go.go)。[编码对照测试](../../internal/pagecodec/encode_native_test.go)比较新旧编码字节和透明像素。

#### 编码质量、方向与色彩

[编码](../../internal/pagecodec/webp.go)采用质量 90、Method 0。JPEG 和支持的 [AVIF、HEIC/HEIF、JXL 静图](../../internal/pagecodec/modern.go)使用有损模式，其余可转码的输入使用无损模式。[元数据处理](../../internal/pagecodec/metadata.go)应用方向并保留支持的 RGB ICC 配置。多帧 GIF 和 APNG [逐帧合成](../../internal/pagecodec/animation.go)，每个源帧对应一个 ANMF 块，保留毫秒时长和播放次数。首帧覆盖完整画布，后续取源帧矩形与上一帧清除或恢复区域的最小外接矩形。按显示方向把矩形起点向左和向上对齐到偶数坐标，裁出紧凑的像素行后再旋转。写入 ANMF 时将起点坐标除以 2。播放时直接替换整个矩形，包括透明像素，帧间保留画布。用 [TestGIFFrameRectangles](../../internal/pagecodec/convert_test.go) 检查混合帧、奇数偏移和重复帧，用 [TestAPNGCompositionAndPoster](../../internal/pagecodec/png_test.go) 检查镜像与清除。无法精确表示的时长、无法可靠保留的多帧或色彩格式会回退。

阅读、封面、日常打包和旧包转换使用 Go 1.27 的 `image/jpeg`，由标准库按分量独立展开采样并解码熵数据。旧版 Go 会拒绝 Cb、Cr 采样不同的三通道图片。[JPEG 检查](../../internal/pagecodec/jpeg.go)只对这种采样和强制重试增加扫描段检查，核对分量与量化表，防止重复扫描或丢弃尾部数据。渐进式页面在使用量化表后再次定义同一张表时，内容相同可继续，表值变化保留原件，无效表报错。Go 1.27 对带重启标记的非对称采样渐进式 JPEG 仍可能丢失同步，遇到该组合保留原图。阅读和转码仍各自检查像素上限。见[两种采样方向和异常输入测试](../../internal/pagecodec/jpeg_test.go)。

JPEG 的 APP1 和 PNG/APNG 的 eXIf 共用 `metadata.tiff`。内嵌 EXIF 的标签 274 仅在计数为 1、类型为 SHORT 或 LONG 且值为 0 时视为未指定方向。按字节序读取完整字段，含零值的重复方向、非零 LONG 和其他异常值仍回退。ICC、附加数据、独立 TIFF 和其他容器的检查规则保持不变。[方向回归测试](../../internal/pagecodec/convert_test.go)将结果与相同像素、无方向标签的 WebP 逐字节比较。

[灰度 ICC](../../internal/pagecodec/gray_icc.go)只处理可确认为单通道的 8 位解码结果。按 [ICC 规范](https://archive.color.org/specification/ICC.1-2022-05.pdf)解析 v2、v4 的 GRAY/XYZ 配置，限单一 `kTRC` 的线性、Gamma、单调采样曲线及 v4 参数函数 0。采样点在线性亮度上插值，再按 [sRGB 传递函数](https://registry.color.org/rgb-registry/srgb)生成 256 项映射表。在解码缓冲区内转换，输出使用 WebP 默认 sRGB，不再附加灰度 ICC。PNG 的 iCCP 和 eXIf 均可提供配置，普通转换发现重复配置时保留原图。强制转换可舍弃冲突的配置。[原图预览](../../internal/pagecodec/preview.go)共用映射，无法应用时仍可按原像素预览。见[灰阶、配置异常和预览测试](../../internal/pagecodec/gray_icc_test.go)。对照有损结果时，分别比较同尺寸图像的 8 位 sRGB 灰度均值、标准差和逐像素误差。

#### 时间戳与动图处理

[写入 CBZ](../../internal/library/pack_archive.go)时从已打开的原件或 ZIP 条目传递文件信息，并行页随结果保留自己的时间。优先使用有效扩展时间。没有可用的扩展时间时，校验 DOS 日期并保留原钟面时间。ZIP 条目仍按 64 位长度核对，避免将空附件的占位值当作真实大小。无有效时间的页和附件、新生成的描述取本书打包时间。旧包主动转换仍直接复制原描述和目录。见[原件、旧包及缺源重建的时间测试](../../internal/library/webp_pack_test.go)。

[从 CBZ 恢复后重建](../../internal/library/target_scan_test.go)和[移除后重新打包](../../internal/library/remove_version_test.go)的测试用 [`checkRepackedCBZ`](../../internal/library/pack_test.go) 按顺序核对条目、内容和原有图片及附件的修改时间。新生成的 `ComicInfo.xml` 可有不同的打包时间，XML 内容仍须逐字节一致。回收站里的旧包仍按整包字节比较。

[GIF 合成](../../internal/pagecodec/gif.go)跟踪首帧及清屏后可能露出的背景区域，恢复上一帧时保留原区域。图形控制扩展只作用于下一帧，无此扩展的帧按默认方式保留画面。对应帧未声明透明索引且背景未被不透明像素完全覆盖时保留原 GIF。用 [TestGIFBackground](../../internal/pagecodec/convert_test.go) 验证局部首帧、清屏、恢复、完整覆盖与透明索引。

#### 像素上限与并发控制

[转码](../../internal/pagecodec/convert.go)以内存总量和 Go 进程内存限制中的较小值为基数，无法获取总量时按 4 GiB 估算。单页输入与动画输出各取基数的 1/32，最多为 32 位无符号数可表示的字节数。WebP 每边最多 16383 像素，独占编码时按每像素 112 字节预留基数的 1/3。[动画转码](../../internal/pagecodec/animation.go)核对循环、帧时长、单帧画布和输出大小。GIF 先检查帧边界，再用全局头和单帧数据分别解码，逐帧合成。APNG 复用单块压缩数据，多块按帧拼接。

[阅读器](../../internal/pagecodec/preview.go)直接播放通过结构检查的动图。深度扫描单独限制逐帧解码的工作量，见[原件检查](workspace.md)。见 [GIF 播放测试](../../internal/pagecodec/preview_test.go)和[动画转码测试](../../internal/pagecodec/convert_test.go)。

[并行转码](../../internal/library/webp_page.go)由日常打包、试转和正式转换共用。单本按顺序读完每个输入，后台只处理独立的图片字节。每本普通输入队列最多 64 MiB，单页超过这个数时清空前面的队列再独立处理。所有写入器共用页数限制，结果写入或丢弃后才释放名额。名额不足时先处理本书最早的一页，避免两本互等。前面还有未完成的页时，不超过 2 MiB 的已有 WebP 可以使用同一队列等候写入，避免打断后续转码。其他已有 WebP 仍直接流式复制。附件和流式复制的图片写入前先写完前面的页。见[双本、旧包、警告顺序和失败归属测试](../../internal/library/webp_parallel_test.go)。

[编码器](../../internal/pagecodec/convert.go)的并发像素预算取单页像素上限的四分之一与 `12 × 1024²` 的较小值。每 `2 × 1024²` 像素允许一路，至少一路，最多取 6 与 `GOMAXPROCS` 的较小值。`GOMAXPROCS < 4` 时只用一路。实际编码按画布像素数共享预算，原生 JPEG 每 3 个像素计 1 个单位并向上取整，其余每像素计 1 个单位。动画、输入超过 32 MiB 或单页消耗达到预算时独占。超过并发预算但仍符合单页限制的图片可正常转码。见[像素预算测试](../../internal/pagecodec/budget_test.go)。比较耗时和进程峰值内存时用 `node package.mjs --test`，按场景启动独立进程。Go 的分配统计不包括 C 内存。

### 旧包转换与还原

[选择与确认](../../frontend/src/WebPDialog.vue)通过 [WebP 调用](../../frontend/src/webp.ts)传递盘点任务编号和明确勾选的 GID。首次加载盘点结果、进入或退出确认页时，焦点移到静态标题。标题用 `outline-none!` 隐藏外框，按 Tab 后首个可用控件仍显示焦点框。[任务栏](../../frontend/src/TaskBar.vue)从事件和快照显示进度、警告和统计。

旧包盘点和转换按阅读器与封面共用的 [`ArchiveImage`](../../internal/local/reader.go) 判定正文页。EhViewer 旧包中的隐藏文件、`__MACOSX` 目录内文件和路径含 `..` 分量的文件即使带图片后缀，也只按附件原名原样复制，不占页码。遇到 [WebP 长度不足](../../internal/pagecodec/format.go)时，盘点报告包内文件名、从 1 开始的正文页码及声明和实际字节数。见[附件与页序测试](../../internal/library/webp_attachments_test.go)。

异常行的「查看详情」关闭弹窗并把 GID 传给[漫画列表](../../frontend/src/LibraryBrowser.vue)的 `showDetail`。直接打开详情，不重查列表，不清空盘点选择。先前发起的搜索返回时保留新打开的详情。见[异常跳转与返回测试](../../frontend/src/WebP.test.ts)。

| 阶段 | 读取与提交边界 |
| --- | --- |
| [盘点](../../internal/library/webp_inventory.go) | 先查目标书库冲突，再并行核对当前库已入库作品的归属、路径、描述、CRC 和内容。缺少成品指纹时只兼容旧 EhViewer 包。为待转换项记录整包校验和，连重新压缩也会使确认失效。最近一次成功盘点只留在服务内存，切库或退出后重扫 |
| [试转与正式转换](../../internal/library/webp_batch.go) | 重验所选包，按[原包页序](../../internal/library/webp_archive.go)转换。试转在系统临时目录生成并清理结果。正式转换在原包旁准备临时文件，有变化才核验、按需备份并通过 `finish` 逐本提交。发布前再次核对旧包、临时包和备份或免备份条件 |
| [备份](../../internal/library/webp_backup.go) | 核对实际原件和包内内容，证据不足就先独立复制旧包并校验。记住备份根目录前重新解析设置目录，[防止设置覆盖工作库或写入当前及历史来源、书库和备份目录](../../internal/library/webp_backup_test.go)。`.ucm-webp-backups` 标记专用目录。以 `.cbz.bak` 隔离副本，在提交登记的同一事务中保存还原依据 |
| [还原](../../internal/library/webp_restore.go) | 校验备份、转换后的整包、GID、目标书库、相对路径和工作库记录版本。复核临时副本后按同一发布流程恢复旧包及其指纹，保留备份 |

#### 事务提交与复核

切换标签的手动保护或调整系列排序时，`manga.updated_at` 和 ComicInfo 可能都不变。备份登记还会按本书 GID 记录标签来源和各系列的排序值，分别按关联 ID 和系列 ID 排列。还原前和发布事务中都要复核这些值。见[还原冲突与复扫测试](../../internal/library/webp_restore_test.go)。

[`commitArchive`](../../internal/library/pack_catalog.go) 在 WebP 转换和还原事务首次写入前读取本地作品已确认的原件指纹。缺少指纹时才从转换前的正式包或还原临时包补存已核验的原件指纹，避免覆盖用户确认的新版。补存后立即读回核对，防止触发器跳过补存却写入其他记录，使总写入行数仍符合预期。补存和备份登记各计一次预期写入，避免每备份一本就重读全库路径。

触发器额外写入时，提交前用 [`cbz.Load`](../../internal/cbz/book.go) 重读本书的来源路径、入库状态与路径、系列数、候选路径和 ComicInfo，逐项比对替换前的记录。所属书库、本地原件指纹、成品指纹和新增备份登记也须符合预期。不符时回滚并停止，见[转换与还原故障测试](../../internal/library/webp_batch_test.go)。其他作品的路径占用仍由原有的目录缓存刷新处理。

#### 盘点与转换流水线

首次盘点按书并发，并发数取 8、`GOMAXPROCS` 和作品数中的最小值。各本共用只读冲突索引和同一个数据库连接，按完成数报告进度，按 GID 原序返回。见[进度与缺包测试](../../internal/library/webp_inventory_test.go)。

[盘点读取](../../internal/library/webp_inventory_reader.go)先读 ZIP 目录和描述，再用 128 KiB 缓冲顺序读取正文和附件。页名不符合 WebP 编号规则时，读取压缩数据的同时计算整包 SHA-256，按物理顺序覆盖前向间隔和包尾。向后回读的条目单独按位置读取。页名符合规则时可跳过较大的间隔，照常校验各条目和图片文件头，发现非 WebP 页再补算整包摘要。本地包的两个内容指纹共用每个条目的摘要。见[读取量、大间隔、乱序及伪后缀测试](../../internal/library/webp_inventory_reader_test.go)。

试转和正式转换开始时，[复核书库变化](../../internal/library/target_inventory.go)重新列举全部路径，按现有文件重算冲突。WebP 盘点只缓存成功读出的单个 GID 和[文件版本](../../internal/local/version.go)。文件的修改和状态变更时间都要早于盘点开始的那一秒，读取前后版本一致。复核时 macOS 用文件状态、Windows 用文件句柄核对版本。新增、变化、描述异常、时钟回退或卷不支持时重读描述。目标书库扫描及备份还原不使用此缓存。见[复用计数测试](../../internal/library/webp_inventory_test.go)。

所选旧包单独核对当前登记、ComicInfo 和整包校验和，再由 [`convertWebP`](../../internal/library/webp_archive.go) 在写入临时包时同步核对各条目 CRC 和盘点时的内容指纹，省去转码前单独解压一遍正文。新包仍独立验包。见[同编号冲突、整包变化及停止测试](../../internal/library/webp_batch_test.go)。

[旧包转换流水线](../../internal/library/webp_pipeline.go)只在当前临时包写入成功且内容有变化时启动。主循环先为下一本核对登记并独占创建临时文件，后台只负责读包和转码写入，与当前本的同步、验包及正式转换的备份、发布重叠。提前准备遇到单本问题时等到该本再尝试，需停批的系统错误保留到该本报告。交接时检查文件版本、目标路径和 SQLite 变更，登记失效时清理临时包并重新核对，即使提前写入时报过单本错误也按最新登记判断。无法用盘点记录确认文件版本时，再比对整包校验和，避免误备份同大小、同修改时间的换版文件。同步、验包、按需备份、提交和统计都留在主循环。见[顺序、停止、回滚与登记变化测试](../../internal/library/webp_pipeline_test.go)。

遍历每项前检查停止请求。复核中止时丢弃不完整的冲突索引，保留所选总数，不保存备份目录。开始逐本转换后在两本之间响应停止，取消提前写入，等在途页面结束后核对文件身份并清理临时包。单本损坏或独立备份失败时保留旧包并继续，书库或备份盘离线、设备不可用、磁盘空间或配额不足、工作库提交失败时停止整批。

包体大小、保留原图页数和对应提示只汇总成功和跳过的作品。提交失败时报告失败原因，已写入的永久备份仍计入占用。正式操作的净节省为转换前字节数减去转换后字节数和新增备份字节数。

### 验证与样本

[《四季》WebP 验收](../../acceptance/webp_test.go)用不同半透明像素标记 EhViewer、ZIP、图片目录和合并目录的页面。逐页解码后核对顺序，断开来源后验证标签编辑、试转和备份，再从正式书库恢复并接回原件，在原工作库还原旧包。[打包与指纹测试](../../internal/library/webp_pack_test.go)从实际 CBZ 解码比原图更大的 WebP，逐像素核对细字和网点。另见[转换与故障测试](../../internal/library/webp_batch_test.go)及[选择和确认测试](../../frontend/src/WebP.test.ts)。

```sh
node package.mjs --test ./internal/pagecodec ./internal/library ./acceptance
node package.mjs --test ./internal/pagecodec -run '^$' -bench '^BenchmarkSamplePages$' -benchtime=1x -benchmem
```

下表是替换前的 Go 编码基线。在 Apple M4、Go 1.26.12 上对[合成细线、网点、渐变和动画](../../internal/pagecodec/samples_test.go)各运行一次。JPEG 的 RGB PSNR 以解码后的输入为基准。分配量是累计分配，峰值内存和实际书库的体积变化需另测。

| 样本 | 输入 → 输出（字节） | 耗时 | 累计分配 | PSNR |
| --- | ---: | ---: | ---: | ---: |
| 黑白 JPEG 1200×1600 | 455838 → 204214 | 96 ms | 38 MB | 46.72 dB |
| 彩色 JPEG 1200×1600 | 480384 → 268922 | 98 ms | 62 MB | 34.99 dB |
| 黑白 PNG 1200×1600 | 36349 → 4344 | 42 ms | 181 MB | — |
| 12 帧 GIF 480×640 | 32451 → 1268 | 69 ms | 239 MB | — |
| 黑白 PNG 4096×6144 | 1015270 → 44682 | 601 ms | 2322 MB | — |
