# ucm 开发速查

[应用介绍与快速上手](../README.md) · [操作手册](operations.md) · [领域规则与取舍](agents/domain.md) · [开发约定](../AGENTS.md)

| 开发任务 | 入口 |
| --- | --- |
| 开发桌面应用 | [本地构建与启动](#本地构建与启动) · [功能实现与回归测试](#功能实现与回归测试) |
| 验证改动 | [测试与验证](#测试与验证) · [启动和工作库恢复](#在本地验证应用启动和工作库恢复) · [GitHub Actions](#github-actions) |
| 排查性能 | [定位扫描或打包耗时](#定位扫描或打包耗时) · [保存和打包基准](#运行保存和打包基准测试) · [WebP 样本](development/packing.md#验证与样本) |
| 发布桌面版或 Viewer | [版本与发布](#版本与发布) · [安装包与校验](#安装包与校验) · [清单签名](#发布签名与验包) |
| 开发 Android Viewer | [Viewer 构建与签名](#viewer-构建与签名) · [本机环境核对](#本机环境核对) · [验证与试用](#验证与试用) · [真机验收](development/reading.md#回归与真机验收) |

## 功能实现与回归测试

追溯需求和决策见[桌面功能地图](https://github.com/ulleo/ucm/issues/19)和 [Viewer 决策地图](https://github.com/ulleo/ucm/issues/41)。

| 专题 | 按问题定位 |
| --- | --- |
| [扫描、编辑与整理](development/library.md) | [状态和分组](development/library.md#状态和分组) · [首扫、复扫和清理](development/library.md#扫描和建档) · [手机增量同步](development/library.md#手机增量同步) · [标签来源与刷新](development/library.md#标签和编辑) · [批量范围与系列归属](development/library.md#整理和系列) |
| [桌面与远程阅读](development/reading.md) | [桌面书架](development/reading.md#桌面书架) · [独立阅读窗口](development/reading.md#浏览漫画) · [远程服务与授权](development/reading.md#远程阅读开发与验收) · [书目查询](development/reading.md#书目与查询) · [取图与缓存](development/reading.md#取图与缓存) |
| [CBZ 打包与恢复](development/packing.md) | [路径、内容与写入](development/packing.md#从整理记录到-cbz) · [批量打包](development/packing.md#目录和全库打包流水线) · [校验范围](development/packing.md#校验能证明什么) · [接回原件](development/packing.md#接回原件) · [WebP 转换](development/packing.md#webp-转换) |
| [工作库和后台任务](development/workspace.md) | [设置与启动](development/workspace.md#设置与启动) · [备份与恢复](development/workspace.md#备份与恢复) · [切库与来源保护](development/workspace.md#工作库读写边界) · [任务事件与进度](development/workspace.md#服务与后台任务) |

桌面端使用 Go、Wails 3、Vue 3、TypeScript 和 Tailwind CSS。[主程序](../main.go)注册 Wails 服务，[前端](../frontend/src/)通过 [bridge.ts](../frontend/src/bridge.ts) 调用 [Go 业务代码](../internal/)。[Android Viewer](../viewer/) 使用 Kotlin 和 Jetpack Compose。界面和桌面打包共用[图标源文件](../frontend/public/ucm.svg)，配色、构图和缩放检查见[图标设计](app-icon.md)。

## 本地构建与启动

准备 Go 1.27 或更高版本、Node.js 22 和 npm。Go 和 npm 依赖均在仓库根目录管理。以下命令从根目录运行。

| 目标平台 | 环境要求 | 本机产物 |
| --- | --- | --- |
| macOS 13.0 及以上 | Xcode 命令行工具 | `build/ucm.app`，临时签名，未公证 |
| Windows x64 | 构建需要支持 cgo 的 x64 MinGW-w64 GCC，运行需要 WebView2 | `build/ucm.exe`，无发行签名 |

先运行 `npm ci` 安装依赖，再按用途选择[命令](../package.json)。

| 用途 | 命令 | 结果 |
| --- | --- | --- |
| 开发调试 | `npm run dev` | 构建前端并启动应用 |
| 仅构建前端 | `npm run build` | 检查类型并生成 `frontend/dist/`，首次编译 Go 或修改前端后要先生成这份嵌入资源 |
| 桌面打包 | `npm run package` | 构建前端和当前架构的应用，双击上表中的产物即可启动 |

首次构建桌面应用时，[构建脚本](../native-webp.mjs)通过 Go 下载并缓存固定版本的 libwebp 源码。应用内置编码器，可离线使用。桌面开发无需 Android 工具。配置了[试用签名环境](#验证与试用)的维护者 Mac 打包时会复用或生成匹配当前源码的 Viewer 试用包。

旧仓库副本可用 `git remote set-url origin https://github.com/ulleo/ucm.git` 将远端改为 [ulleo/ucm](https://github.com/ulleo/ucm)。SSH 地址为 `git@github.com:ulleo/ucm.git`。

## 测试与验证

常规测试只用隔离的合成数据，默认不启动桌面应用。先按[本地构建与启动](#本地构建与启动)安装依赖。版本测试用 Git 命令行在临时目录创建独立仓库。要覆盖 Viewer 清单签名测试，请将 `JAVA_HOME` 指向 JDK 21 并将其 `bin` 加入 `PATH`，缺少 `JAVA_HOME` 时会跳过相关用例。

```sh
npm test
npm run build
go test ./...
go vet ./...
node package.mjs --test -count=1 ./...
```

最后一行通过[桌面打包入口](../package.mjs)加上 `nodynamic,nativewebp` 构建标签，按桌面应用的原生编解码配置再测一次。Android 另按[验证与试用](#验证与试用)检查。

### 在本地验证应用启动和工作库恢复

[工作库测试](../acceptance/workflow_test.go)在临时目录创建 8 本合成漫画，验证只读浏览、备份与恢复、扫描、编辑和分组。测试关闭 WebP 转换以对照旧版打包结果，按 GID 核对源路径与目标路径。默认设置下的跨来源打包、页序、图片内容、根级 `ComicInfo.xml`、试转、转换、接回原件与还原见[《四季》WebP 验收](development/packing.md#验证与样本)。

要额外验证启动，先运行 `npm run package`。等正在使用的 ucm 实例退出、释放单实例锁后，再选择对应命令。环境变量只对本次命令生效。

| 终端 | 命令 |
| --- | --- |
| macOS | `EHV_TEST_LAUNCH=1 go test -count=1 ./acceptance` |
| Windows PowerShell | `cmd.exe /c "set EHV_TEST_LAUNCH=1&& go test -count=1 ./acceptance"` |

[启动测试](../acceptance/launch_test.go)在导入和整理后各启动一次应用。每轮等本次启动的 WebView 成功调用 `Resume` 再请求退出，最后核对启动日志和系统版本字段。macOS 另查签名和最低系统版本，Windows 另查本进程的可见主窗口。只需验收一次启动和 Viewer 端口时，在上面的命令中为 `go test` 加上 `-run ^TestDesktopSmoke$`。

[Windows 验收](../acceptance/launch_windows_test.go)和 [macOS 验收](../acceptance/launch_unix_test.go)在每轮启动前记下日志位置。只认新增完整日志行中的 `app_start` 和同会话的 `Resume/ok`，避免在界面就绪前按固定时间关窗。启动等待最多 65 秒，退出另限 30 秒。恢复报错、超时或提前退出时报告轮次和失败阶段。用 [TestWaitForRestore](../acceptance/launch_ready_test.go) 验证迟到的日志、旧会话、错误和超时，用开启启动验收的 `TestSwitchAndRestore` 验证实际应用。

两次启动共用隔离的 `APPDATA/ucm.exe`。主进程退出后 WebView2 仍可能写入。Go 清理临时目录前先清理这个目录，仅对目录非空、共享冲突和拒绝访问每 100 毫秒重试，最长 5 秒。持续占用和其他错误会让验收失败。用 `TestWebViewProfileCleanup` 验证重试边界。

### 定位扫描或打包耗时

在[本机日志](operations.md#设置文件与日志位置) `logs/activity.jsonl` 中按时间找到 `action`，再按任务编号 `data.task` 串起 `task_start`、`task_progress` 和 `task_end`。[后台任务](../internal/library/activity.go)首次报告进度时写入一条记录，之后每隔至少 10 秒记录一次新进度。

| `phase` | 对应扫描 |
| --- | --- |
| `local_preview` | 本地快速扫描并预览 |
| `local_apply` | 确认后的复核与写入 |
| `scanning` | EhViewer 快速扫描 |
| `deep_scanning` | 两类来源的深度扫描 |
| `target_scanning` | 扫描目标书库 |

扫描结束时，`verified` 只统计通过完整内容校验的 CBZ。启用原件检查时，另用 `source_webp` 记录已检查、损坏和未核验的数量。详见[扫描检查与进度估算](development/workspace.md#扫描检查与进度估算)。

批量和全库打包另写 `pack_summary`。[`data.metrics`](../internal/library/pack_metrics.go) 含页数、字节数、最慢作品的输入序号、失败阶段和各阶段耗时。**整批用时看 `elapsed_ms`。** `wait_ms` 只计主流程实际等待写入和同步的时间，排除与[上一组入库](development/packing.md#目录和全库打包流水线)重叠的部分。`write_ms` 和 `sync_ms` 分别按作品累加，不能与等待时间相加。

### 运行保存和打包基准测试

依次测量[保存与首次打包、重建整套书库](../internal/library/performance_test.go)和[批量打包大文件](../internal/library/pack_throughput_test.go)。测试用临时合成数据，结果受磁盘和文件系统影响。

```sh
go test ./internal/library -run '^$' -bench '^BenchmarkLibraryWrites$' -benchtime=3x -benchmem
go test ./internal/library -run '^$' -bench '^BenchmarkRebuildLibrary$' -benchtime=1x
go test ./internal/library -run '^$' -bench '^BenchmarkBatchPackLargePages$' -benchtime=1x -count=5
```

### GitHub Actions

开发分支推送、创建和更新 PR 都不会自动运行这些工作流，日常 PR 使用本地验证结果。原生依赖、跨平台兼容性或构建脚本变更可手动验证。选择分支运行相应工作流，或将 `gh workflow run viewer.yml --ref 分支名` 中的工作流文件名和分支名换成实际值。

| 工作流 | 推送到 `main` 时的触发条件 | 验证范围 |
| --- | --- | --- |
| [Checks](../.github/workflows/checks.yml) | 每次推送 | Linux 上配置 JDK 21，执行[发布检查规则测试](../.github/scripts/main-tests.test.mjs)、前端测试与构建，运行 `./internal/...` 和 `./acceptance` 的 Go 测试和静态检查 |
| [Viewer](../.github/workflows/viewer.yml) | 改动 `viewer/**`、`viewer-*`、`.github/workflows/viewer*.yml` 或 `version.mjs` | 一次 Gradle 调用运行单元测试、编译设备测试、构建未签名 Release APK。日常与手动运行均不分发 APK，也不在模拟器执行设备测试 |
| [Desktop](../.github/workflows/desktop.yml) | 仅改动 `viewer/**`、`viewer-*`、`.github/workflows/viewer*.yml`、`README.md` 或 `docs/**` 时跳过 | 默认在 Intel Mac 和 Windows 上并行构建。每个平台只执行一次 [TestDesktopSmoke](../acceptance/desktop_smoke_test.go)，验收应用启动和 Viewer 服务端口。一端失败时另一端继续，发布要求两端都通过。日常和手动构建都跳过内嵌 Viewer 作业 |

两端日常构建可并行，改动共用的 `version.mjs` 会同时验证两端。每个工作流收到新的 `main` 推送时取消被取代的日常运行。手动任务和分支重跑按运行编号隔离，标签发布共用独立并发组。

手动运行 `gh workflow run desktop.yml --ref 分支名` 默认使用 `native`，可按架构下载[开发版安装包](#安装包与校验)，产物名含提交号。Windows 使用 `windows-2025-vs2026`。手动、主分支和标签构建都只在隔离的空工作库中启动一次打包应用，等界面就绪后正常退出。验收进程另用同一套 Viewer 服务在 `127.0.0.1` 开临时端口，使用临时根证书验证 HTTPS 和 `POST /v1/hello` 的兼容响应。打包应用本身仍默认关闭远程阅读。前端和通用 Go 测试由 Checks 执行，Android 由 Viewer 验证。

**Mac 集中打包试验**　手动运行 `gh workflow run desktop.yml --ref 分支名 -f build_mode=mac-cross` 选择 ARM64 Mac，`build_mode=mac-cross-intel` 选择 Intel Mac。选项仅影响本次试验，独立于原生构建的仓库变量。一台 Mac 复用同一份前端产物，制作两种 DMG，并用[固定版本的 Zig](../.github/scripts/cross-windows.sh) 交叉编译 Windows x64 ZIP 和独立验收程序。Windows 作业核对两份文件的 SHA-256，解压后直接运行验收，覆盖单次启动和 Viewer 服务端口。开发版 ZIP 在 `trial-windows-<提交号>` 产物中，验收程序放在 ZIP 外。试验不签发 Viewer、不发布，也不能替代主分支的原生验收。对照时分别记录 Mac 排队、编译和 Windows 验收耗时。

**标签复用源码测试**　[发布前检查](../.github/scripts/main-tests.mjs)按[发布范围](#选择发布方式)核对本仓库 `main` 上同一完整提交号的推送或手动运行。按最近更新时间取每个工作流的结果，排除集中打包试验。缺少成功运行、对应平台或必需步骤时，在签名前停止。路径过滤导致漏跑时，在该提交仍为 `main` 最新提交时手动补跑，再继续发布。修改步骤名称时同步核对检查脚本，执行 `node --test .github/scripts/main-tests.test.mjs`。

Viewer 完整验证通过后记录[测试环境](../.github/scripts/test-environment.mjs)。同一提交的发布标签对照平台、架构、运行器镜像、Node 和 Java 版本，仅在匹配时复用 Viewer 源码测试。记录过期、缺失、重复或环境变化时补测。桌面每个平台都实际启动正式构建并检查服务端口，保留版本、签名、内嵌内容和安装包校验。

**Mac 运行器**　为降低 ARM64 托管机容量不足导致的排队超时风险，原生并行构建默认使用 `macos-26-intel`。需要改用 Apple 芯片时，将仓库 Actions 变量 `UCM_MACOS_INTEL` 设为 `false` 使用 `macos-latest`。每次只用一台 Mac，实际启动验收覆盖本机架构，另一架构交叉编译。两种 DMG 都做架构、签名和镜像校验。切换平台后须在所选平台上通过同一提交的主分支检查，发布完成前保持设置一致。

## 版本与发布

### 应用版本

[打包脚本](../package.mjs)通过[版本解析](../version.mjs)向 Go 程序写入完整版本。[`appBuild`](../internal/library/activity.go) 为「关于 UCM」、「设置」底部和启动日志 `app_start.data.version` 提供同一版本。直接运行 Go 代码时从构建信息读取提交号和修改状态。npm 项目版本固定为 `0.0.0-dev`。

[关于 UCM](../frontend/src/AboutDialog.vue) 从欢迎页或左上角图标打开时直接读取本机 `Dialogs.AppVersion`，无需恢复工作库。从设置打开时复用已读取的版本。打开时聚焦标题，关闭时把焦点交还给触发按钮，避免鼠标点击未聚焦按钮时丢失返回位置。用[主窗口测试](../frontend/src/Desktop.test.ts)核对书架快捷键暂停、上下键选择、还焦和浏览器不可用时的提示，用[设置测试](../frontend/src/Settings.test.ts)核对关闭后保留草稿。

| 来源 | 应用显示 | 系统版本与构建号 |
| --- | --- | --- |
| 本地开发、`main` 和手动构建 | `dev-<7 位提交号>`，有未提交改动时追加 `-dirty`，缺少 Git 信息时为 `dev` | `0.0.0` 和 `1` |
| 桌面预览版 | `X.Y.Z-preview.N` | `X.Y.Z` 和 `N` |
| 桌面正式版 | `X.Y.Z` | `X.Y.Z` 和 `9999` |

macOS 分开存储系统版本和构建号。Windows 将两者组成四段数字，另存完整版本字符串。`X`、`Y`、`Z` 均为 0 至 65535 的整数，预览序号 `N` 为 1 至 9998，各段不带前导零。

### 选择发布方式

先确认待发布提交已合入 `main`，核对该提交对应的[工作流](#github-actions)均已通过，缺少时手动补跑。核对 [Viewer 发布签名](#发布签名与验包)后再给该提交打新标签并推送。只有推送新建的版本标签才会自动发布。

| 发布内容 | 需通过的工作流 | 标签与结果 |
| --- | --- | --- |
| 仅更新桌面版 | Checks、Desktop | `vX.Y.Z` 或 `vX.Y.Z-preview.N`。复用已发布的兼容 Viewer，保留离线导出。当前提交中的 Android 改动留待后续发布 |
| 桌面与 Viewer 联发 | Checks、Desktop、Viewer | 同样的桌面版本标签，使用附注标签，正文首行须单独写 `with-viewer`。从同一提交构建一份新 APK，供桌面内置和独立下载 |
| 单独更新 Viewer | Checks、Viewer | `android-X.Y.Z-K` 或 `android-X.Y.Z-preview.N-K`。沿用同渠道最近发布且已含 Viewer 的桌面版本。仅发布 Android 文件，保留桌面 Latest |

桌面标签按 `v[0-9]*` 触发 Desktop。仅附注首行精确匹配 `with-viewer` 才联发，轻量标签指向的提交说明即使是 `with-viewer` 也只更新桌面版。

**桌面发布说明**　对照上个同渠道桌面版本，按「新增功能」「功能优化」「问题修复」概括用户可见的变化，空组省略。用 Markdown 二级标题（如 `## 新增功能`）分组。联发时在正文前单独写一行 `with-viewer` 并空一行。仅发桌面版时直接从标题开始。

将完整附注保存到仓库外的文件。以 `v0.5.0` 为例，执行 `git tag -a v0.5.0 --cleanup=verbatim -F 附注文件 提交号`，用 `git tag -l --format='%(contents)' v0.5.0` 核对，再执行 `git push origin refs/tags/v0.5.0`。发布作业只从已核验的附注对象中读取首个二级标题起的正文。轻量标签和无正文的旧格式标签仅展示同版本操作手册链接。发布后回读 Release，核对分组与条目，确保未附带 PR 或提交记录。

独立 Viewer 标签按 `android-*` 触发 Viewer。末尾的 `K` 取未占用且无前导零的正整数，如 `android-0.1.0-1` 中的 `1`。它只区分标签，不参与设备版本计算。[标签和渠道判定](../viewer-release.mjs)会拒绝引用旧桌面版本或缺少 Viewer 的桌面版本。

### 安装包与校验

手动运行 Desktop 或推送桌面版本标签，会生成 Apple 芯片和 Intel 各一份 DMG，以及一份 Windows x64 ZIP。macOS 的启动测试仅在构建机原生架构上运行。`package.mjs` 总写入 `build/ucm.app`，因此先封装验收过的本机应用，再复用前端产物交叉编译另一架构。

- macOS 用 `lipo -archs` 核对单一架构。`arm64` 对应 Apple 芯片，Go 的 `amd64` 对应 Intel 的 `x86_64` 和文件名中的 `x64`。用 `codesign --verify --strict` 验证签名，`hdiutil verify` 验证各自的镜像。仅 `hdiutil create` 明确返回 `Resource busy` 时，依次等 3 秒、6 秒重试创建。签名、校验或其他错误立即失败。集中打包试验在制作 DMG 前先上传 Windows 文件，镜像失败时仍可验收该 ZIP，整轮仍判失败。
- Windows 解压 ZIP，比对可执行文件、许可证和 libwebp 许可文件的摘要。
- 桌面发布先取得已验证的 Viewer 清单，等两个平台都验收通过后再发布。每个平台分别记录安装包和封装时使用的 APK、清单的 SHA-256。发布前核对两份记录、标签对象、提交、`main` 合入状态和上次发布。部分重跑更换了 APK 或清单时，旧安装包无法通过核对，须重新封装并验收。发布说明见[选择发布方式](#选择发布方式)。

两种发布工作流都提供 `ucm-viewer-<版本号>.apk`、内容相同的 `ucm-viewer.apk`、`ucm-viewer.json` 和 `SHA256SUMS.txt`。独立发布为两份 APK 和清单生成三条校验记录，使用 `--latest=false`。桌面发布再加三份带版本号的安装包，共六条记录。

带版本号的 APK 文件名取自签名清单中的 `versionName`，如 `ucm-viewer-0.1.0+20261230.2.apk`，复用旧包保留原版本。旧桌面自动更新和构建复用仍用固定名。[桌面导出](../internal/remote/update.go)在打开保存窗口前固定选中包和默认文件名，旧版本名含不适合文件名的字符时用构建号。

## Viewer 构建与签名

[Android 工程](../viewer/app/build.gradle.kts)最低 Android 11（API 30），目标 API 37。启动图标、电视横幅和应用内标志沿用[桌面图标](../frontend/public/ucm.svg)。改图时同步更新[矢量路径](../viewer/app/src/main/res/values/ucm_paths.xml)和[应用内图标](../viewer/app/src/main/res/drawable/viewer_icon.xml)。[自适应启动图标](../viewer/app/src/main/res/mipmap-anydpi/viewer_launcher.xml)的彩色前景和主题图标共用透明标志。

### 本机环境核对

[CI](../.github/workflows/viewer-build.yml) 用 JDK 21、Gradle 9.6.0、Android SDK Platform 37.0、Build Tools 36.0.0 和 37.0.0。项目使用独立的 `gradle` 命令，首次构建需联网下载依赖。维护者的 Apple 芯片 Mac 曾用 Temurin 21.0.13.1+2、Gradle 9.6.0、Go 1.27.5 和 Node.js 22.24.0 完成构建。

Homebrew 的 `android-commandlinetools` 提供 `sdkmanager` 等命令，SDK 平台和构建工具另存于 `$HOME/Library/Android/sdk`。先查现有安装，只补缺项。使用 Homebrew 的 `openjdk@21` 时，可在当前终端运行以下命令。

```sh
brew list --cask --versions android-commandlinetools
brew list --formula --versions openjdk@21 gradle go node gh
export ANDROID_HOME="$HOME/Library/Android/sdk"
export JAVA_HOME="$(brew --prefix openjdk@21)/libexec/openjdk.jdk/Contents/Home"
export PATH="$JAVA_HOME/bin:$ANDROID_HOME/platform-tools:$(brew --prefix)/bin:$PATH"
command -v java keytool gradle node npm go gh adb
java -version
gradle --version
go version
node --version
ls "$ANDROID_HOME/platforms/android-37.0/android.jar" "$ANDROID_HOME/build-tools/36.0.0/aapt2" "$ANDROID_HOME/build-tools/37.0.0/lib/apksigner.jar"
```

- 本机也曾安装 Homebrew 的 OpenJDK 21.0.13.1、Gradle 9.9.4、Go 1.27.5 和 Node.js 26.15.1。Homebrew 可能为 Gradle 另装一版 JDK，核对 `gradle --version` 中启动器和守护进程均使用 JDK 21。若另行下载指定版本，按对应发行方公布的 SHA-256 核验。
- 工具和依赖缓存放在临时目录之外。保留 Gradle 用户目录（默认 `~/.gradle`）、`go env GOMODCACHE GOCACHE` 和 `npm config get cache` 指向的缓存，工作库和模拟器验收数据仍要隔离。
- 下载超时时先定位失败的仓库，只对当前命令设置镜像或代理，保留校验。Homebrew 下载预编译包慢时可在安装命令前加 `HOMEBREW_BOTTLE_DOMAIN=https://mirrors.tuna.tsinghua.edu.cn/homebrew-bottles`。Go 模块可用 `GOPROXY='https://goproxy.cn|https://mirrors.aliyun.com/goproxy|https://proxy.golang.org' go mod download`。桌面打包还会单独取 libwebp，首次运行 `npm run package` 时可沿用同一设置。

### 验证与试用

在仓库根目录运行以下命令，执行 JVM 测试和静态检查，编译设备测试。此命令不生成调试签名 APK。设备端的手动回归见[真机验收](development/reading.md#回归与真机验收)。

```sh
gradle -p viewer :app:testDebugUnitTest :app:lintRelease :app:compileDebugAndroidTestKotlin
```

| 需要的产物 | 在维护者 Mac 上运行 | 核对结果 |
| --- | --- | --- |
| 新的 Viewer 试用版 | `node viewer-trial.mjs` | 显式签发新包。核对试用清单和 `build/viewer-trial/ucm-viewer-*.apk`，优先通过已开启「提供本机试用版」的公开桌面版分发，也可手动安装 |
| 带 Viewer 的桌面开发版 | `npm run package` | 配置本机试用签名后复用已验证的匹配试用包，缺少文件或源码变动时签发新包。检查日志「封装正式签名试用版」和版本号。本机开发版直接提供内置包，更新需重新打包 |

**旧调试包不能覆盖升级。** 调试包与发布包同用 `com.ulleo.ucm.viewer`，签名不同。卸载会清除本机进度、收藏和登录。本机试用版、公开预览版和正式版共用发布证书，手机和电视可在应用内升级到电脑提供的更高构建号版本。

[桌面打包入口](../viewer-build.mjs)在配置 Android SDK、Gradle 和本机发布密钥库的 Mac 上核对仓库证书指纹、清单签名、源码指纹、APK 摘要、版本和发布签名。`node viewer-build.mjs prepare` 也走同一流程。核验通过的包和清单写到 `build/viewer/ucm-viewer.apk` 和 `build/viewer/ucm-viewer.json`，以 [`viewer_apk` 构建标签](../viewer_apk.go)嵌入桌面程序，封装后逐字节核对。签名或校验失败时停止打包。

未配置本机试用环境或在非发布 CI 上运行 `npm run package` 会忽略旧文件，生成无 APK 的开发版。`npm run dev`、`node package.mjs --test ./...` 和普通 Go 构建也不含 APK。

#### 本机签名密钥库

在维护者 Mac 上签发 Viewer 试用版或打包带 Viewer 的桌面开发版前，Codex 先检查 `~/.config/ucm/release/ucm-viewer.p12`。已有密钥库时沿用本机配置。缺少文件时，`npm run package` 会跳过 Viewer，因此要在打包前恢复。只构建桌面端时跳过恢复，构建脚本和 GitHub Actions 均不访问私有备份。

1. 使用已登录的 GitHub CLI 定位维护者的私有备份仓库。仅在下列命令返回唯一匹配时，按该仓库首页的 UCM Viewer 恢复说明操作。

   ```sh
   gh repo list ulleo --visibility private --limit 1000 --json nameWithOwner,description \
     --jq '.[] | select((.description // "") | contains("项目加密备份")) | .nameWithOwner'
   ```

2. 只取回加密的 `.p12`，核对文件摘要，再用登录钥匙串中的口令读取证书。证书 SHA-256 须与 `ulleo/ucm` 的 `UCM_VIEWER_CERT_SHA256` 一致。通过后以权限 `600` 放到上述路径，不覆盖已有文件。
3. 备份无法定位、缺少权限或口令、校验失败时，停止此次签名或带 Viewer 的打包并说明原因。不要新建密钥。

#### 本机试用包的签发与选包

[试用包入口](../viewer-trial.mjs)通过已登录的 GitHub CLI 获取仓库配置的发布证书指纹，核验正式和预览渠道的最近一份签名清单。试用版取两个公开渠道和本机上份已签清单的最高构建号加一，版本名如 `0.1.0-dev+20261230.2`。北京时间的日序号同时参考当前工作区和本机试用清单。试用包不进入公开桌面安装包、公开更新缓存或 GitHub Release。

签名前先构建非调试的 Release APK 并校验包名和版本。使用本机已有的发布密钥库和登录钥匙串，口令通过标准输入交给 JDK 和 Android SDK 签名工具。核对证书指纹和成品签名后才输出 APK。缺少发布历史、签名材料或授权时停止交付，不新建密钥或改发调试包。构建时独占 `~/.config/ucm/viewer-trial/.building`，若异常中断，应先确认没有试用构建在运行，再清理遗留的空锁目录。签名 APK 以摘要命名，最后原子替换同目录的 `current.json`。此前的 APK 保留供已开始的读取使用。

[桌面选包](../internal/remote/update_trial.go)在设置页查询、导出和已登录设备检查或下载时读取本机试用清单。只接受发布证书签名、协议兼容且名称含 `-dev+` 的试用包，核对长度和摘要后才纳入选包。公开渠道独立检查和缓存。运行 `node --test viewer-package.test.mjs`、`go test -race ./internal/remote -run 'Trial|Proxy|ViewerUpdate'`，再用隔离模拟器从公开包经 Viewer 检查、下载、系统确认安装、重启核对版本和登录。

### 发布签名与验包

**签名配置**　在 GitHub Actions 仓库变量 `UCM_VIEWER_CERT_SHA256` 填固定发布证书的 SHA-256 十六进制指纹。仓库 Secrets 使用 `UCM_VIEWER_KEYSTORE_BASE64` 保存签名库的 Base64，`UCM_VIEWER_KEY_ALIAS` 保存别名，`UCM_VIEWER_STORE_PASSWORD` 和 `UCM_VIEWER_KEY_PASSWORD` 分别保存库和密钥密码。加密备份与口令分开保管，签名材料不提交到 UCM 源码仓库。只有[联发或单独发布 Viewer](#选择发布方式)需要生成新包时，独立的 `node viewer-build.mjs sign` 步骤才使用密钥。

**版本与历史**　改动 Viewer 时同步更新[构建脚本](../viewer-build.mjs)的 `notes`，写明影响手机、电视或两端。两个工作流共用[构建与签名作业](../.github/workflows/viewer-build.yml)，发布时取完整 Git 历史。按实际发布时间和 Release ID 倒序分别取正式和预览渠道最新一份已发布 Viewer，跳过没有 Android 工程的旧桌面标签。核对 APK、签名清单和 `SHA256SUMS.txt`。旧清单的协议区间须有效，复用时还须与当前范围一致。

| 处理方式 | [版本与复用规则](../viewer-package.mjs) |
| --- | --- |
| 复用 APK | 桌面正式版只取上次正式包，无需下载预览包。桌面预览版选两者中构建号较高的包。缺包或协议不符时中止。原样复用 APK 和签名清单，不读取工作树的源码指纹，不分配新版本 |
| 生成新 APK | 联发使用本次桌面版本，独立发布引用同渠道最近的桌面版本。去掉 `v` 后追加北京时间 `+YYYYMMDD.日序号`，如 `0.1.0+20261230.2`，同日从 1 递增。独立发布在 `viewer/app/src/main`、构建配置、更新说明和协议范围均未变时拒绝重复发包。预览 APK 转正式必须重打 |

公开渠道共用 Android `versionCode`。首包为 1，已发布的 1、2 可继续复用。后续新公开包取严格大于两渠道最高构建号的最小整千数，试用包只能占用中间的号码。上次公开构建号为 2 时，试用可用 3 至 999，下一份公开新包为 1000。号段耗尽则拒绝构建。

**清单签名**　新包通过 Android 工具核验后，用[同一签名库](../viewer-sign.java)对 `viewerPayload` 的 UTF-8 字节签名。清单附带 Base64 的 DER 证书和签名，支持 SHA256withRSA 和 SHA256withECDSA。发布历史、桌面封装、网络下载和缓存都只接受[签过的清单](../internal/remote/update_manifest.go)，证书指纹必须等于内嵌包经构建核实的指纹。桌面开发版不检查 GitHub。

**验包与交付**　各平台使用 JDK 21 和 Build Tools 37.0.0 验包。仅构建新 APK 时，Linux 才另装 Gradle、Android 平台 37.0 和 Build Tools 36.0.0，按[测试环境核对结果](#github-actions)复用或补跑 Android 测试。Linux 作业提供唯一一套 APK 和清单，产物名为 `ucm-viewer-<提交号>`。用 `aapt2 dump badging` 核对最低和目标 API 版本，用 `unzip -v` 确认 `classes*.dex` 保留压缩以控制包大小。

桌面作业核对上游清单摘要，用 `apksigner` 和 `aapt2` 校验签名、包名和版本，再核对长度、摘要及协议。完成应用签名或资源写入后比对内嵌字节。发布前再次核对上次发布未变、独立文件摘要相同。缺件、缺发布证书或任一核对失败均停止发布。验证见[版本与验包测试](../viewer-package.test.mjs)，发布文件清单见[安装包与校验](#安装包与校验)。
