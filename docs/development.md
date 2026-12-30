# ucm 开发速查

本文列出桌面版和 Android Viewer 的处理流程、写入条件和回归测试。操作步骤和桌面构建命令见 [README](../README.md)，关键决策见[领域文档](agents/domain.md)，数据保护约定见 [AGENTS.md](../AGENTS.md)。

| 要查的问题 | 阅读入口 |
| --- | --- |
| 独立阅读窗口如何选原件、翻页和换书？ | [浏览漫画](#浏览漫画) |
| Viewer 如何授权、取图和续读，怎样验证手机与电视？ | [远程阅读开发与验收](#远程阅读开发与验收) |
| 怎样构建 APK、配置发布签名和复用上一个版本？ | [Viewer 构建与签名](#viewer-构建与签名) |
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

[`appBuild`](../internal/library/activity.go) 为设置和启动日志提供同一个版本，直接运行开发代码时从 Go 构建信息读取提交号和修改状态。打包、双平台验收和标签发布见 [版本与发布](../README.md#版本与发布)。

日常 PR 复用[本地验证结果](../README.md#测试与验证)。`main` 始终运行 [Checks](../.github/workflows/checks.yml)。改动 `viewer/**`、`viewer-*` 或 `.github/workflows/viewer*.yml` 时运行 [Viewer](../.github/workflows/viewer.yml)，改动仅限这些文件、README.md、docs/** 时跳过 [Desktop](../.github/workflows/desktop.yml)。可用 `gh workflow run viewer.yml --ref <分支名>` 手动验证调试版，Checks、Desktop 同理。Desktop 手动运行会生成开发版安装包。桌面标签匹配 `v[0-9]*`，Viewer 标签匹配 `android-*`，两者都只在新建标签并核对提交已合入 main 后发布。

手动构建和标签构建按架构输出 macOS 镜像。启动与重开测试只运行构建机的原生架构。`package.mjs` 总是写入 `build/ucm.app`，因此先把验收过的应用封装成 DMG，再复用前端产物交叉编译。两份应用分别用 `lipo -archs` 核对唯一架构（`arm64` 对应 Apple 芯片，Go 的 `amd64` 对应 Intel 的 `x86_64` 和文件名中的 `x64`），用 `codesign --verify --strict` 校验签名，再用 `hdiutil verify` 校验各自的镜像。发布前检查两份 DMG 和 Windows ZIP 均非空，连同 Viewer APK 和更新清单生成五条 SHA-256 校验记录。

### Viewer 构建与签名

启动图标、电视横幅和应用内标志沿用[桌面 UCM 图标](../frontend/public/ucm.svg)。更换原图时同步更新[矢量路径](../viewer/app/src/main/res/values/ucm_paths.xml)和[应用内图标](../viewer/app/src/main/res/drawable/viewer_icon.xml)。[自适应启动图标](../viewer/app/src/main/res/mipmap-anydpi/viewer_launcher.xml)的彩色前景和主题图标使用同一份透明标志。

[Android 工程](../viewer/app/build.gradle.kts)最低 API 26，目标 API 37。按本地验证环境准备 JDK 21、Gradle 9.6.0、Android SDK Platform 37、Build Tools 36.0.0 和 37.0.0。设置 `JAVA_HOME` 和 `ANDROID_HOME`（或 `ANDROID_SDK_ROOT`），确保 `java`、`gradle` 在 `PATH` 中。首次构建需联网下载依赖。在仓库根目录运行以下命令。

```sh
gradle -p viewer :app:testDebugUnitTest :app:lintDebug :app:assembleDebug
node viewer-build.mjs prepare
npm run package
```

第一行验证独立工程并生成调试 APK。第二行单独准备 `build/viewer/ucm-viewer.apk` 和 `ucm-viewer.json`。只需带 APK 的桌面版时，装好 npm 依赖后直接运行第三行即可。[打包入口](../package.mjs)检测到 SDK 的 37.0.0 签名工具和 Gradle 后自动准备调试包，通过 [`viewer_apk` 构建标签](../viewer_apk.go)嵌入两份文件。未检测到时构建无 APK 的本地桌面版，忽略旧产物。`npm run dev`、`node package.mjs --test ./...` 和普通 Go 构建都不要求 Android 工具，也不含 APK。

**给用户试用时**，在维护者的 Mac 上运行 `node viewer-trial.mjs`，由已开启「提供本机试用版」的 UCM 分发。需要手动安装时使用本次核验通过的 `build/viewer-trial/ucm-viewer-*.apk`。不要交付上面三个命令产生的调试 APK。调试包与发布包都使用 `com.ulleo.ucm.viewer`，签名不同，不能互相覆盖。

[试用包入口](../viewer-trial.mjs)通过已登录的 GitHub CLI 获取仓库配置的发布证书指纹，核验正式和预览渠道的最近一份签名清单。试用版取两个公开渠道和本机上份已签清单的最高构建号加一，版本名如 `0.1.0-dev+20261230.2`。北京时间的日序号同时参考当前工作区和本机试用清单。试用包不进入桌面安装包、公开更新缓存或 GitHub Release。

签名前先构建非调试的 Release APK 并校验包名和版本。使用本机已有的发布密钥库和登录钥匙串，口令通过标准输入交给 JDK 和 Android SDK 签名工具。核对证书指纹和成品签名后才输出 APK。缺少发布历史、签名材料或授权时停止交付，不新建密钥或改发调试包。构建时独占 `~/.config/ucm/viewer-trial/.building`，若异常中断，应先确认没有试用构建在运行，再清理遗留的空锁目录。签名 APK 以摘要命名，最后原子替换同目录的 `current.json`。此前的 APK 保留供已开始的读取使用。

[桌面选包](../internal/remote/update_trial.go)在设置页查询、导出和已登录设备检查或下载时读取本机试用清单。只接受发布证书签名、协议兼容且名称含 `-dev+` 的试用包，核对长度和摘要后才纳入选包。公开渠道独立检查和缓存。运行 `node --test viewer-package.test.mjs`、`go test -race ./internal/remote -run 'Trial|Proxy|ViewerUpdate'`，再用隔离模拟器从公开包经 Viewer 检查、下载、系统确认安装、重启核对版本和登录。

**公开发布**按以下规则检查。

1. **签名**　在 GitHub Actions 仓库变量 `UCM_VIEWER_CERT_SHA256` 填固定发布证书的 SHA-256 十六进制指纹。仓库 Secrets 使用 `UCM_VIEWER_KEYSTORE_BASE64` 保存签名库的 Base64，`UCM_VIEWER_KEY_ALIAS` 保存别名，`UCM_VIEWER_STORE_PASSWORD` 和 `UCM_VIEWER_KEY_PASSWORD` 分别保存库和密钥密码。长期保管原密钥，签名材料不入库。在 Actions 中，只有新标签需要新包时，独立的 `node viewer-build.mjs sign` 步骤才使用密钥。`main` 和手动工作流用调试签名。
2. **版本**　改动 Viewer 时同步更新[构建脚本](../viewer-build.mjs)的 `notes`，写明影响手机、电视或两端。随桌面新打包用本次桌面版本，独立发布用[同渠道最近发布的桌面版本](../viewer-release.mjs)，该版必须已包含 Viewer，标签示例见[版本与发布](../README.md#版本与发布)。[版本判定](../viewer-package.mjs)去掉前缀 `v`，追加北京时间 `+YYYYMMDD.日序号`。同日从 1 递增。公开渠道共用 Android `versionCode`。已发布的 1、2 可继续复用。新公开包取严格大于上次最高构建号的最小整千数，试用包只能占用中间的号码。当前可用试用号为 3 至 999，下一份公开新包为 1000。号段耗尽则拒绝构建。调试包仍单独加一。
3. **复用**　两个工作流共用[验证和签名作业](../.github/workflows/viewer-build.yml)和发布并发组。按实际发布时间和 Release ID 倒序分别取正式和预览最新一份已发布 Viewer，跳过没有 Android 工程的旧桌面标签。核对 APK、签名清单和 `SHA256SUMS.txt`。旧清单的协议区间必须有效，只有复用时才须与当前范围一致。正式版看上次正式包，预览版看两者中构建号较高的包。若 `viewer/app/src/main`、构建配置、更新说明和协议范围均未变，桌面构建复用原签名包、清单和版本，独立发布拒绝重复发包。预览 APK 转正式必须重打。新包按两个渠道最高构建号和对应日期、日序号递增。
4. **一致性**　Linux 作业安装 Android 平台 37.0 和两版 Build Tools，Windows、macOS 作业安装校验用的 Build Tools 37.0.0，均指定 JDK 21。Linux 作业提供唯一一套 APK 和清单，产物名为 `ucm-viewer-<提交号>`。桌面作业核对上游清单摘要，用 `apksigner` 和 `aapt2` 校验签名、包名和版本，再核对长度、摘要及协议。完成应用签名或资源写入后比对内嵌字节。发布前再核对上次发布未变、独立文件摘要相同。独立发布只为 APK 和清单生成两条校验记录，使用 `--latest=false`。桌面版生成说明时按渠道查找上一桌面标签。缺件、缺发布证书或任一核对失败均停止发布。验证见[版本与验包测试](../viewer-package.test.mjs)。
5. **清单签名**　新包通过 Android 工具核验后，用[同一签名库](../viewer-sign.java)对 `viewerPayload` 的 UTF-8 字节签名。清单附带 Base64 的 DER 证书和签名，支持 SHA256withRSA 和 SHA256withECDSA。从首版起，发布历史、桌面封装、网络下载和缓存都只接受[签过的清单](../internal/remote/update_manifest.go)，证书指纹必须等于内嵌包经构建核实的指纹。开发版不检查 GitHub。

## 状态和分组

[列表筛选](../frontend/src/LibraryBrowser.vue)用成功返回的页码、来源、状态、关键词和[排序条件](#列表排序与跳页)标识[漫画列表](../frontend/src/MangaList.vue)。条件变化后重建列表以显示首条结果，输入中、查询失败和原条件刷新不重置滚动。进入目录树前记录列表滚动位置，返回时等列表渲染后恢复。换页、条件变化或切换标签时清除记录。切换标签时先隐藏旧列表，失败可重试。列表错误只在列表视图显示。验证见[浏览测试](../frontend/src/browse.test.ts)。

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
| 漫画来源 → 本地目录 → 快速扫描并预览 | [`StartLocalPreview`、`LocalPreviewResult`、`StartLocalApply`](../internal/library/local_tasks.go) | 后台盘点图片目录和 ZIP，核验本来源登记包并同步状态，按任务编号读取候选。确认时后台重扫并[复核预览、整批提交勾选项](../internal/library/local_apply.go) |
| 漫画来源 → EhViewer → 快速扫描 | [`StartScan`](../internal/library/scan.go) | 同步下载源和可选的导出库。维持同一书库的已入库状态时只查路径、ZIP 结构和根级 `ComicInfo.xml`。恢复已入库状态仍需完整核验 |
| 更多工具 → 深度扫描 | [`StartDeepScanWithWebP`、`StartDeepScan`](../internal/library/scan.go) | 下载源可用时同步 EhViewer。对两类来源已登记且路径和 XML 匹配的包逐项校验 CRC、比对内容指纹。默认再检查原件 WebP，取消勾选时用原入口跳过原件解码 |
| 更多工具 → 从 CBZ 恢复 | [`StartTargetScan`](../internal/library/target_scan.go) | 独立递归盘点 CBZ，复扫也完整核验。可重建或补录工作库，保留已有整理资料，不同步下载记录、不清理作品、不改写 CBZ |

入口验证见[首次添加与复扫](../frontend/src/LocalSources.test.ts)、[工作库设置](../frontend/src/Settings.test.ts)、[恢复与目标切换](../frontend/src/TargetScan.test.ts)和[任务与切库草稿](../frontend/src/tasks.test.ts)。

### 本地来源首扫和复扫

需求背景见[本地来源 #33](https://github.com/ulleo/ucm/issues/33)。

1. [来源设置](../internal/library/local_sources.go)按来源 ID 保存根目录和规则。[扫描](../internal/local/scan.go)默认每层图片一本、每个含图 ZIP 一本。导入前可合并目录图片，ZIP 仍单列。已导入作品不能改为合并或拆分。单本忽略按相对路径和图片内容生效，目录忽略跳过整棵子树。
2. [预览](../frontend/src/LocalScan.vue)可修正资料。自动识别优先取[原件 XML](../internal/local/metadata.go)，缺项参考规则和原件名称。确认导入新书时生成 `local:<UUID>`，不沿用外来编号，不分组或加入系列。已有作品仅在勾选「重用资料规则」时重新应用，保留手改字段和单本标签排除记录。
3. 按来源 ID 和相对路径定位原件，按页序比较图片内容。预览筛选同时查找已确定的 `gid` 和 `matches` 中的候选编号，方便定位重复项与接回冲突。换图默认跳过。接受替换保留编号和整理结果，已入库的退回待重打。另建新书会解除旧记录的来源关联，保留旧记录与旧包。
4. 仅在可靠扫描范围内确认原件缺失且无入库登记时可勾选清理。停用保留全部记录。[移除来源](../internal/library/local_books.go)按 `packed_path` 统计去留，确认后仅删除无登记的关联作品，有登记的解除来源关联。两种操作都保留原件和 CBZ。

**后台复扫与入库登记**　先在事务外读取原件，再在同一事务中[核对本来源登记包](../internal/library/reconcile.go)、读取最新记录并生成预览令牌。同步 `PreviewLocal` 保持只读。后台复扫成功且 `stale_packed` 或 `restored_packed` 非零时[刷新列表和详情](../frontend/src/tasks.ts)。验证见[后台复扫](../internal/library/local_tasks_test.go)和[界面测试](../frontend/src/LocalSources.test.ts)。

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

深扫时，下载目录未配置或不存在可跳过同步。若因权限或链接问题无法在写入前完成[来源路径保护检查](../internal/library/sources.go)，整次任务失败。

**哪些记录会消失？** 仅在成功读取 EhViewer 下载目录的扫描中，原先登记了来源路径、现确认该路径不存在，且当前没有登记包或同一书库中的登记包也确认缺失，才清理该 EhViewer 作品及其标签、系列关联。空来源路径不算丢源。书库不可访问或登记书库不同都不能证明旧包已丢失。同步和缺源清理都不涉及本地原件。

### 两类来源共用的 CBZ 核验

[`scanScope` 和 `reconcile`](../internal/library/reconcile.go) 统一选择登记、检查目标书库可用性和处理核验结果。快速扫描限定来源，检查 `packed` 和 `organized`。深度扫描还覆盖已登记的无源作品以及 `pending` 和 `error` 的登记包，保留这两种手动状态。手动状态不能转移书库归属，异库同路径文件记为未核验，不补写指纹。没有登记路径时无需读取标签、系列或生成 XML，异常的 `packed` 仍回退。旧库有触发器时，先枚举扫描范围内的作品，逐本计数和清理前再检查当前登记，避免漏掉前一本触发器补登的包。扣除预期的状态、指纹和书库归属写入后，若 `total_changes()` 仍有变化，下次核对登记包前重建路径占用表。提交前复核退回和恢复的状态、路径及所属书库，恢复时另核对输出是否改变，清理时检查作品和登记键是否已删除。结果不符则整次回滚。

EhViewer 同步期间，若已入库作品因书库离线或单包路径不安全而未核验，[扫描任务](../internal/library/scan.go)用只读连接读取同步前的已提交资料，通过与 `MarkChanged` 共用的 [`packedOutputChanged`](../internal/library/edit.go) 比较本次事务生成的目标路径和 XML。只有实际输出变化才退回已整理。可正常核验的包直接与同步后资料比较。

[核验与状态更新](../internal/library/archive_check.go)共用路径、ZIP、[描述比较](../internal/cbz/verify.go)和指纹判定。快扫仅在维持同库 `packed` 状态时跳过正文。恢复 `organized` 或转移书库归属须完整核验。[接回 EhViewer 原件](../internal/library/source_match.go)另行逐项比对内容，快扫也会读完整包。EhViewer 允许附件，本地另查[根级图片、重名和页序](../internal/local/archive.go)，从同一数据流计算原件与成品指纹。已确认换版时，即使成品指纹仍匹配，也不能把旧包恢复为已入库。见[本地快扫和联合深扫测试](../internal/library/local_archive_test.go)、[混合来源验收](../acceptance/local_sources_test.go)及[WebP 验收](../acceptance/webp_test.go)。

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

**查找**　[列表搜索](../internal/library/list.go) 支持标题、GID、标签原名和译名。默认顺序下，点击标签调用 `SearchByTag`，选定来源类型或具体本地来源时调用 `SearchSource`。指定排序时统一调用 `SearchSorted`。标签精确匹配命名空间和原名，可叠加来源和状态。导出库的 `FEMALE`、`MALE`、`MISC`、`MIXED`、`OTHER` 列统一[映射](../internal/library/export.go)到 `tag`，网页刷新则保留[网页分类](../internal/library/website.go)。同名但命名空间不同的标签不会互相命中。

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

### 列表排序与跳页

[漫画列表](../frontend/src/MangaList.vue)通过 [LibraryBrowser](../frontend/src/LibraryBrowser.vue) 保留成功查询的排序、筛选和页码。默认顺序沿用原查询，指定排序时调用 [SearchSorted](../internal/library/list.go)。字段映射到固定 SQL 表达式，按中文自然顺序比较文本，状态按待整理、已整理、已入库、有错误排列。精确 GID 命中仍置顶，旧库没有添加时间列时按更新时间排。空值置后，同值用 rowid 稳定排序，最后取每页 20 本。见[跨页查询](../internal/library/browse_test.go)及[失败回退测试](../frontend/src/browse.test.ts)。

其余清单先筛选，再由 [orderedItems 与 useListPage](../frontend/src/listView.ts) 生成稳定排序的视图，每页 25 项。切换[排序字段或方向](../frontend/src/ListSort.vue)回首页，结果缩减时自动收回越界页。[跳页控件](../frontend/src/ListPager.vue)接受数字，支持回车提交。跨页选中、预览修改和提交使用原数据。[系列成员](../frontend/src/SeriesPanel.vue)和[系列识别](../frontend/src/SeriesDetection.vue)使用后端提供的 `chapter_order`。识别预览在生成确认令牌后按组计算名次，界面仅重排成员副本。[本地扫描](../internal/library/local_scan.go)对原始卷号和章号分别计算名次，空值不分配名次，升降序都置后。见[公共控件](../frontend/src/listView.test.ts)、[本地来源](../frontend/src/LocalSources.test.ts)、[WebP 盘点](../frontend/src/WebP.test.ts)、[目录](../frontend/src/organize.test.ts)、[系列](../frontend/src/series.test.ts)和[候选原件](../frontend/src/TargetScan.test.ts)测试。

[章序计算](../internal/library/chapter_order.go)参考 [Kavita v0.9.2 扫描器](https://github.com/Kareadita/Kavita/blob/v0.9.2/Kavita.Services/Scanner/ParseScannedFiles.cs#L1211-L1343)和[阅读查询](https://github.com/Kareadita/Kavita/blob/v0.9.2/Kavita.Database/Extensions/ChapterQueryExtensions.cs#L14-L30)。先按卷、散章和特典分组。章号沿用 [ComicInfo 清理规则](https://github.com/Kareadita/Kavita/blob/v0.9.2/Kavita.Services/Extensions/ComicInfoExtensions.cs#L33-L42)，逗号按小数点处理，卷号保持独立。散章兼容全角数字，按数字、范围较小端或数字前缀预排，同值再按忽略大小写的章号排列。按顺序计算单精度章序值，重复基数的后缀每次递增 0.1，再按最终值稳定排序。因此 `15.05` 可以排在 `15.HU` 前。原始章号和预计包名中的显式 `SP` 加数字参与特典排序，单独对卷号列排序时仍按普通卷号处理。特典有正数 SP 时仅按 SP 整数序号排，未编号和零号并列。没有正数编号时按文件名自然排序，相同显式零号保留本地次序。只有带恢复标记且标题仍与合成标题吻合时，才用恢复的副标题推算文件名。重复章号逐本参与计算，显示时共享首本的名次，以免影响后续数字后缀的顺序。自然顺序相同的未编号特典也共享名次。并列时优先沿用可见分支顺序，再按成员保存顺序处理分支外的同号作品。目录树按全系列计算后再给各分支排序，封面与连读涵盖跨目录和待整理作品。见[章序样例](../internal/library/chapter_order_test.go)、[跨目录连读](../internal/library/reader_series_test.go)和[预览令牌测试](../internal/library/local_chapter_sort_test.go)。

### 打开与跨章

1. 单本与系列详情共用[封面按钮](../frontend/src/MangaCover.vue)。[目录树](../frontend/src/tree.ts)保留用户选中的系列编号，点击封面或占位图时将它和 GID 传给 `OpenReader`。系列封面取全系列首本，即使只读库的当前分支只显示部分成员。
2. [ReadingOrder](../internal/library/reader_series.go)在打开时记录全系列的 GID 和书名。未指定系列时采用打包的首条归属。指定的归属失效或旧库缺少系列表时按单本阅读。[章序比较](../internal/library/chapters.go)将旧库的空字符串和 `NULL` 都视为未编号。
3. [桌面窗口](../reader.go)复用同一窗口。[前端入口](../frontend/src/main.ts)根据 `?reader` 加载[窗口组件](../frontend/src/ReaderWindow.vue)，先订阅 `ucm:reader-changed` 再调用 `CurrentBook`。跨章时 `Adjacent` 校验当前会话和方向，只打开相邻一本。成功后释放原书，失败时保留原页供重试。重新点封面或切库会使未完成的换章请求失效。

### 按页读取

- [OpenBook](../internal/library/reader.go)与[封面](../internal/library/cover.go)共享来源定位和 CBZ 归属校验。释放数据库快照后再建[页索引](../internal/local/reader.go)。目录与 ZIP 按原件范围和自然序枚举当前图片，CBZ 保留包内顺序。浏览不逐页比对导入指纹，单页损坏不切换来源。
- [页面请求](../frontend/src/reader.ts)通过 Wails 内置资源处理器读取 `GET /reader-pages/{会话编号}/{页码}`。仅接受当前会话和从 1 开始的有效页码，换书、关窗或切库后旧地址失效。[预览](../internal/pagecodec/preview.go)和封面共用两路解码，每页最多 24 MiB 和 2400 万像素。静图返回 JPEG，阅读长边最多 3840 像素，封面最多 480 像素。静态 WebP 由 `x/image/webp.Decode` 在解码像素前核对 VP8X 画布和 VP8、VP8L 实际尺寸，[动态 WebP](../internal/pagecodec/preview_webp.go)逐帧核对。
- [静态 PNG 预览](../internal/pagecodec/png.go)检查至首个合法的 `IEND`，将图像重新编码为 JPEG，附加数据不会发往阅读窗口。APNG 仍须在文件末尾结束。转换时如发现尾部数据则保留全部字节，流式复制也须包含尾部。见 [TestPNGTrailingData](../internal/pagecodec/png_test.go)。
- GIF、APNG 和动态 WebP 在结构、长边及[播放开销](../internal/pagecodec/preview.go)检查通过后返回原字节。[ReaderImage](../frontend/src/ReaderImage.vue)预读静图时可提前解码，预读动图只保留 Blob。仅在当前页创建动图 URL，离页释放，翻回重新播放。WebView 播放失败时请求 `?still=1`。后端用 `X-Ucm-First-Frame: 1` 标记静态首帧，前端显示原因。未能安全取得首帧则按坏页处理。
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

## 远程阅读开发与验收

操作见[手机和电视远程阅读](../README.md#手机和电视远程阅读)，书目、入库资格和记录隔离见[远程阅读规则](agents/domain.md#远程阅读规则)。Android 的[手机和电视入口](../viewer/app/src/main/AndroidManifest.xml)共用 [MainActivity](../viewer/app/src/main/java/com/ulleo/ucm/viewer/MainActivity.kt)，自动模式按入口和系统电视特性判断。

| 入口 | 核对行为与回归测试 |
| --- | --- |
| [远程阅读设置](../frontend/src/RemoteSettings.vue)与[桌面服务](../internal/remote/service.go) | 主实例注册服务。设置页每 4 秒刷新状态，后台任务期间仍可停服、改密、撤权。完全退出时先停监听和发现，再等待工作库写入。见[设置界面](../frontend/src/RemoteSettings.test.ts)与[写锁期间撤权](../internal/remote/library_test.go) |
| [主窗](../main.go)、[托盘](../tray.go)和[后台设置](../internal/remote/background.go) | 普通关窗退出。启用常驻后拦截关窗，隐藏主窗并结束桌面阅读会话。托盘和二次启动复用当前进程。macOS 由关窗钩子决定退出，避免隐藏最后一扇窗时系统一并停服。登录启动选 `ActivationPolicyAccessory`，主动打开时[恢复 Dock 图标](../tray_darwin.go)。菜单只读开关，窗口操作派发到 UI 线程。 |
| [登录项](../internal/loginitem/)及[开关回归](../internal/remote/background_test.go) | 当前账户的 macOS LaunchAgent 或 Windows HKCU Run 用绝对路径和 `--viewer-background` 启动。仅在登录开关变化时写入，保存偏好失败尝试回滚。验收用临时用户目录、合成工作库、独立单实例标识和替代登录项，核对静默启动、重复打开、关闭后再打开、菜单启停、常驻关闭后退出、失效启动项拒绝恢复。不要操作真实系统登录项。 |
| [静默入口](../frontend/src/main.ts)、[恢复工作库](../internal/library/settings.go)和[晚挂载回归](../internal/remote/login_launch_test.go) | 登录启动的隐藏窗口加载 `/?background`，保留 Wails 就绪事件，首次打开主窗时再加载 `/`。通过认证及阅读协议协商的 `/v1/session` 也可触发恢复，和主窗串行，主窗接续已有会话。测试先移走合成目标目录，确认启动、握手和检查更新都未打开工作库。首次请求后检查未创建替代目录，挂回再连接，验证原包可读，打开主窗后仍可翻页。 |
| [网络授权](../internal/remote/network.go)与[连接](../viewer/app/src/main/java/com/ulleo/ucm/viewer/Connection.kt) | 在获准 IPv4 地址监听 HTTPS，发布 `_ucm._tcp`。定时及请求时复查网卡和默认网关的地址及硬件标识，Windows 另查网络 GUID。[授权与书库设置](../internal/library/viewer_settings.go)共用设置目录身份。启动时通过目录句柄记录最近的现有目录身份，避免 Windows 在首次保存时才按路径识别目录。写入前再次核对，拒绝向[同名替换目录](../internal/remote/library_test.go)写入，再逐级创建缺少的子目录。首次启动时若日志先建好中间目录，核验目录身份和来源边界后沿用。临时文件、发布和清理都通过已核对的目录句柄执行。首次发布用独占链接，以后替换前复核文件身份和内容摘要。读取远程书库记录前即预留两份设置和三个更新文件的物理路径。即使记录损坏导致服务不可用，桌面仍禁止在这些位置建库或打开工作库，含只读打开和别名，见[路径冲突和替换测试](../internal/library/viewer_test.go)。电脑用 macOS 钥匙串或 Windows DPAPI 保护根密钥，按地址签发证书。Viewer 从实际证书计算校验码，以 Android Keystore 保护登录。见[服务测试](../internal/remote/service_test.go)和[重连测试](../viewer/app/src/test/java/com/ulleo/ucm/viewer/ConnectionTest.kt) |
| [协议入口](../internal/remote/http.go)与[登录恢复](../viewer/app/src/main/java/com/ulleo/ucm/viewer/ViewerModel.kt) | `POST /v1/hello`、`login`、`session` 分别处理握手、登录、会话核验。连接与更新、书目与阅读分开协商，目前均为版本 1。电脑进程重启后，持有效凭证的旧书目和阅读请求返回 `changed`，由客户端重新协商。Viewer 重开先展示对应缓存，核验通过才向当前库发请求。阅读协议不兼容时仍可登录及检查更新 |
| [书目](../internal/library/viewer_catalog.go)与[书架](../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/) | 短事务读已提交资料，事务外折叠系列。书目、详情和开册共用系列编号与原始创建时间（保留微秒）生成的引用。每批 256 张卡，游标绑定设备、库和快照，2 分钟过期。完整版本未变仍补取路径清理信息。大书目把前 24 张卡的预览（至多 128 KiB）与完整索引原子写入同一个缓存文件，重开可先显示预览。预览不参与版本确认、最近阅读排序或进度清理。[详情](../internal/library/viewer_detail.go)和封面各自核对版本。手机单列按需补取详情，只有屏中可见的卡片会加入请求队列。详情在核验登记包时以 `local.ArchiveImage` 统计 `members[].pageCount`，不解码图片，不在书目刷新时遍历全库 CBZ。字段缺失按未知处理，兼容旧服务与旧缓存。见[书架与历史测试](../viewer/app/src/test/java/com/ulleo/ucm/viewer/shelf/) |
| [开册与取页](../internal/library/viewer_reader.go)及[客户端阅读器](../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/) | `open` 固定包版本并返回章序、总页数、布局和[图像尺寸](../internal/pagecodec/viewer.go)。v1 新客户端通过 `operation=partial` 请求按需尺寸，`page` 指定落点，`-1` 表示反向过章的末页。桌面先按目录条目计数，再逐页读取图头，长图确定过半或不可能过半时停止，另保证落点尺寸可用。`pages` 中的 `null` 表示未探测，损坏页保留一个区段。后续按页随 `check` 返回 `size`，首次探测后重验当前包，按包版本和文件变更标记缓存尺寸。旧桌面忽略这两个开册参数，旧客户端不请求按需尺寸，两种情况均返回完整表。图头读取上限 256 KiB，按 PNG 的 `eXIf` 与 JPEG、TIFF 方向计算显示区段，映射回原坐标裁剪后仅旋转该段。常见非交错 8 位灰阶、RGB 及带透明通道的 PNG 用[逐行读取](../internal/pagecodec/viewer_png.go)，保留两行和目标区段，仍校验整条压缩流。带调色板、`tRNS`、动画或特殊块布局等 PNG 及其余需要裁剪的格式沿用有像素上限的整图解码。服务端每次 `page` 或 `check` 都重开核验。预开册首次实际取图或复核通过前，仍按新开册门槛让出打包资源。手机和电视沿阅读方向最多准备三个区段，反方向一个，优先解码相邻静态图，动图只缓存压缩数据。含当前页最多缓存五个区段。压缩数据和静态位图合计最多 24 MiB，且不超过应用堆上限的 1/12，正文不落盘。同一开册会话、版本、页码和区段在成功收取或复核后 30 秒内直接复用，跨章、过期重新核验。切后台、前台报错或后台确认失效时清空缓存。后台失败不弹窗，前台重新请求仍失败才提示，连接层撤权和切库仍然立即生效。见[缓存与重试测试](../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/ReaderCacheTest.kt)。前台请求收到 `updated` 时，[阅读状态](../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/ReaderState.kt)只保存重开提示与章、页、图像标识和图内位置，立即撤下画面和滑动预览，关闭本次阅读会话并清空预取。重开中途切后台则恢复提示。断网或电脑忙仍保留画面。通常在画面拼好后再关闭离屏会话，保留当前窗口、滑动预览、失败待重试的册及最近两册，允许同屏跨多章。`close` 或闲置 5 分钟使会话失效。见[服务端测试](../internal/library/viewer_test.go)和[翻页与迟到响应](../viewer/app/src/test/java/com/ulleo/ucm/viewer/reader/ReaderTest.kt) |
| [打包优先](../internal/library/viewer_http.go) | 替换过程中暂停对应册。详情只传卡片编号，需按各册 GID 复核，单本或包含该册的系列返回 `busy`。详情核验失败或 `open`、`check`、`page` 判断不可读时，若请求期间有替换开始则返回 `retry`，以免把短暂缺包或双硬链接状态存入缓存或当作跳章依据。后三个请求核验成功后，若回包前替换计数有变化，再按本次会话核验登记包。换成新版返回 `updated`，其他册打包或原包回滚后复核通过则照常返回。只额外核验一次，期间再发生替换则提示重试。开册通过最终检查才登记会话，写网络响应时不持锁。见[单册重打时的详情、开册和取页测试](../internal/library/viewer_test.go)。批量打包和转换期间先拒绝预取和封面，按转码占用情况暂停开册、跨章和取页。重试由读者发起 |
| [设备授权](../internal/remote/auth.go)与[换库](../internal/library/viewer_bindings.go) | 配置写入 `desktop.yaml` 同级的 `viewer/` 目录。`remote.json` 保存网络、电脑身份和设备授权，密码仅存随机盐和 Argon2id 验证值，设备凭证仅存摘要。`libraries.json` 保存库身份、路径登记和清理证据。书目记录独占路径，开册复核通过后补记当前册，覆盖书架未刷新时直接从详情打开新入库包的情况 |
| [电脑检查更新](../internal/remote/update_check.go)与[选包](../internal/remote/update_github.go) | 开启远程阅读后按本机自然日自动检查，常驻复用网络监视定时器。手动调用 `CheckViewerUpdate` 可在服务关闭时执行。[代理开关](../internal/remote/update_proxy.go)独立保存。每次检查按需读取已保存的 ExHentai 代理，为本轮请求单独设置传输层，不读取 Cookie 文件或恢复书库。切换开关取消当前检查，代理失败不改走直连。HTTP、HTTPS、SOCKS5 和 SOCKS5H 共用地址解析。GitHub 列表接口返回 403 或 429 且剩余额度为零时，在当前进程按本次出口记住重置时间，期间使用[公开发布订阅](../internal/remote/update_feed.go)取得候选标签。订阅不保证按发布时间排序，逐个核验最近的候选清单，按最高兼容构建号选包。只从固定仓库拼接下载地址，切换代理地址后重新查询接口。用 `go test -race ./internal/remote -run 'ViewerUpdateRateLimit|ViewerUpdateProxy'` 复测限流、代理握手和下载。检查、下载和本地验包在后台串行执行，设置页轮询结果。只查固定仓库的已发布标签，按渠道找最新兼容包，限长并核对签名、协议、构建号和摘要。见[合成更新回归](../internal/remote/update_test.go)和[跨日调度](../internal/remote/update_check_test.go) |
| [本机缓存](../internal/library/viewer_cache.go)与[目录保护](../internal/library/viewer_settings.go) | 在设置目录 `viewer/` 下分别用 `update.cache`、`update-preview.cache` 原子保存正式或预览清单与 APK，`update.check` 记录检查尝试时间。每个缓存文件独立加锁。重启先在后台重新验包，导出和更新请求只等待本地核验，不等联网。见[缓存恢复和路径替换测试](../internal/library/viewer_cache_test.go) |
| [电脑更新包](../internal/remote/update.go)与[设备验包](../viewer/app/src/main/java/com/ulleo/ucm/viewer/Update.kt) | 有效登录可请求 `/v1/update/info` 和 `/v1/update/apk`，与导出共用当前最高兼容包，无需打开工作库。若检查与下载之间换包，返回 409 提示重新检查。设备核对长度、摘要、应用标识、签名、版本名和构建号，交系统确认安装。启动时仅清理安装缓存里已安装或更旧的同应用 APK，保留新版和未完成文件 |

**通过内网穿透配对**　未登录时从[连接页](../viewer/app/src/main/java/com/ulleo/ucm/viewer/ConnectionPanel.kt)进入。[普通探测与转发探测](../viewer/app/src/main/java/com/ulleo/ucm/viewer/Computer.kt)共用 TLS 链验证。普通探测核对实际连接 IP，`probeForwarded` 先检查用户填写的两组 IPv4 地址和端口，只连接外网入口，按内网 IP 核对证书。确认校验码前不发 HTTP。确认后用相同的根证书和目标 IP 验证后续连接。

**手动切换**　[Login](../viewer/app/src/main/java/com/ulleo/ucm/viewer/Device.kt) 沿用加密记录中的 `address` 保存原地址，旧记录默认无备用地址。`pastedEndpoint` 只解析用户输入的一组明确地址，不读剪贴板，不发起连接。通过穿透首配、替换或切换时只在 `session` 成功后保存选择。已有配对沿用凭证和缓存目录。用[连接测试](../viewer/app/src/test/java/com/ulleo/ucm/viewer/ConnectionTest.kt)验证地址解析、首配、重开和错误身份零凭证发送，用[界面测试](../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)验证填写、替换、切换和移除。实测时用隔离书库，分别停掉两个入口，确认重试只访问选中地址。

手机的色彩和字号由 [ViewerTheme](../viewer/app/src/main/java/com/ulleo/ucm/viewer/MainActivity.kt) 统一设置，保留系统字体缩放。首连表单在窄屏或大字体时将地址和端口分行，校验码按组换行。见[首连和退出测试](../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)。手机[应用设置](../viewer/app/src/main/java/com/ulleo/ucm/viewer/ConnectionPanel.kt)将连接、界面模式和更新分区，退出登录需二次确认。测试时先取消退出并核对书架和登录仍有效，电视继续走原有遥控器界面。

手机[分类抽屉](../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/CategoryDrawer.kt)用 Material 3 的 `ModalNavigationDrawer` 处理跟手拖动和回弹。背景延伸至状态栏，正文单独留出系统栏区域。为减少第一次拖动的停顿，提前测量搜索框和列表。关闭动画退到不足半个像素时收尾，避免不可见遮罩吞掉第一次点击。关闭时不放置内容、隐藏读屏节点，并复位搜索与焦点。分组星标按 `shelfId()` 分库写入本机偏好。单列停稳后才将可见卡片的页数查询加入队列，同时最多查询两张。再次拖动时不为新出现的卡片排队，仍留在界面中的卡片可以继续处理已排队的请求，避免来回拖动时重复取数。用[书架交互测试](../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/shelf/ShelfScreenTest.kt)核对搜索、收藏顺序、手机和电视取消收藏确认、普通更新只标记手机侧栏的设置且不挤动书架、抽屉双向拖动、三种排版及空书架的下拉刷新、单列统计与离线复用。

[清单](../viewer/app/src/main/AndroidManifest.xml)声明由 MainActivity 处理方向和尺寸变化，保留当前页面并按新视口重排。横划松手复用在途请求，连续快划保留前一次提交，后续位移单独累计，排队翻页保留滑动过渡。同册已确认且已解码的邻页在触摸事件内就能交给界面，排队翻页时预览一就绪就参与绘制。短暂等待时轻拉当前页，超过 160 毫秒才展开中性灰页码占位，正文上不叠加色块。手机沿用 500 毫秒加载提示延迟，有足够占位时将加载圈放在缺口正中，目标页码放在下方。没有正文时整页居中，仍显示当前页且缺口小于 32 dp 时在当前页码旁显示小圈，工具栏展开时跟随顶部页码。放大后只有超过图片左右边缘的位移参与翻页。复核已显示区段时，同一册的多个区段合并为一次检查，跨章分别检查。条漫用 VelocityTracker 记录单指速度，松手后沿用 Compose 列表的减速曲线，复用手指滚动的边界与可见区段检查。再次按下只停止滑行，不误开工具。遇到仍在加载的区段不继续积累位移。条漫首次复核期间只在绘制阶段平移已显示区段，跨页缺口先显示页码，复核通过后才提交位置或拼入新区段。音量键按下立即翻一次，长按按系统阈值启动，每次间隔至少 300 毫秒，等前次请求结束才继续，忽略系统重复按键。见[手机阅读交互测试](../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/ReaderToolsTest.kt)。手动回归时在普通册中间或条漫半屏来回旋转，核对页码、图内位置和返回层级。展开工具、设置后分别用音量键翻页，再关闭开关核对是否交还系统。拖动进度条时只预览目标页，松手才跳转。

[滑动测量](../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/MotionTest.kt)默认跳过。用独立的竖屏 Android 模拟器，先关闭系统的首次全屏提示，设 `ANDROID_SERIAL` 指向该模拟器。以下命令会覆盖模拟器上的调试包，只在隔离环境运行。

```sh
gradle -p viewer :app:assembleDebug :app:assembleDebugAndroidTest
adb -s "$ANDROID_SERIAL" install -r viewer/app/build/outputs/apk/debug/app-debug.apk
adb -s "$ANDROID_SERIAL" install -r viewer/app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk
adb -s "$ANDROID_SERIAL" shell am instrument -w -e motion true -e delay 140 \
  -e class com.ulleo.ucm.viewer.reader.MotionTest \
  com.ulleo.ucm.viewer.test/androidx.test.runner.AndroidJUnitRunner
```

复跑旧版时，在独立目录取出 `0d6feed` 的 `viewer/` 并复制同一份测试。该版手机主题是私有变量，在测试源集同包补一个 `ViewerTheme(false)` 的适配函数，复用旧版 `MainActivity.kt` 的手机配色调用 `MaterialTheme`。对照时固定分辨率、刷新率和模拟器负载，分别以 0、140、260 毫秒模拟取页和复核。加 `-e miss true` 模拟预取失败，比较命中和前台重新加载。测试向实际 Compose 窗口分发触摸事件，用 PixelCopy 采样画面中线。比较首次移动到像素变化的时间、相邻正文出现时间、连续 36 次移动中采到的变化次数，以及 FrameMetrics 的窗口帧耗时。普通单次拖动的像素变化只统计首次移动派发至抬手，帧统计包含抬手后约 40 毫秒。`revealMs` 和 `previewMs` 分别估计横划右边缘开始露出正文与完全显色的时间。`neighbors` 正反向测试采到抬手后模拟延迟再加 260 毫秒，`rapid` 连划测试另记每笔变化和末次抬手后 1.2 秒的过渡。两者同时采样最外侧和内侧的合成色带。检查黑色、旧灰蓝填充、中性灰占位和其他偏色，并用红通道确认确实看到了邻页。暖缓存时正反向长划和短划都应在手指抬起前直接显色。`loadingInPageGap` 暂停下一页响应，检查横划和条漫的加载圈跟随缺口中心，正文到达后消失。新增反馈可用同一份测试复制到 `18b3d52` 的独立副本复现，无需主题适配。`fling` 在 1080 × 2220 竖屏从条漫第 1 页的 80% 开始，测松手后 40–160 毫秒和再次按下后 50–210 毫秒的绿通道变化，核对滑行越过接缝、反向回滚、按停后无漂移且未打开工具，再单击确认工具仍可用。另测从条漫回翻到普通章时不松手继续横拖，确认仍能翻页。实际显示延迟还受屏幕和设备影响。确认四次快速拖动落在第 5 页，条漫已显示区段的移动不等待网络。

### 回归与真机验收

在仓库根目录完成[常规验证](../README.md#测试与验证)和 [Android 构建](#viewer-构建与签名)。以下 Go 命令用合成数据检查并发和书目处理耗时。最后一行只在连接了隔离测试设备或模拟器时运行，覆盖[动图播放与换包后清除旧画面](../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/AnimationTest.kt)及[重开中断后的迟回与进度、同册短末图、滑动与音量键滚到条漫底部时的普通章入口、多册同屏、坏页前的尾部、跨章续读与上下章换包重开](../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/WindowTest.kt)。

```sh
go test -race -count=1 ./internal/remote
go test -race -count=1 ./internal/library -run '^TestViewer'
go test ./internal/library -run '^$' -bench '^BenchmarkViewerCatalog' -benchtime=3x
go test ./internal/pagecodec -run '^TestViewer' -bench '^BenchmarkViewerPNGPart' -benchmem -benchtime=3x
gradle -p viewer :app:connectedDebugAndroidTest
```

[双设备撤权回归](../internal/remote/reading_test.go)用真实导入和打包流程，经回环 HTTPS 验证两台设备不能互用会话，撤权后服务端立即拒绝该设备复核和重新取图。设备本地已确认的正文仍受上述 30 秒复用期限限制。开发期用 API 26 和 37 模拟器联调过登录、独立续读和撤权。回环绕过实际局域网发现，电视入口模拟也无法验证遥控器和电视系统安装限制。书目基准不含网络、解码和渲染。

**正式验收待实测**　按 [#60 的验收路线与性能目标](https://github.com/ulleo/ucm/issues/60)记录设备、系统、版本、网络、初始状态、预期、实得和计时。仅用隔离配置、临时工作库和合成图片，前后核对原件，纯浏览还要比对书目与 CBZ。

1. macOS 接一台安卓手机和一台电视或盒子。分别试发现、手填、拒绝权限和重新登录。用《雨》《四季》《鲸落之夜》核对跨组章序、手机合章第 15 页和电视首章第 2 页独立续读、条漫图内位置、GIF 和动态 WebP 播放次数。电视只用方向、确认和返回。另测断线、撤权、同名换库、搬迁、扫描中断、换包和打包繁忙。
2. Windows 复验开关、授权、发现与手填、登录、读图、重打、撤权、导出和升级。比对两种 Mac 和 Windows 导出、独立下载、局域网更新的 APK 字节。用同签名高构建号完成系统确认和覆盖安装，核对记录保留，另测取消、损坏、错误签名与协议不兼容。
3. 在真机分别测 2,048 册与 10,000 册的首屏、封面、完整索引及缓存启动，再测阅读响应。家中局域网正常阅读每项 20 次至少 19 次达标。外出网络、打包并发和内存压力单列。模拟器和本地构建结果不能替代真机性能、Windows 运行或正式签名升级验收。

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

[路径占用检查](../internal/cbz/paths.go)在每个写入边界重新解析路径。已登记目录达到 32 个时，同时检查来源与目标占用，两项只读检查全部结束后才能返回或修改登记。见[路径和链接变更测试](../internal/cbz/paths_test.go)。

### 目录和全库打包流水线

[`runBatch` 和 `packPipeline`](../internal/library/pack_batch.go) 共用一个 SQLite 连接，按请求顺序规划、处理跳过、发布、提交和恢复。每组最多 16 本。满组首本提交成功后，主循环检查下一组，先排除与本组待提交作品及下一组已有作品重复的 GID 和相同或互相包含的物理路径，再创建临时文件。若需新建以 `.cbz` 结尾的目录，[等到该本的正式轮次](../internal/library/pack_target.go)才创建，防止占用前一本重排后的新名字或备用名。遇到依赖、移动、替换、规划失败或目录登记快照变化即停止向后规划。短组不跨过阻断项。

只提前一组，复用两个写入器和既有转码额度。后台仅写临时包并预刷数据。到组边界时等待写入结束，再并行完整同步并关闭本组临时文件。预写组首本也要复查目标和登记快照。前组回滚或触发器改变资料时，按最新书目、本地原件登记和目标重新判断，失效的临时件走原清理和重打流程。重打单本前须等待写入器空闲。见[重叠与上限测试](../internal/library/pack_pipeline_test.go)、[回滚与路径冲突测试](../internal/library/pack_pipeline_safety_test.go)和[组内同步测试](../internal/library/pack_group_test.go)。

[打包进度](../internal/library/pack_progress.go)按组累计写入字节和进度。提交期间由主循环合并下一组的 `next_group_done` 和 `next_group_size`，切换到该组时接续已有进度，不重复计数。[`wait_ms`](../internal/library/pack_metrics.go) 只计主循环等待准备和同步的耗时。`prefetched` 含跨组提前准备的首本。

[打包指标回归](../internal/library/pack_metrics_test.go)用固定时长核对阶段求和、毫秒换算和最慢项。小样本在 Windows 上可能测得 `write_ms = 0`，实际写入仍须核对 CBZ 文件大小和页数。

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

[设置](../frontend/src/Settings.vue)将「转换图片为 WebP」映射到 `!paths.disable_webp`，缺省开启。[`Configure`](../internal/library/setup.go)在保存当前工作库设置时接受变更，换库沿用已有偏好。单本、目录和全库打包共用 [`writePage`](../internal/library/webp_page.go)。按[图片后缀](../internal/cbz/payload.go)确定收录范围，再按[编码特征](../internal/pagecodec/format.go)识别真实格式。只给图片从 1 起补零编号。已有 WebP 保留原字节。超过 64 MiB 的页流式复制，其他需转换的页调用 [`pagecodec.Convert`](../internal/pagecodec/convert.go)。完整读入但无法转码的页保留原字节，警告经 `PackResult.Skipped` 或任务结果返回。

[单本打包](../frontend/src/PackButton.vue)的主按钮始终调用 `Pack`。右侧箭头展开菜单并提示风险，仅点「强制转换打包」时调用 [`PackForceColor`](../internal/library/pack.go)。关闭 WebP 时菜单禁用该项并提示如何开启。选项随单本任务传入[逐页写入器](../internal/library/webp_page.go)，不写入工作库或设置。WebP 关闭或需要缺源重建时拒绝强制请求。每页先按普通规则处理，只有 `errColor` 进入[静图重试](../internal/pagecodec/force.go)，释放首轮额度后再独占编码预算。成功写入的强制转换页计入 `forced_color_pages`，其他保留页仍显示原因。见[单本操作](../frontend/src/edit.test.ts)、[原件和入库测试](../internal/library/webp_pack_test.go)和[强制转换测试](../internal/pagecodec/force_test.go)。

正文为空、读取不全、解码器检出截断、ZIP 条目或 PNG/APNG 数据块校验失败会让该本失败。遇到尺寸、颜色或动画时长等限制时，[`CopyPNG`](../internal/pagecodec/png.go) 逐块核对 CRC，检查图像数据、动画帧数和结束块。超过 64 MiB 的 PNG/APNG 边复制边校验，只用 32 KiB 缓冲区，无需解码像素。开启转码时，写包前从 64 字节前缀检查已有 WebP 的首块长度和可见的图像头，未识别到其他格式的 `.webp` 也须通过。已有 WebP 在复制和[旧包盘点](../internal/library/webp_archive.go)时都检查 RIFF 声明长度。声明长度超出实际大小时，规范编号的旧包也会列为异常。见[回退测试](../internal/pagecodec/convert_test.go)、[动画测试](../internal/pagecodec/png_test.go)和[损坏页测试](../internal/library/webp_batch_test.go)。

仅对无法识别格式的正文页，[`unknownPage`](../internal/pagecodec/format.go) 检查开头最多 64 字节和末尾 2 字节。开头全零或以 JPEG 结束标记 `FF D9` 结尾时，整页转换和超限流式复制都返回错误。除文件头缺失或损坏的 `.webp` 外，其他未知格式仍保留原字节并警告。该检查在写入临时包时完成，盘点和备份还原沿用原有核验规则。见[流式打包测试](../internal/library/webp_pack_test.go)和[全库打包、试转与正式转换测试](../internal/library/webp_batch_test.go)。

[桌面构建](../package.mjs)、开发启动及桌面测试使用 `nodynamic,nativewebp`。[构建脚本](../native-webp.mjs)通过 Go 模块缓存获取 libwebp 1.6.0 并核对校验和，用 Go overlay 把 C 源交给 cgo 同架构静态编译，随应用分发 COPYING。Windows 的 libwebp 初始化路径没有 pthread 锁，首批编码前先单次初始化有损、无损和透明通道处理，之后按页并行。[原生编码](../internal/pagecodec/encode_native.go)一次导入 NRGBA 像素，复制输出后释放原生缓冲区。普通 `go test` 沿用 [Go 编码](../internal/pagecodec/encode_go.go)。[编码对照测试](../internal/pagecodec/encode_native_test.go)比较新旧编码字节和透明像素。

[编码](../internal/pagecodec/webp.go)采用质量 90、Method 0。JPEG 和支持的 [AVIF、HEIC/HEIF、JXL 静图](../internal/pagecodec/modern.go)使用有损模式，其余可转码的输入使用无损模式。[元数据处理](../internal/pagecodec/metadata.go)应用方向并保留支持的 RGB ICC 配置。GIF、APNG [逐帧合成](../internal/pagecodec/animation.go)，写入完整画布、毫秒时长和播放次数。无法精确表示的时长、无法可靠保留的多帧或色彩格式会回退。

阅读、封面、日常打包和旧包转换使用 Go 1.27 的 `image/jpeg`，由标准库按分量独立展开采样并解码熵数据。旧版 Go 会拒绝 Cb、Cr 采样不同的三通道图片。[JPEG 检查](../internal/pagecodec/jpeg.go)只对这种采样和单本强制重试增加扫描段检查，核对分量与量化表，防止重复扫描或丢弃尾部数据。渐进式页面在使用量化表后再次定义同一张表时，内容相同可继续，表值变化保留原件，无效表报错。Go 1.27 对带重启标记的非对称采样渐进式 JPEG 仍可能丢失同步，遇到该组合保留原图。阅读和转码仍各自检查像素上限。见[两种采样方向和异常输入测试](../internal/pagecodec/jpeg_test.go)。

JPEG 的 APP1 和 PNG/APNG 的 eXIf 共用 `metadata.tiff`。内嵌 EXIF 的标签 274 仅在计数为 1、类型为 SHORT 或 LONG 且值为 0 时视为未指定方向。按字节序读取完整字段，含零值的重复方向、非零 LONG 和其他异常值仍回退。ICC、附加数据、独立 TIFF 和其他容器的检查规则保持不变。[方向回归测试](../internal/pagecodec/convert_test.go)将结果与相同像素、无方向标签的 WebP 逐字节比较。

[灰度 ICC](../internal/pagecodec/gray_icc.go)只处理可确认为单通道的 8 位解码结果。按 [ICC 规范](https://archive.color.org/specification/ICC.1-2022-05.pdf)解析 v2、v4 的 GRAY/XYZ 配置，限单一 `kTRC` 的线性、Gamma、单调采样曲线及 v4 参数函数 0。采样点在线性亮度上插值，再按 [sRGB 传递函数](https://registry.color.org/rgb-registry/srgb)生成 256 项映射表。在解码缓冲区内转换，输出使用 WebP 默认 sRGB，不再附加灰度 ICC。PNG 的 iCCP 和 eXIf 均可提供配置，普通转换发现重复配置时保留原图。单本强制转换可舍弃冲突的配置。[原图预览](../internal/pagecodec/preview.go)共用映射，无法应用时仍可按原像素预览。见[灰阶、配置异常和预览测试](../internal/pagecodec/gray_icc_test.go)。对照有损结果时，分别比较同尺寸图像的 8 位 sRGB 灰度均值、标准差和逐像素误差。

[写入 CBZ](../internal/library/pack_archive.go)时从已打开的原件或 ZIP 条目传递文件信息，并行页随结果保留自己的时间。优先使用有效扩展时间。没有可用的扩展时间时，校验 DOS 日期并保留原钟面时间。ZIP 条目仍按 64 位长度核对，避免将空附件的占位值当作真实大小。无有效时间的页和附件、新生成的描述取本书打包时间。旧包主动转换仍直接复制原描述和目录。见[原件、旧包及缺源重建的时间测试](../internal/library/webp_pack_test.go)。

[从 CBZ 恢复后重建](../internal/library/target_scan_test.go)和[移除后重新打包](../internal/library/remove_version_test.go)的测试用 [`checkRepackedCBZ`](../internal/library/pack_test.go) 按顺序核对条目、内容和原有图片及附件的修改时间。新生成的 `ComicInfo.xml` 可有不同的打包时间，XML 内容仍须逐字节一致。回收站里的旧包仍按整包字节比较。

[GIF 合成](../internal/pagecodec/gif.go)跟踪首帧及清屏后可能露出的背景区域，恢复上一帧时保留原区域。图形控制扩展只作用于下一帧，无此扩展的帧按默认方式保留画面。对应帧未声明透明索引且背景未被不透明像素完全覆盖时保留原 GIF。用 [TestGIFBackground](../internal/pagecodec/convert_test.go) 验证局部首帧、清屏、恢复、完整覆盖与透明索引。

转码边长最多 16383 像素，画布像素数上限取物理内存字节数除以 `6 × 112` 与 `32 × 1024²` 的较小值，内存未知时取 `8 × 1024²`。[动画转码](../internal/pagecodec/animation.go)对每帧合成完整画布，最多 1024 帧，画布面积乘以帧数最多 `64 × 1024²` 像素。

[播放](../internal/pagecodec/preview.go)独立限制为 1024 帧。APNG 和动态 WebP 的累计画布上限为 `64 × 1024²` 像素，原件 WebP 深度扫描沿用动态 WebP 的播放判定。[GIF 结构检查](../internal/pagecodec/gif.go)累计各帧描述符的矩形面积，播放最多 `96 × 1024²` 像素。WebView 仍可能缓存合成帧，画布面积乘以帧数也受限。画布不超过 `1024²` 像素时上限为 `448 × 1024²`，否则为 `96 × 1024²`。阅读单页限制仍生效。见 [TestGIFPlaybackBudget](../internal/pagecodec/preview_test.go)。

[并行转码](../internal/library/webp_page.go)由日常打包、试转和正式转换共用。单本按顺序读完每个输入，后台只处理独立的图片字节。每本排队和转码中的输入合计最多 64 MiB。所有写入器共用页数限制，结果写入或丢弃后才释放名额。名额不足时先处理本书最早的一页，避免两本互等。前面还有未完成的页时，不超过 2 MiB 的已有 WebP 可以使用同一队列等候写入，避免打断后续转码。其他已有 WebP 仍直接流式复制。附件和流式复制的图片写入前先写完前面的页。见[双本、旧包、警告顺序和失败归属测试](../internal/library/webp_parallel_test.go)。

[编码器](../internal/pagecodec/convert.go)的并发像素预算取单页像素上限的一半与 `12 × 1024²` 的较小值。每 `2 × 1024²` 像素允许一路，至少一路，最多取 6 与 `GOMAXPROCS` 的较小值。`GOMAXPROCS < 4` 时只用一路。实际编码按画布像素数共享预算，原生 JPEG 每 3 个像素计 1 个单位并向上取整，其余每像素计 1 个单位。动画、输入超过 32 MiB 或单页消耗达到预算时独占。超过并发预算但仍符合单页限制的图片可正常转码。见[像素预算测试](../internal/pagecodec/budget_test.go)。比较耗时和进程峰值内存时用 `node package.mjs --test`，按场景启动独立进程。Go 的分配统计不包括 C 内存。

### 旧包转换与还原

[选择与确认](../frontend/src/WebPDialog.vue)通过 [WebP 调用](../frontend/src/webp.ts)传递盘点任务编号和明确勾选的 GID。首次加载盘点结果、进入或退出确认页时，焦点移到静态标题。标题用 `outline-none!` 隐藏外框，按 Tab 后首个可用控件仍显示焦点框。[任务栏](../frontend/src/TaskBar.vue)从事件和快照显示进度、警告和统计。

旧包盘点和转换按阅读器与封面共用的 [`ArchiveImage`](../internal/local/reader.go) 判定正文页。EhViewer 旧包中的隐藏文件、`__MACOSX` 目录内文件和路径含 `..` 分量的文件即使带图片后缀，也只按附件原名原样复制，不占页码。遇到 [WebP 长度不足](../internal/pagecodec/format.go)时，盘点报告包内文件名、从 1 开始的正文页码及声明和实际字节数。见[附件与页序测试](../internal/library/webp_attachments_test.go)。

异常行的「查看详情」关闭弹窗并把 GID 传给[漫画列表](../frontend/src/LibraryBrowser.vue)的 `showDetail`。直接打开详情，不重查列表，不清空盘点选择。先前发起的搜索返回时保留新打开的详情。见[异常跳转与返回测试](../frontend/src/WebP.test.ts)。

| 阶段 | 读取与提交边界 |
| --- | --- |
| [盘点](../internal/library/webp_inventory.go) | 先查目标书库冲突，再并行核对当前库已入库作品的归属、路径、描述、CRC 和内容。缺少成品指纹时只兼容旧 EhViewer 包。为待转换项记录整包校验和，连重新压缩也会使确认失效。最近一次成功盘点只留在服务内存，切库或退出后重扫 |
| [试转与正式转换](../internal/library/webp_batch.go) | 重验所选包，按[原包页序](../internal/library/webp_archive.go)转换。试转在系统临时目录生成并清理结果。正式转换在原包旁准备临时文件，有变化才核验、按需备份并通过 `finish` 逐本提交。发布前再次核对旧包、临时包和备份或免备份条件 |
| [备份](../internal/library/webp_backup.go) | 核对实际原件和包内内容，证据不足就先独立复制旧包并校验。记住备份根目录前重新解析设置目录，[防止设置覆盖工作库或写入当前及历史来源、书库和备份目录](../internal/library/webp_backup_test.go)。`.ucm-webp-backups` 标记专用目录。以 `.cbz.bak` 隔离副本，在提交登记的同一事务中保存还原依据 |
| [还原](../internal/library/webp_restore.go) | 校验备份、转换后的整包、GID、目标书库、相对路径和工作库记录版本。复核临时副本后按同一发布流程恢复旧包及其指纹，保留备份 |

切换标签的手动保护或调整系列排序时，`manga.updated_at` 和 ComicInfo 可能都不变。备份登记还会按本书 GID 记录标签来源和各系列的排序值，分别按关联 ID 和系列 ID 排列。还原前和发布事务中都要复核这些值。见[还原冲突与复扫测试](../internal/library/webp_restore_test.go)。

[`commitArchive`](../internal/library/pack_catalog.go) 在 WebP 转换和还原事务首次写入前读取本地作品已确认的原件指纹。缺少指纹时才从转换前的正式包或还原临时包补存已核验的原件指纹，避免覆盖用户确认的新版。补存后立即读回核对，防止触发器跳过补存却写入其他记录，使总写入行数仍符合预期。补存和备份登记各计一次预期写入，避免每备份一本就重读全库路径。

触发器额外写入时，提交前用 [`cbz.Load`](../internal/cbz/book.go) 重读本书的来源路径、入库状态与路径、系列数、候选路径和 ComicInfo，逐项比对替换前的记录。所属书库、本地原件指纹、成品指纹和新增备份登记也须符合预期。不符时回滚并停止，见[转换与还原故障测试](../internal/library/webp_batch_test.go)。其他作品的路径占用仍由原有的目录缓存刷新处理。

首次盘点按书并发，并发数取 8、`GOMAXPROCS` 和作品数中的最小值。各本共用只读冲突索引和同一个数据库连接，按完成数报告进度，按 GID 原序返回。见[进度与缺包测试](../internal/library/webp_inventory_test.go)。

[盘点读取](../internal/library/webp_inventory_reader.go)先读 ZIP 目录和描述，再用 128 KiB 缓冲顺序读取正文和附件。页名不符合 WebP 编号规则时，读取压缩数据的同时计算整包 SHA-256，按物理顺序覆盖前向间隔和包尾。向后回读的条目单独按位置读取。页名符合规则时可跳过较大的间隔，照常校验各条目和图片文件头，发现非 WebP 页再补算整包摘要。本地包的两个内容指纹共用每个条目的摘要。见[读取量、大间隔、乱序及伪后缀测试](../internal/library/webp_inventory_reader_test.go)。

试转和正式转换开始时，[复核书库变化](../internal/library/target_inventory.go)重新列举全部路径，按现有文件重算冲突。WebP 盘点只缓存成功读出的单个 GID 和[文件版本](../internal/local/version.go)。文件的修改和状态变更时间都要早于盘点开始的那一秒，读取前后版本一致。复核时 macOS 用文件状态、Windows 用文件句柄核对版本。新增、变化、描述异常、时钟回退或卷不支持时重读描述。目标书库扫描及备份还原不使用此缓存。见[复用计数测试](../internal/library/webp_inventory_test.go)。

所选旧包单独核对当前登记、ComicInfo 和整包校验和，再由 [`convertWebP`](../internal/library/webp_archive.go) 在写入临时包时同步核对各条目 CRC 和盘点时的内容指纹，省去转码前单独解压一遍正文。新包仍独立验包。见[同编号冲突、整包变化及停止测试](../internal/library/webp_batch_test.go)。

[旧包转换流水线](../internal/library/webp_pipeline.go)只在当前临时包写入成功且内容有变化时启动。主循环先为下一本核对登记并独占创建临时文件，后台只负责读包和转码写入，与当前本的同步、验包及正式转换的备份、发布重叠。提前准备遇到单本问题时等到该本再尝试，需停批的系统错误保留到该本报告。交接时检查文件版本、目标路径和 SQLite 变更，登记失效时清理临时包并重新核对，即使提前写入时报过单本错误也按最新登记判断。无法用盘点记录确认文件版本时，再比对整包校验和，避免误备份同大小、同修改时间的换版文件。同步、验包、按需备份、提交和统计都留在主循环。见[顺序、停止、回滚与登记变化测试](../internal/library/webp_pipeline_test.go)。

遍历每项前检查停止请求。复核中止时丢弃不完整的冲突索引，保留所选总数，不保存备份目录。开始逐本转换后在两本之间响应停止，取消提前写入，等在途页面结束后核对文件身份并清理临时包。单本损坏或独立备份失败时保留旧包并继续，书库或备份盘离线、设备不可用、磁盘空间或配额不足、工作库提交失败时停止整批。

包体大小、保留原图页数和对应提示只汇总成功和跳过的作品。提交失败时报告失败原因，已写入的永久备份仍计入占用。正式操作的净节省为转换前字节数减去转换后字节数和新增备份字节数。

### 验证与样本

[《四季》WebP 验收](../acceptance/webp_test.go)用不同半透明像素标记 EhViewer、ZIP、图片目录和合并目录的页面。逐页解码后核对顺序，断开来源后验证标签编辑、试转和备份，再从正式书库恢复并接回原件，在原工作库还原旧包。[打包与指纹测试](../internal/library/webp_pack_test.go)从实际 CBZ 解码比原图更大的 WebP，逐像素核对细字和网点。另见[转换与故障测试](../internal/library/webp_batch_test.go)及[选择和确认测试](../frontend/src/WebP.test.ts)。

```sh
node package.mjs --test ./internal/pagecodec ./internal/library ./acceptance
node package.mjs --test ./internal/pagecodec -run '^$' -bench '^BenchmarkSamplePages$' -benchtime=1x -benchmem
```

下表是替换前的 Go 编码基线。在 Apple M4、Go 1.26.12 上对[合成细线、网点、渐变和动画](../internal/pagecodec/samples_test.go)各运行一次。JPEG 的 RGB PSNR 以解码后的输入为基准。分配量是累计分配，峰值内存和实际书库的体积变化需另测。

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
| [只读打开](../internal/library/library.go) | `Open` 只浏览整理库，不升级或替换已保存的工作库设置。拒绝存在未合并日志的数据库。Viewer 与日志共用一次来源扫描，只读浏览时确认缺少 `source_path` 列才跳过逐册来源，仍检查 `config` 的本地来源，见[只读精简库测试](../internal/library/viewer_test.go) |
| [从旧库导入](../internal/library/import.go) | 先制作并核验备份，再从备份恢复到新文件。只在副本上[升级](../internal/library/upgrade.go)，按 GID 核对升级前后的 `source_path` 与 `packed_path` |
| [在当前工作库保存新书库目录](../internal/library/archive_root.go) | `saveLibrarySwitch` 不打开新目录的 CBZ。登记在其他书库的已入库作品转为待重打，旧归属和路径保留。用户之后可扫描目标书库，或逐本打包重新登记 |
| [打开或导入另一工作库](../internal/library/setup.go) | 工作库或目标路径变化、存在已入库记录且书库可访问时，`activate` 可调用 `verifyLibrarySwitch` 核验异库登记。单独导入没有旧配置的数据库时保留原状态 |

写入、回滚和清理都要保护[当前与历史来源](../internal/library/sources.go)，包括 EhViewer 下载源和本地来源。通过[路径检查](../internal/safepath/)解析物理路径和别名，防止目标与来源相同或互相包含。测试仅用隔离的合成数据。

**服务调用**　[桌面入口](../main.go) 注册 `library.Service`、`library.Dialogs`、`main.Reader` 和 `remote.Service`，名称与 [Wails 绑定](../frontend/src/bridge.ts) 一致。前端从[作品操作](../frontend/src/library.ts)、[后台任务](../frontend/src/taskApi.ts)、[阅读窗口](../frontend/src/reader.ts)和[远程阅读](../frontend/src/remote.ts)调用对应方法。

**从任务结果打开详情**　[任务消息](../frontend/src/TaskMessage.vue)在纯文本中识别行首、扫描分项、WebP 作品名后和本地登记提示中的完整 GID，保留原文及换行。[任务栏](../frontend/src/TaskBar.vue)和[本地预览](../frontend/src/LocalPreviewDialog.vue)通过主窗口调用 [LibraryBrowser.showDetail](../frontend/src/LibraryBrowser.vue)，无需先查询列表。打开详情时隐藏本地预览并保留选择。见[任务结果测试](../frontend/src/tasks.test.ts)及[预览返回测试](../frontend/src/LocalSources.test.ts)。

**事务与进度**　[前台写入](../internal/library/write.go)与[后台任务](../internal/library/tasks.go)共用写锁。任务期间其他写入和切库请求会被拒绝，浏览通过 `readSnapshot` 读取已提交数据。扫描整批提交，批量整理、网络刷新和打包逐本提交。前端[接收任务事件](../frontend/src/tasks.ts)，按任务编号和序号过滤过期消息，静默 5 秒后补查快照。正常退出等待写入完成，重开可恢复最近一次未读结果。

**警告和错误**　[前端任务状态](../frontend/src/tasks.ts)在内存中按后台任务类型或单本 GID 保留警告和错误。组内按类别和原文去重，后续成功不清除，切库或退出时清空。[会话问题列表](../frontend/src/TaskIssues.vue)单独渲染，更新进度时无需遍历旧消息。保留这些消息不影响 `taskSeen` 和未读结果恢复。[任务栏](../frontend/src/TaskBar.vue)的操作按钮只对应当前任务。「关闭提示」只收起当前结果，「清除警告和错误」清空所有后台任务的警告和错误。[单本打包](../frontend/src/PackButton.vue)与[移除当前 CBZ](../frontend/src/RemoveArchive.vue)共用详情提示区，点「清除此书的警告和错误」只清除当前 GID 的消息。见[任务结果测试](../frontend/src/tasks.test.ts)和[单本操作测试](../frontend/src/edit.test.ts)。

[原件 WebP 检查](../internal/library/source_webp.go)在核对登记后一次取出关联，提交扫描事务后再读原件。按作品并发，按 GID 和阅读页序合并报告。[`OpenPages`、`InspectPage`](../internal/local/reader.go)沿用阅读范围，最多预读 64 字节，识别为 WebP 且不超过 24 MiB 才从同一流继续读取。完整读取的 ZIP 页校验 CRC。[`CheckWebP`](../internal/pagecodec/check_webp.go)核对数据块、画布和帧尺寸，按阅读器限制解码，共用转码像素预算。超过播放限制的动画继续核对帧头，安全时解码首帧。原件检查阶段按已完成作品数上报进度。结果和日志的 `source_webp.checked` 包含 `damaged` 页，`unverified` 按未核验的作品或页面计数。未启用时省略整项。见[原件核验测试](../internal/library/source_webp_test.go)、[按需读取测试](../internal/local/reader_test.go)和[帧损坏测试](../internal/pagecodec/check_webp_test.go)。

[任务栏](../frontend/src/TaskBar.vue)将扫描消息与计数分行，按阶段显示 `current / total`。同步 EhViewer 时先按下载目录计数，再按工作库记录计数。深度扫描的 `total` 仅统计同步的下载目录，`ehv_archives` 和 `local_archives` 分别统计纳入核对的两类登记包，`verified` 仅统计完整通过的包。[书库盘点](../internal/library/target_inventory.go)在一次遍历中对遇到的 CBZ 单独编号，`total` 为 0 表示总数未知，遇到不可读文件也不重复编号。[目标扫描](../internal/library/target_scan.go)随后按候选文件、入库登记分别上报当前序号，两者都可能包含未通过核验的项。任务结果中的 `total` 仍为候选文件总数。验证见[目标书库扫描测试](../internal/library/target_scan_test.go)。

[阶段估算](../internal/tasks/estimate.go)在合并事件前取本阶段首次上报为起点。上报已完成数的阶段从 0 开始，进入一项时上报序号的阶段从 1 开始。进度推进且用时至少一秒后，按已完成项的平均用时计算预计结束时间，随事件和快照返回 Unix 毫秒值 `estimated_end_ms`。总数变化、变为未知或计数回退时放弃旧估算。只更新文案不会延长预计时间。[倒计时](../frontend/src/TaskRemaining.vue)在前端刷新，不增加后台查询。[批量和全库打包](../frontend/src/PackProgressBar.vue)使用整批的 `fraction` 和 `elapsed_ms`，至少三秒且已有进展才估算。重载时根据打包进度的 `reported_at_ms` 扣除上次上报后的等待时间。已请求安全停止的 WebP 任务通过[任务快照](../internal/library/tasks.go)恢复等待停止状态，隐藏整批估算。见[阶段计时测试](../internal/tasks/estimate_test.go)和 [WebP 停止测试](../frontend/src/WebP.test.ts)。

验证见 [切换书库](../internal/library/archive_root_test.go)、[来源保护](../internal/library/protection_test.go)、[任务中浏览](../internal/library/concurrent_test.go)、[进度与结果](../frontend/src/tasks.test.ts) 和 [工作库验收](../acceptance/workflow_test.go)。运行方式见 [README 的测试与验证](../README.md#测试与验证)。
