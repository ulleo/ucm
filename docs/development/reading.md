# 桌面与远程阅读

[开发速查](../development.md) · [Viewer 构建与签名](../development.md#viewer-构建与签名) · [阅读回归验证](#阅读回归验证) · [回归与真机验收](#回归与真机验收)

| 查阅范围 | 实现与测试 |
| --- | --- |
| [桌面书架](#桌面书架) | [模式与来源](../../frontend/src/Desktop.vue) · [配对](../../internal/remote/desktop_client.go) · [书架会话](../../shelf_reader.go) |
| [桌面阅读](#浏览漫画) | [排序与跳页](#列表排序与跳页) · [打开与跨章](#打开与跨章) · [按页读取](#按页读取) |
| [远程服务](#远程阅读开发与验收) | [服务与后台运行](#服务与后台运行) · [网络与设备授权](#网络与设备授权) · [配对与登录](#配对与登录) · [Viewer 更新](#viewer-更新) |
| 书架 | [书目与查询](#书目与查询) · [详情与章节](#详情与章节) · [搜索与收藏](#搜索与收藏) |
| 手机和电视阅读 | [取图与缓存](#取图与缓存) · [翻页与连读](#翻页与连读) · [滑动测量](#滑动测量) |

## 桌面书架

[主窗口](../../frontend/src/Desktop.vue)先向 [DesktopShelf](../../desktop_shelf.go) 查询已有配置与配对摘要。首次选本地时才挂载[整理页](../../frontend/src/App.vue)，登录远程书架不需要恢复或创建工作库。若本机同时提供服务，已授权且协议兼容的设备请求会话时可按需恢复已有工作库。两种界面用显示与隐藏切换，保留草稿、任务订阅及书架导航。真正换来源时取消旧请求，退役原来的阅读会话。只在本机打开工作库不会打断远程阅读。

- **模式切换**　整理、书架和离线页共用[主工具栏](../../frontend/src/DesktopToolbar.vue)和[模式导航](../../frontend/src/shelf/Navigation.vue)。设置入口留在整理，书架直接切换配色，从来源菜单管理远程连接。用合成书库在 1120 × 760 和 820 × 520 下切换，核对图标和两个模式按钮位置不变。工具栏高 64 像素，窗口高度不超过 640 像素时高 56 像素。确认长库名不挤走操作按钮，书架正文占满剩余高度，夜间连接弹窗与离线页配色一致。
- **书目**　[书架界面](../../frontend/src/shelf/ShelfView.vue)通过[桌面绑定](../../frontend/src/shelf/api.ts)查询书目、详情与标签。本机在进程内调用 [Viewer 处理器](../../internal/library/viewer_http.go)，复用工作库身份、打包避让和登记包核验，无需启动 HTTPS 监听。远端使用同一组 `/v1` 接口。收齐同一快照再更新书目。封面走独立资源路径，封面墙不额外统计页数，资料索引只为可见行请求 `operation=index`，返回页数、作者和净化后的标签身份，不读取备注。仅主动打开详情使用 `metadata`。
- **详情背景**　[桌面详情](../../frontend/src/shelf/ShelfDetail.vue)在主封面加载后将其绘入背景画布。封面响应不缓存，复用已解码图片可避免重复请求。画布按封面地址重建，章节缩略图不参与。用[详情测试](../../frontend/src/shelf/ShelfDetail.test.ts)检查切章、旧封面迟到、加载失败和章节移除。切换日夜配色时，另核对标题、标签、选中章和键盘焦点是否清晰。
- **键盘与鼠标**　[书架界面](../../frontend/src/shelf/ShelfView.vue)只在书架激活时分派按键，输入框、滑块、菜单和弹窗保留各自操作。退格键与 `Esc` 共用逐层返回逻辑，编辑时保留删除行为。问号按钮和 `H` 打开[书架操作说明](../../frontend/src/shelf/ShelfHelp.vue)，关闭后由原生对话框恢复焦点。鼠标侧键在按下时处理一次，抑制松开和辅助点击的默认导航。[焦点移动](../../frontend/src/shelf/focus.ts)读取实际网格列数，按显示顺序移动。[书架导航](../../frontend/src/shelf/shelfNavigation.ts)在当前来源内存中保留最近 50 步，按历史往返与逐层返回分开处理，离开后释放搜索结果和详情数据。重新显示后再恢复滚动和焦点。从书目快捷搜索时，[搜索框](../../frontend/src/shelf/ShelfSearch.vue)在取消或提交前归还焦点，让返回时能继续选择原书。[详情页](../../frontend/src/shelf/ShelfDetail.vue)在阅读按钮、页签和章节之间按行移动焦点。键盘选章后，在该系列内多次后退、前进仍恢复原章焦点。鼠标重新点选章节时不抢焦点。验证续读与从头阅读的起始章、页码，确认未入库系列跳过阅读按钮。用合成数据核对[书架导航](../../frontend/src/shelf/ShelfView.test.ts)和[章节操作](../../frontend/src/shelf/ShelfDetail.test.ts)，手动检查长标题、末行、窄窗口及日夜配色。
- **配对**　[发现](../../internal/remote/desktop_client_discovery.go)返回候选地址。[首次握手](../../internal/remote/desktop_client_http.go)检查证书链和主机 IP，用户核对校验码后才发送登录请求。[客户端](../../internal/remote/desktop_client.go)绑定主机身份并记住手选线路。配对摘要在受来源保护的 `viewer/desktop-client.json`，凭据使用 macOS 钥匙串或 Windows DPAPI 保护。确认撤权后通过 `ucm:shelf-revoked` 只卸载匹配的远程书架，普通断线可重试。Wails 不返回令牌，也不提供任意网络请求。
- **正文**　[书架开册](../../shelf_reader.go)与整理的 `OpenReader` 分别准备数据，共用[独立窗口](../../reader.go)。书架跨章始终使用开册时的 Viewer 顺序和登记条件。为复用桌面整页排版与动图，开册请求 `operation=desktop`，须收到 `desktopPage=true`。按页使用 `desktop` 或 `desktop-still`，保留移动端原有分段分支。远端需要配套 UCM。书架预载超过 30 秒再次显示前复核，过期会话仅能重开同版包。确认换包、撤权或切库后退役旧会话，图内位置须匹配当前页的 `X-Image-Id`。
- **记录**　[页面显示](../../frontend/src/readerPages.ts)仅为书架会话写入[本机进度](../../frontend/src/shelf/history.ts)，按主机、工作库、目标、登记路径和完整作品标识匹配。主窗读取同源 WebView 存储，切回时重新核对。配色、布局和[标签收藏](../../frontend/src/shelf/preferences.ts)也保存在阅读电脑，均不写入漫画工作库。

[全库搜索框](../../frontend/src/shelf/ShelfSearch.vue)先于窗口快捷键处理按键。两处均将 `isComposing` 或键码 `229` 的事件留给输入法，兼顾先结束组词再收到确认键的情况。验证回车确认英文时保留焦点和文字，不提交高亮标签，按住不触发搜索，松开再按才提交一次。

回归用 `go test -race . ./internal/remote -run 'Test(DesktopShelf|ShelfReader|DesktopClient)'` 覆盖本地书架、隔离回环 HTTPS、撤权、整页取图和跨章。执行 `npm test` 核对[首次启动与切换](../../frontend/src/Desktop.test.ts)、[书架导航](../../frontend/src/shelf/ShelfView.test.ts)、[进度计算](../../frontend/src/shelf/history.test.ts)和[阅读窗口](../../frontend/src/ReaderWindow.test.ts)。手动验收仅使用隔离合成库，按[操作手册](../operations.md#桌面书架)核对本地、远程和设置返回。

## 浏览漫画

操作见[独立窗口浏览漫画](../operations.md#独立窗口浏览漫画)。关于选书、来源和章序的取舍见[阅读与整理](../agents/domain.md#阅读与整理)。

### 列表排序与跳页

[漫画列表](../../frontend/src/MangaList.vue)通过 [LibraryBrowser](../../frontend/src/LibraryBrowser.vue) 保留成功查询的排序、筛选和页码。默认顺序沿用原查询，指定排序时调用 [SearchSorted](../../internal/library/list.go)。字段映射到固定 SQL 表达式，按中文自然顺序比较文本，状态按待整理、已整理、已入库、有错误排列。精确 GID 命中仍置顶，旧库没有添加时间列时按更新时间排。空值置后，同值用 rowid 稳定排序，最后取每页 20 本。见[跨页查询](../../internal/library/browse_test.go)及[失败回退测试](../../frontend/src/browse.test.ts)。

其余清单先筛选，再由 [orderedItems 与 useListPage](../../frontend/src/listView.ts) 生成稳定排序的视图，每页 25 项。切换[排序字段或方向](../../frontend/src/ListSort.vue)回首页，结果缩减时自动收回越界页。[跳页控件](../../frontend/src/ListPager.vue)接受数字，支持回车提交。跨页选中、预览修改和提交使用原数据。[系列成员](../../frontend/src/SeriesPanel.vue)和[系列识别](../../frontend/src/SeriesDetection.vue)使用后端提供的 `chapter_order`。识别预览在生成确认令牌后按组计算名次，界面仅重排成员副本。[本地扫描](../../internal/library/local_scan.go)对原始卷号和章号分别计算名次，空值不分配名次，升降序都置后。见[公共控件](../../frontend/src/listView.test.ts)、[本地来源](../../frontend/src/LocalSources.test.ts)、[WebP 盘点](../../frontend/src/WebP.test.ts)、[目录](../../frontend/src/organize.test.ts)、[系列](../../frontend/src/series.test.ts)和[候选原件](../../frontend/src/TargetScan.test.ts)测试。

[章序计算](../../internal/library/chapter_order.go)参考 [Kavita v0.9.2 扫描器](https://github.com/Kareadita/Kavita/blob/v0.9.2/Kavita.Services/Scanner/ParseScannedFiles.cs#L1211-L1343)和[阅读查询](https://github.com/Kareadita/Kavita/blob/v0.9.2/Kavita.Database/Extensions/ChapterQueryExtensions.cs#L14-L30)。先按卷、散章和特典分组。章号沿用 [ComicInfo 清理规则](https://github.com/Kareadita/Kavita/blob/v0.9.2/Kavita.Services/Extensions/ComicInfoExtensions.cs#L33-L42)，逗号按小数点处理，卷号保持独立。散章兼容全角数字，按数字、范围较小端或数字前缀预排，同值再按忽略大小写的章号排列。按顺序计算单精度章序值，重复基数的后缀每次递增 0.1，再按最终值稳定排序。因此 `15.05` 可以排在 `15.HU` 前。

原始章号和预计包名中的显式 `SP` 加数字参与特典排序，单独对卷号列排序时仍按普通卷号处理。特典有正数 SP 时仅按 SP 整数序号排，未编号和零号并列。没有正数编号时按文件名自然排序，相同显式零号保留本地次序。只有带恢复标记且标题仍与合成标题吻合时，才用恢复的副标题推算文件名。

重复章号逐本参与计算，显示时共享首本的名次，以免影响后续数字后缀的顺序。自然顺序相同的未编号特典也共享名次。并列时优先沿用可见分支顺序，再按成员保存顺序处理分支外的同号作品。目录树按全系列计算后再给各分支排序，封面与连读涵盖跨目录和待整理作品。见[章序样例](../../internal/library/chapter_order_test.go)、[跨目录连读](../../internal/library/reader_series_test.go)和[预览令牌测试](../../internal/library/local_chapter_sort_test.go)。

### 打开与跨章

1. 单本与系列详情共用[封面按钮](../../frontend/src/MangaCover.vue)。[目录树](../../frontend/src/tree.ts)保留用户选中的系列编号，点击封面或占位图时将它和 GID 传给 `OpenReader`。系列封面取全系列首本，即使只读库的当前分支只显示部分成员。
2. [ReadingOrder](../../internal/library/reader_series.go)在打开时记录全系列的 GID 和书名。未指定系列时采用打包的首条归属。指定的归属失效或旧库缺少系列表时按单本阅读。[章序比较](../../internal/library/chapters.go)将旧库的空字符串和 `NULL` 都视为未编号。
3. [桌面窗口](../../reader.go)复用同一窗口。[前端入口](../../frontend/src/main.ts)根据 `?reader` 加载[窗口组件](../../frontend/src/ReaderWindow.vue)，先订阅 `ucm:reader-changed` 再调用 `CurrentBook`。[章节窗口](../../frontend/src/readerChapters.ts)用 `PrepareAdjacent` 从任一保留册往前或往后打开相邻册，同册共用编号，预读不改变当前册。`SetChapter` 串行提交顶端所在册并释放移出范围的册。手动换章复用已打开的册，失败时保留原页供重试。重新点封面或切库会使未完成的换章请求失效。

### 按页读取

- 整理入口的 [OpenBook](../../internal/library/reader.go)与[封面](../../internal/library/cover.go)共享来源定位和 CBZ 归属校验。释放数据库快照后再建[页索引](../../internal/local/reader.go)。目录与 ZIP 按原件范围和自然序枚举当前图片，CBZ 保留包内顺序。浏览不逐页比对导入指纹，单页损坏不切换来源。
- [页面请求](../../frontend/src/reader.ts)通过 Wails 内置资源处理器读取 `GET /reader-pages/{会话编号}/{页码}`。仅接受阅读窗口保留的册及其从 1 开始的有效页码。释放该册、重开封面、关窗或切库后旧地址失效，读取完成还会核对一次。[预览](../../internal/pagecodec/preview.go)和封面共用两路解码。正文输入上限与[转换缓冲区](packing.md#像素上限与并发控制)相同，按内存基数的 1/8 为单页预留每像素 16 字节。静图返回 JPEG，仅在长边超过 libjpeg-turbo 可解码的 65500 像素时等比缩放。封面仍限 24 MiB、2400 万像素和输出长边 480 像素。静态 WebP 由 `x/image/webp.Decode` 在解码像素前核对 VP8X 画布和 VP8、VP8L 实际尺寸，[动态 WebP](../../internal/pagecodec/preview_webp.go)逐帧核对。
- [静态 PNG 预览](../../internal/pagecodec/png.go)检查至首个合法的 `IEND`，将图像重新编码为 JPEG，附加数据不会发往阅读窗口。APNG 仍须在文件末尾结束。转换时如发现尾部数据则保留全部字节，流式复制也须包含尾部。见 [TestPNGTrailingData](../../internal/pagecodec/png_test.go)。
- GIF、APNG 和动态 WebP 在结构及[单画布内存](../../internal/pagecodec/preview.go)检查通过后返回原字节，播放不按帧数或累计像素截断。[ReaderImage](../../frontend/src/ReaderImage.vue)预读静图时可提前解码，预读动图只保留 Blob。仅在可见页创建动图 URL，离页释放，翻回重新播放。WebView 播放失败时请求 `?still=1`。后端用 `X-Ucm-First-Frame: 1` 标记静态首帧，前端显示原因。未能安全取得首帧则按坏页处理。
- [阅读窗口](../../frontend/src/ReaderWindow.vue)从整理入口只为第一本异步调用一次 `AutoStrip`，从书架入口使用 Viewer 开册时的同规则判定。已开始的识别即使遇到快速换章也能完成，旧页地址仍立即失效。[条漫判定](../../internal/library/reader.go)与远程阅读共用，读到足以确定过半与否时停止。正文生成静图或回退首帧时按同一方向旋转，完整性校验仍在取页时执行。读图错误仅通过 `X-Ucm-Page-Error` 区分读取和解码失败，不返回路径。
- [可见页和缩放](../../frontend/src/readerPages.ts)用相对开册首页的连续编号和顶端页内比例定位，向前扩展不移动已有页面。上下连读时相邻两册共享画布，屏幕顶部越过接缝后才更新章名、册内页码和进度。预读从可见页向两侧跨册补齐，关闭预读时仍按需拼满屏幕。预读失败在实际翻入时重新请求。拖动进度条只预览页码，松手跳页。回翻跨章用目标章总页数定位末页，在图片解码和自动识别排版后保持页底。向后翻页跨章和主动选章都从首页开始。重试保留换章目标，按键重复和横划惯性不会跳过落点。
- 适宽和条漫点按方向键滚动时，通过 `requestAnimationFrame` 在约 200 毫秒内逐帧移动视口。连续点按合并同向剩余距离，系统偏好减少动态效果时直接移动。按实际剩余高度判断章尾，方向键点按、点击两侧、滚轮和竖向拖动跨章时，等待排版和尺寸确认后继续滚完剩余距离。反向输入或取消手势时丢弃尚未完成的位移。条漫滚入未测量的页面时记住进入方向，解码后保持距离页顶或页底的像素数，避免画面跳动。
- [桌面按键处理](../../frontend/src/MangaReader.vue)仅在上下连读时区分上下键的点按和长按。180 毫秒内松键才执行单步，避免长按起步时先跳过大半屏。长按按帧间隔每秒移动 0.8 屏，松键时取消动画。同一上下键从按下到松开只响应首次 `keydown`，即使重复事件缺少 `repeat` 标记也不会重启计时。窗口失焦时清空按键状态。左右键和普通页仍按系统重复键步进。滚轮、竖向拖动和长按上下键均可双向跨章，普通漫画也能从第二章首页长按上键直接进入第一章末页。拖动保留画布的指针捕获，长按遇到尚未就绪的相邻章会等待，短章按实际高度滚过。用[阅读交互测试](../../frontend/src/MangaReader.test.ts)核对滚动速度、普通图跨页、松键落点、操作中断和章节边界。
- [阅读偏好](../../frontend/src/readerPreferences.ts)用 `localStorage` 保存显示、预加载与快捷键，沿用原页码和进度条偏好。本次模式由阅读窗口持有。按册偏好在打开第一本时读取一次。整理入口以工作库路径和 GID 的摘要为键，书架入口以书架范围、作品标识和登记路径标识的摘要为键。重新点封面会重建画布，仍沿用本次模式。只有点选模式时才按当前册的键保存，即使点选与继承的模式相同也会写入。选自动时删除当前册偏好，复用首次识别结果。[设置和帮助](../../frontend/src/ReaderPanel.vue)共用按键定义。四个方向键、H 和 Esc 固定。读取旧配置时忽略原翻页改键，恢复与固定键冲突的默认键位，保留无冲突的自定义项。

### 阅读回归验证

[阅读窗口](../../frontend/src/ReaderWindow.vue)和阅读组件将按钮上的回车交给原生按钮，防止长按重复触发。检查改键后速查表和实际操作一致，坏页只保留重试，重试中仍能翻页。

| 核对行为 | 测试入口 |
| --- | --- |
| 单本与系列封面、只读库跨目录首本、多系列归属和旧库空章号 | [详情与目录树](../../frontend/src/browse.test.ts)、[连读章序](../../internal/library/reader_series_test.go) |
| 目录边界、ZIP 与 CBZ 页序、按需校验、坏页保留位置和文件归属 | [页索引](../../internal/local/reader_test.go)、[来源选择](../../internal/library/reader_test.go) |
| 过期地址、换章落点和失败重试、跨章预读与回收、两章同屏与往返、短章长按、本次模式、切库和重复打开 | [会话与资源](../../reader_test.go)、[窗口事件](../../frontend/src/ReaderWindow.test.ts) |
| 动画在原件和 CBZ 间的格式变化、首帧合成、长动画和翻回重播 | [预览测试](../../internal/pagecodec/preview_test.go)、[阅读来源](../../internal/library/reader_test.go)、[动图预读与回退](../../frontend/src/MangaReader.test.ts) |
| 四向翻页和滚动、适宽回翻落底、固定键和旧改键兼容、两侧单击、横划、跨章滚动、跳页、工具栏显隐和四种位置组合 | [翻页与阅读设置](../../frontend/src/MangaReader.test.ts) |

## 远程阅读开发与验收

操作见[手机和电视远程阅读](../operations.md#手机和电视远程阅读)，书目、入库资格和记录隔离见[远程阅读规则](../agents/domain.md#远程阅读规则)。Android 的[手机和电视入口](../../viewer/app/src/main/AndroidManifest.xml)共用 [MainActivity](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/MainActivity.kt)，自动模式按入口和系统电视特性判断。

### 服务与后台运行

**[远程阅读设置](../../frontend/src/RemoteSettings.vue)与[桌面服务](../../internal/remote/service.go)**　主实例注册服务。设置页每 4 秒刷新状态，后台任务期间仍可停服、改密、撤权。服务端口取已授权且实际监听的网卡地址，同端口合并，端口不同时显示网卡和 IP。启停及未监听时不沿用配置中的端口。完全退出时先停监听和发现，再等待工作库写入。见[设置界面](../../frontend/src/RemoteSettings.test.ts)与[写锁期间撤权](../../internal/remote/library_test.go)。

**[服务端口](../../internal/remote/network.go)与[切换测试](../../internal/remote/port_test.go)**　`State.fixedPort` 和 `SetPort` 以 0 表示自动，1–65535 表示手动。旧版 `remote.json` 只有 `Port` 时仍自动分配，只有 `manualPort` 为真才固定。运行中先在已授权地址上预留新端口，全部成功且写入配置后再切换监听和自动发现。固定现有端口不重启监听。核对占用、保存失败、重开、登录沿用及切回自动，轮询不覆盖输入。

**[主窗](../../main.go)、[托盘](../../tray.go)和[后台设置](../../internal/remote/background.go)**　主窗关窗钩子在 UI 线程清空窗口引用并结束桌面阅读会话。未常驻时显式退出，常驻时交给 Wails 销毁原生窗口，保留进程、任务和远程服务。Windows 禁用最后一个窗口关闭时自动退出，macOS 在零窗口时[收起 Dock 图标](../../tray_darwin.go)。托盘左键或二次启动复用现有主窗，关闭后重新创建。右键保留菜单。

**[托盘图标](../../frontend/tray.svg)与[构建](../../frontend/vite.config.ts)**　本机 `colorTrayIcon` 默认关闭。纯色用 macOS 模板图标或 Windows 亮暗两份 PNG。切换样式时重建托盘项，清除 macOS 模板标记。用[设置测试](../../frontend/src/RemoteSettings.test.ts)和[后台测试](../../internal/remote/background_test.go)核对即时切换、保存失败及重启。

**[登录项](../../internal/loginitem/)及[开关回归](../../internal/remote/background_test.go)**　当前账户的 macOS LaunchAgent 或 Windows HKCU Run 用绝对路径和 `--viewer-background` 启动。仅在登录开关变化时写入，保存偏好失败尝试回滚。验收用临时用户目录、合成工作库、独立单实例标识和替代登录项，核对静默启动、重复打开、关窗后原生窗口数归零、反复重开获得新窗口 ID、菜单启停、常驻关闭后退出、失效启动项拒绝恢复。不要操作真实系统登录项。

**[静默入口](../../main.go)、[恢复工作库](../../internal/library/settings.go)和[晚挂载回归](../../internal/remote/login_launch_test.go)**　登录启动只创建托盘，单实例就绪由 Wails 的 `ApplicationStarted` 通知。重建主窗前调用 `ReopeningWindow`，下一次 `Resume` 优先使用当前库快照，保留只读状态与远程会话。通过认证及阅读协议协商的 `/v1/session` 也可触发恢复，和主窗串行，主窗接续已有会话。测试先移走合成目标目录，确认启动、握手和检查更新都未打开工作库。首次请求后检查未创建替代目录，挂回再连接，验证原包可读，打开主窗后仍可翻页。

### 网络与设备授权

**[网络授权](../../internal/remote/network.go)与[连接](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/Connection.kt)**　在获准 IPv4 地址监听 HTTPS，发布 `_ucm._tcp`。定时及请求时复查网卡和默认网关的地址及硬件标识，Windows 另查网络 GUID。

[授权与书库设置](../../internal/library/viewer_settings.go)共用设置目录身份。启动时通过目录句柄记录最近的现有目录身份，避免 Windows 在首次保存时才按路径识别目录。写入前再次核对，拒绝向[同名替换目录](../../internal/remote/library_test.go)写入，再逐级创建缺少的子目录。首次启动时若日志先建好中间目录，核验目录身份和来源边界后沿用。临时文件、发布和清理都通过已核对的目录句柄执行。首次发布用独占链接，以后替换前复核文件身份和内容摘要。

读取远程书库记录前即预留书库身份、远程服务、桌面配对、三个更新文件和五个手机同步文件（进度、两份清单、工作库事务记录和导出库暂存记录）的物理路径。即使记录损坏导致服务不可用，桌面仍禁止在这些位置建库或打开工作库，含只读打开和别名，见[路径冲突和替换测试](../../internal/library/viewer_test.go)。

[手机增量同步](library.md#手机增量同步)也使用该目录。`eh-sync.json` 保存批次状态、整份导出库的切换结果、在途 GID、累计接收量、清理情况和逐本结果。`eh-export-pending.json` 记录本批导出库暂存的目录及文件身份。`eh-selection-a.json` 与 `eh-selection-b.json` 交替保存清单，包括设备标识、工作库和下载目录身份、导出库的名称、大小和摘要、选中作品的必要建档资料，以及其他手机最近一批的核对结果。补回原件只需核对标题、编号、来源身份和文件统计。`eh-transaction.json` 保存接收事务的数据库路径、文件身份和 SQLite 回滚日志核对信息。WAL 工作库记录两份侧文件身份，正常合并后清空该记录。设置修复后可从同步窗口点「重试加载」重新加载未能读取的批次。普通阅读可用时也能单独重试。

电脑用 macOS 钥匙串或 Windows DPAPI 保护根密钥，按地址签发证书。Viewer 从实际证书计算校验码，以 Android Keystore 保护登录。见[服务测试](../../internal/remote/service_test.go)和[重连测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/ConnectionTest.kt)。

**[设备授权](../../internal/remote/auth.go)与[换库](../../internal/library/viewer_bindings.go)**　配置写入 `desktop.yaml` 同级的 `viewer/` 目录。`remote.json` 保存网络、电脑身份和设备授权，密码仅存随机盐和 Argon2id 验证值，设备凭证仅存摘要。`libraries.json` 保存库身份、路径登记和清理证据。书目记录独占路径，开册复核通过后补记当前册，覆盖书架未刷新时直接从详情打开新入库包的情况。

**[协议入口](../../internal/remote/http.go)与[登录恢复](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/ViewerModel.kt)**　`POST /v1/hello`、`login`、`session` 分别处理握手、登录、会话核验。连接与更新、书目与阅读分开协商，目前均为版本 1。电脑进程重启后，持有效凭证的旧书目和阅读请求返回 `changed`，由客户端重新协商。Viewer 重开先展示对应缓存，核验通过才向当前库发请求。阅读协议不兼容时仍可登录及检查更新。

### 配对与登录

**通过内网穿透配对**　未登录时从[连接页](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/ConnectionPanel.kt)进入。[普通探测与转发探测](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/Computer.kt)共用 TLS 链验证。普通探测核对实际连接 IP，`probeForwarded` 先检查用户填写的两组 IPv4 地址和端口，只连接外网入口，按内网 IP 核对证书。确认校验码前不发 HTTP。确认后用相同的根证书和目标 IP 验证后续连接。

**重新配对**　[连接页](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/ConnectionPanel.kt)对已保存的原地址提供独立的配对操作。穿透重配预填已有地址，两组地址都可修改。[ViewerModel](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/ViewerModel.kt)分开管理配对中的连接和已保存的登录。重新配对必须重新确认校验码并通过密码和会话验证。[finishPairing](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/Connection.kt)在新登录落盘后才尝试注销同一电脑的旧令牌。身份变化时不发送旧令牌，换用新的缓存目录。用下列连接和界面测试覆盖原地址重配、穿透重配、取消和密码失败。

**登录失效**　旧会话收到 `unauthorized` 时停止阅读并清缓存。[Device](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/Device.kt)仍可读取原登录格式，失效后加密记录只保留电脑名、公开证书、两组地址和所选线路。重开后停在连接页，手选已验证线路时可直接输入新密码。配对中的新令牌失效不清除原登录。授权失效、证书变化、服务暂时离线与用户主动退出要分别验证，回归覆盖原地址和备用入口。手机删除连接配置时只做本机清理。测试在离线和授权过期时均可进入首次连接页，重新填写穿透地址，无需清除阅读记录与用户偏好。

**手动切换**　[Login](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/Device.kt) 沿用加密记录中的 `address` 保存原地址，旧记录默认无备用地址。`pastedEndpoint` 只解析用户输入的一组明确地址，不读剪贴板，不发起连接。通过穿透首配、替换或切换时只在 `session` 成功后保存选择。已有配对沿用凭证和缓存目录。用[连接测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/ConnectionTest.kt)验证地址解析、首配、重开和错误身份零凭证发送，用[界面测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)验证填写、替换、切换和移除。实测时用隔离书库，分别停掉两个入口，确认重试只访问选中地址。

手机的色彩和字号由 [ViewerTheme](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/MainActivity.kt) 统一设置，保留系统字体缩放。首连表单在窄屏或大字体时将地址和端口分行，校验码按组换行。见[首连和退出测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)。[应用设置](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/ConnectionPanel.kt)在手机上按「电脑连接」「应用」「版本更新」分卡显示，退出登录需二次确认。电视按「电脑连接」「阅读」「版本更新」分区，标题不占遥控器焦点。测试时检查窄屏下的版本号和检查按钮，取消退出后核对书架和登录仍有效。

**关于 Viewer**　[连接页与设置](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/ConnectionPanel.kt)共用[关于页](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/About.kt)。版本类型、版本号和构建号取自本机 `BuildConfig`，无需登录或授予局域网权限。只有选择链接后才调用系统浏览器。用[连接页测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)核对链接、缺少浏览器时显示的网址和返回后的地址草稿。横屏电视另用遥控器从「自动」按左键直达「关于」，避免途经地址输入框。登录后从设置打开，按返回应回到原设置位置。

### Viewer 更新

**分行展示**　[构建脚本](../../viewer-build.mjs)给每条更新事项加项目符号，用换行符拼成 `notes`，保留签名清单中的原文。手机和电视的「版本更新」共用版本及说明组件。下载、安装和取消操作排在说明前面。电视长说明复用[详情文字滚动](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/DetailFields.kt)，仅在文字溢出时加入遥控器焦点。核对[清单测试](../../viewer-package.test.mjs)、[传输测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/ConnectionTest.kt)和[界面测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)，确认说明逐条显示，滚动到顶或底后可以用方向键离开。

**验证更新操作**　用测试电脑提供长、短两组说明。手机和电视都要核对版本类型、版本号、操作按钮、说明的先后顺序。操作路径见[更新 Viewer](../operations.md#更新-viewer)。

- 手机在窄屏上检查版本号和「检查更新」分行显示。已有长说明时再点「检查更新」，请求期间清空旧结果会缩短页面，成功后要将下载按钮滚入可视区。仅进入设置或收到后台检查结果时不应主动滚动。
- 电视从「检查更新」按一次 ↓ 到「下载更新」。再按 ↓ 时，短说明直接跳到「关于」，长说明可逐屏阅读。在首尾继续按同方向键应能离开说明。下载完成后核对「安装更新」获得焦点。
- 对照检查中、下载中和校验通过三种状态。手机顶栏和电视版本区的「取消」应在说明之前可用。校验通过后，「取消下载的更新」只清除这次下载的包。

**[电脑检查更新](../../internal/remote/update_check.go)与[选包](../../internal/remote/update_github.go)**　开启远程阅读后按本机自然日自动检查，常驻复用网络监视定时器。手动调用 `CheckViewerUpdate` 可在服务关闭时执行。[代理开关](../../internal/remote/update_proxy.go)独立保存。每次检查按需读取「网络与代理」中已保存的地址，为本轮请求单独设置传输层，不读取 Cookie 文件或恢复书库。切换开关取消当前检查，代理失败不改走直连。HTTP、HTTPS、SOCKS5 和 SOCKS5H 共用地址解析。

GitHub 列表接口返回 403 或 429 且剩余额度为零时，在当前进程按本次出口记住重置时间，期间使用[公开发布订阅](../../internal/remote/update_feed.go)取得候选标签。订阅不保证按发布时间排序，逐个核验最近的候选清单，按最高兼容构建号选包。只从固定仓库拼接下载地址，切换代理地址后重新查询接口。

用 `go test -race ./internal/remote -run 'ViewerUpdateRateLimit|ViewerUpdateProxy'` 复测限流、代理握手和下载。

检查、下载和本地验包在后台串行执行，设置页轮询结果。只查固定仓库的已发布标签，按渠道找最新兼容包，限长并核对签名、协议、构建号和摘要。见[合成更新回归](../../internal/remote/update_test.go)和[跨日调度](../../internal/remote/update_check_test.go)。

**[本机缓存](../../internal/library/viewer_cache.go)与[目录保护](../../internal/library/viewer_settings.go)**　在设置目录 `viewer/` 下分别用 `update.cache`、`update-preview.cache` 原子保存正式或预览清单与 APK，`update.check` 记录检查尝试时间。每个缓存文件独立加锁。重启先在后台重新验包，导出和更新请求只等待本地核验，不等联网。见[缓存恢复和路径替换测试](../../internal/library/viewer_cache_test.go)。

**[电脑更新包](../../internal/remote/update.go)与[设备验包](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/Update.kt)**　有效登录可请求 `/v1/update/info` 和 `/v1/update/apk`，与导出共用当前最高兼容包，无需打开工作库。若检查与下载之间换包，返回 409 提示重新检查。设备核对长度、摘要、应用标识、签名、版本名和构建号，交系统确认安装。启动时仅清理安装缓存里已安装或更旧的同应用 APK，保留新版和未完成文件。

### 书目与查询

**[书目](../../internal/library/viewer_catalog.go)与[书架](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/)**　短事务读已提交资料，事务外折叠系列。书目、详情和开册共用系列编号与原始创建时间（保留微秒）生成的引用。每批 256 张卡，游标绑定设备、库和快照，2 分钟过期。完整版本未变仍补取路径清理信息。大书目把前 24 张卡的预览（至多 128 KiB）与完整索引原子写入同一个缓存文件，重开可先显示预览。预览不参与版本确认、最近阅读排序或进度清理。

[详情](../../internal/library/viewer_detail.go)和封面各自核对版本。手机单列按需补取详情，只有屏中可见的卡片会加入请求队列。详情在核验登记包时以 `local.ArchiveImage` 统计 `members[].pageCount`，不解码图片，不在书目刷新时遍历全库 CBZ。字段缺失按未知处理，兼容旧服务与旧缓存。见[书架与历史测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/shelf/)。

**Go 只读查询接口**　[只读书架](../../internal/library/shelf.go)用 `library.OpenShelf(books)` 绑定当前工作库和目标库，不依赖远程设置、监听或设备登录。`List(ShelfFilter{})` 返回全库卡片与分组，`Query` 模糊查标题与标签，`Tags` 接收多个由 `Tags(query)` 候选取得的 `ShelfTagKey`，可与文字叠加。`Detail(cardID)` 返回完整成员资料并重新核验各册登记包。本地路径标识只在该次打开期间有效，切库或重开后丢弃旧书架。

没有 Viewer 时详情核验期间占用写入锁，繁忙时重试。已注册 Viewer 时沿用按册替换检查。远程入口复用相同查询，另行处理认证、设备游标、版本、登记证据和旧版字段。未新增 Wails 入口。用 `go test ./internal/library -run 'TestShelf|TestViewer'` 核对[无 Viewer 直接查询](../../internal/library/shelf_test.go)、旧句柄失效、登记包移走及 HTTP 结果。

### 详情与章节

**手机主题与系统栏**　[左侧菜单](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/CategoryDrawer.kt)的月亮和太阳按钮切换 [ViewerModel](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/ViewerModel.kt) 的 `nightMode`，与界面模式和工作库独立。[MainActivity](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/MainActivity.kt) 统一设置手机配色和透明系统栏，设置页把标题背景延伸到状态栏，独立搜索弹窗的遮罩较暗，两种主题都用浅色状态栏图标。

用合成书目检查两种配色，交叉切换系统明暗、旋转、重启和从阅读器返回，核对时间、电池图标及抽屉位置。见[偏好测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)和[侧栏测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/shelf/ShelfScreenTest.kt)。

**作品资料和章节**　[详情](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/BookDetail.kt)用 `POST /v1/detail` 的 `operation=metadata` 请求每册的语言、分类、备注和结构化标签。完整详情的每册 `tagGroups` 按类型列出 `namespace` 和 `indexes`。索引从 0 开始，指向本册原顺序的 `tagDetails`，避免重复传输标签。无标签时两者均为空数组。分组参与详情版本计算，书目、普通详情和页数请求均不带分组。见[书架分组测试](../../internal/library/shelf_test.go)和[接口兼容测试](../../internal/library/viewer_test.go)。

Viewer 按册解析分组，旧服务或缓存缺少分组时从结构化标签还原。只有文字时去除图片标记，不猜测标签身份。单列统计使用 `operation=counts`，仅取书目卡片和核验后的页数、可读状态，缓存与完整详情分开。系列沿用当前详情的成员和章序，按[资料分栏](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/Metadata.kt)汇总。

[书目和详情](../../internal/library/viewer_catalog.go)都包含章节编号 `chapter` 和作品特典标记 `special`。手机和电视选章共用显示规则。编号同为 `1` 时，正篇显示「第 1 章」，特典显示「特典 1」。仅改标记也会更新书目与详情版本。用 [`TestViewerSpecialEditRefreshesCatalogAndDetail`](../../internal/library/viewer_test.go) 验证带旧版本请求时返回新标记、章序和封面。

[顶部资料](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/DetailFields.kt)在封面右侧。手机单本、系列和章节详情省去导航行，封面和资料从系统安全区内开始，保留错误提示和重试。系统返回按当前层级关闭抽屉或退出详情。电视保留顶部返回焦点。手机上方用文字链接，下方每类占一行，标签保留紧凑底色。用交错的角色、原作和自定义标签检查分行、换行与同名标签的精确搜索，切到章节详情时只显示该章的标签。

手机和电视的单本、系列、章节详情中，封面与背景共用[同一张已解码的缩略图](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/Widgets.kt)，背景用 `ContentScale.Crop` 居中铺满整窗。电视沿用手机夜间模式的透明度和渐变遮罩，资料密集时降低封面不透明度。检查无标签和长备注样本，旋转或滚动时核对状态栏、按钮周边和底边无留白，切章不得残留旧封面。

阅读按钮独立于手机详情滚动网格，底部按实际按钮高度留空。用短标题与长系列对照，展开资料并滚到末行，核对按钮边界不变、末行可见、长章名不挤掉续读页码。

手机系列在竖屏用 `BottomSheetScaffold`，收起高度取自整行按钮实测高度，展开时整排按钮和章节列表至少占窗口高度的三分之二，受系统安全区域限制。

手机窗口宽大于高时用 `LandscapeDetail`。左侧用安全宽度的 34% 固定展示封面，标题和全部资料在右侧独立滚动，阅读和选章按钮固定在右侧底部。点选章或左滑打开右侧抽屉，右滑收起。抽屉覆盖资料区，内容避让系统栏和挖孔。手机横竖屏选章抽屉和两端的书架侧栏外缘都用直角，保留内部卡片、按钮和独立弹窗的圆角。检查展开资料并滚至末尾时封面边界不变，抽屉展开前后操作行左右对齐。

两种布局共用 `ChapterList`、阅读操作行和 `DetailPosition` 的抽屉开关及滚动位置。状态栏背景和详情共用遮罩，收起时不请求章节缩略图。用短系列和长系列分别检查抽屉位置，展开时旋转，核对按钮始终在列表上方、背景点按只关闭抽屉、返回后仍能看到原章节。滚至底部进阅读再返回时，详情为恢复中的系统栏预留空间，避免列表偏移。竖屏点靠下的章图或章名，转成横屏后返回，检查新视口中该章可见。列表重新测量后仅在所选章不再可见时定位一次，继续滚动不得回跳。

手机点章图看资料、点章名从该册首页读。续读章右侧的按钮与顶部「继续阅读」都使用 `History.plan` 的完整续读目标，保留页码、图片标识和图内位置。不可读章整行打开资料。「定位续读章」只滚动列表。检查读完当前章后可定位到下一可读章，定位后返回开头不改进度。

电视从「开始阅读」返回时，由最新的 `History.plan` 选择可用的阅读按钮，首次产生进度后优先聚焦「继续阅读」。明确选过「从头阅读」时才恢复到这个按钮。直接选章后仍按作品编号恢复原章节焦点。

电视宽屏资料分两列，系列的「章节」和「作品资料」共用一组页签。章节按 200 dp 最小列宽排布，一章一个焦点。左右按章序跨行，上下按网格实际列数移动。下一行尚未显示时也要保持列位置，末行缺列才落到最后一章。用三列长系列检查从第 18 章按下到第 21 章，再按上回到第 18 章。按确认从章首读，长按确认看详情，不可读章按确认也看详情。用遥控器和 `input keyevent --longpress 23` 分别验证长按只触发一次。返回时按作品编号恢复原章，若该章已被移出系列则回到页签。章节详情沿用原系列编号。见[资料测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/shelf/MetadataTest.kt)和[章节交互](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/shelf/BookDetailTest.kt)。

### 搜索与收藏

**电视遥控器**　[左侧菜单](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/CategoryDrawer.kt)与书架在同一窗口并排，保留书架列数。缩窄后用临时网格状态，避免末屏回填更多行后改写原滚动位置。一级菜单左键直达设置，确认或右键进入分组或收藏。分组内联编辑器只在确认后创建，避免打开侧栏时输入法抢焦点。在带软键盘的隔离模拟器上用 [ShelfScreenTest](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/shelf/ShelfScreenTest.kt) 检查长按左键、收起后回原卡（含末行）、百组直达设置、刷新改变排序（收起菜单前后分别返回结果）、两级返回、收藏确认和两处输入法。需要硬件键盘连接时仍显示软键盘。用手机模式另测左右抽屉、夜间模式和下拉刷新。

**每行漫画**　[列数菜单](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/ShelfColumns.kt)按窗口安全宽度、书架边距和列间距计算上限。手机沿用 `layout`，电视用 `tv-layout`，其中 0 表示自动。窗口缩窄只限制当前显示列数。电视三列时先给书名和最近阅读位置留出高度，再缩放封面。书架和章节按同一规则计算下一行焦点，确保完全在屏外的下一行也能沿同列选中。用[列数测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/shelf/ShelfColumnsTest.kt)核对宽度边界，在手机横竖屏、电视 3 列和最大列数下检查菜单取消、焦点恢复及重启后的偏好。

**阅读状态**　书架和详情复用[本机历史](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/Reading.kt)。封面进度和「最近阅读」的位置来自已显示的正文，选章标记取续读目标。系列进度按章等权，未读章计零。仅所有章节都读完时才显示 100%。不为进度额外拉取详情。用[历史测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/shelf/HistoryTest.kt)检查回翻、末图未到底、扫描移除和跨系列共用记录。

**书架工具栏**　[书架](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/ShelfScreen.kt)在手机把菜单、默认的「最近更新」提示及当前筛选放在同一个搜索框内。只观察网格实际消耗的上滑和用户下拉手势，保留原有惯性。手机书架仅在顶部下拉刷新，Material 3 进度指示器覆盖在列表上方，不挪动搜索框。电视顶栏固定单行，窄屏合并当前分类与搜索入口。刷新在左栏底部的设置旁。用遥控器确认刷新时在原按钮内展示进度，加载期间重复确认不应另发请求，完成后焦点仍在该按钮。用多屏合成书目上滑到中段再小幅下拉，核对手机收起和恢复、电视同排不动。顶栏收起时进入详情并从标签连续搜索两层，逐层返回时顶栏状态和原书卡屏幕坐标都应恢复。

**查找和收藏**　[顶部搜索框](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/TagSearchBar.kt)输入停顿 250 毫秒后用 `POST /v1/tags` 获取当前库内的标签候选，按原名或译名的精确、前缀和部分匹配排序，最多 24 个。只读旧库中多个定义对应同一类型和原名时，候选只保留匹配最靠前的一条。手机顶部输入框下分两行展示类型与原名、译名，已选标签与候选在键盘上方滚动。用 320 × 568 dp 合成设备连选两个标签后再输入，确认仍能滚动到最后一条候选。电视从输入框按 ↓ 到搜索操作和候选，用 → 选中加入筛选。

向 `catalog` 传 `query`，匹配系列名、原标题、整理后标题、日文标题、子标题、标签原名及译名，匹配范围不受候选数限制。单个精确标签沿用 `tag`，多个标签或同时输入文字用 `tags` 数组，按类型和原名去重。选定标签只传 `namespace` 和 `name`。若原名本身也含 Markdown 图片，则用去图文本和 `tag.nameHash`（完整原名的 SHA-256 十六进制摘要），在同一类型内核对两者后再按原名筛选，避免传输图片及误合并同名标签。

在[同一快照](../../internal/library/viewer_search.go)查找命中编号，先折叠完整系列，再逐个检查所有条件，允许不同章节分别命中，最后分页。从搜索结果的详情发起下一次搜索时，保留原卡和位置，释放该层结果列表。返回书架时用缓存和服务端更新复原，避免短预览截断原位置。按筛选条件隔离缓存，只有完整的全库书目才推进清理记录。

[标签管理](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/TagDrawer.kt)按 `shelfId()` 保存有序列表，类型和原名标识同一标签，刷新译名不改变顺序。用[查询测试](../../internal/library/viewer_tag_test.go)、[书架缓存测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/shelf/ShelfTest.kt)和[撤权测试](../../internal/remote/reading_test.go)复验。

用合成书库验证两章分别含 A、B 时可组合筛选 A 与 B，再叠加标题文字缩小结果。在手机从章节详情快搜、点 ＋ 确认、右侧管理排序和删除，再返回原章。电视在卡片上按菜单键进入左栏的「收藏标签」，搜索后返回，按确认仍要打开原卡。确认删除后核对焦点落到「完成」。

**标签小图**　[电脑端](../../internal/library/viewer_tag_icon.go)从已关联标签的译名中提取首个 Markdown 图片，缺少可用来源时再取原名中的图片，将去图文字和来源摘要返回给 Viewer。设备用 `POST /v1/tag-icon` 提交标签键和摘要，电脑复查当前关联和来源后才复用会话内最多 64 张图标。支持内嵌 PNG 或公开 HTTPS 443 地址，禁用代理、凭据和跳转，连接时检查最终地址。最多并发 3 个，超时 4 秒，输入和输出各限 256 KiB，边长不超过 256 像素。PNG、JPEG、GIF 首帧和静态 WebP 转为静态 PNG。Viewer 复用本机图片预算，失败只显示标签文字。见[图标验证](../../internal/library/viewer_tag_icon_test.go)。

**随便看看**　[书架](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/ShelfScreen.kt)按全库书目缓存[可读卡片集合](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/Browse.kt)，只有完整书目参与。点按时随机选一张卡，在当前页面打开普通详情，保留书架焦点和滚动位置。无需重新查询书目。用[书架测试](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/shelf/ShelfTest.kt)检查短预览、空库、部分可读的系列、分组与搜索返回。

手机[分类与收藏抽屉](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/CategoryDrawer.kt)共用一个 `AnchoredDraggableState`，从已打开的一侧长拖关闭时不会越过中间位置打开另一侧。背景延伸至状态栏，正文单独留出系统栏区域。手机工具栏移除收藏菜单按钮，仅用左滑打开右侧收藏。提前测量左侧列表。手机把快捷入口、固定标签、书库分组标题和底部设置放在分组滚动区外，按分组列表中的位置恢复当前项。高度不足时固定标签收进标题旁的选择按钮，EhViewer 同步与设置、夜间模式共用底栏，设置页保留完整说明。[侧栏测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/shelf/ShelfScreenTest.kt)提供实际同步入口，用长分组列表检查首项移出屏幕后各固定项的位置，横屏再验证固定标签和最末分组可选。[连接面板测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)覆盖低高度下从设置和连接页返回同步。

手机「书库分组」右侧的放大镜打开独立的分组搜索弹窗。弹窗单独保存输入和滚动位置，复用菜单的分组、固定标签和星标操作，关闭时丢弃弹窗输入。右侧收藏标签仅在可见时加载图标。关闭动画退到不足半个像素时收尾，避免不可见遮罩吞掉第一次点击。关闭时不放置内容、隐藏读屏节点，并复位搜索与焦点。

[分组](../../internal/library/viewer_catalog.go)在同一快照中复用已有的作者、社团和 Coser 关联，唯一匹配时附上去图后的 `tag`，兼容旧分组编号。旧 APK 可能丢弃同一版本书目中的分组标签。旧缓存仍可浏览，缺少 `storesGroupTags` 时首次联网不提交全库版本号。仅在全库刷新成功后，按 `shelfId()` 将能对应真实标签的旧星标追加到标签收藏并固定，写入后只移走已转换的旧编号。

右侧管理中的固定状态按标签身份保存，左侧按收藏顺序生成快捷入口，不改变原分组顺序。应用回前台和搜索页切换分开处理，各页记录已完成的刷新请求。全库书目加载完成后，点固定标签应只发一轮搜索，再点普通分组不应发起新的书目查询。用相同书目版本覆盖旧包，核对星标只迁移一次，再交叉验证取消固定保留收藏、删除后重开不复现。

单列停稳后才将可见卡片的页数查询加入队列，同时最多查询两张。再次拖动时不为新出现的卡片排队，仍留在界面中的卡片可以继续处理已排队的请求，避免来回拖动时重复取数。用[书架交互测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/shelf/ShelfScreenTest.kt)核对搜索、收藏顺序、手机和电视取消收藏确认、普通更新只标记手机侧栏的设置且不挤动书架、抽屉双向拖动、列数选择、不同排版及空书架的下拉刷新、单列统计与离线复用。

### 取图与缓存

**[开册与取页](../../internal/library/viewer_reader.go)及[客户端阅读器](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/)**　`open` 固定包版本并返回章序、总页数、布局和[图像尺寸](../../internal/pagecodec/viewer.go)。v1 新客户端通过 `operation=partial` 请求按需尺寸，`page` 指定落点，`-1` 表示反向过章的末页。桌面先按目录条目计数，再逐页读取图头，长图确定过半或不可能过半时停止，另保证落点尺寸可用。`pages` 中的 `null` 表示未探测，损坏页保留一个区段。后续按页随 `check` 返回 `size`，首次探测后重验当前包，按包版本和文件变更标记缓存尺寸。旧桌面忽略这两个开册参数，旧客户端不请求按需尺寸，两种情况均返回完整表。

图头读取上限 256 KiB。静图按显示宽度计算每段行数，目标不超过 4096 行或 4194304 像素，最少一行，再按高度确定段数并均分。手机和电视开册和补查尺寸时只要求每段至少有一行，坏页保留一段。修复了超过 65536 段时客户端拒绝开册或跳页的问题。[可见区段](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/Viewport.kt)通过二分跳过屏幕外和缩放后高度为零的部分，极端长宽比按可滚动的整数坐标等比缩放。按 PNG 的 `eXIf` 与 JPEG、TIFF 方向计算显示区段，映射回原坐标裁剪后仅旋转该段。常见非交错 8 位灰阶、RGB 及带透明通道的 PNG 用[逐行读取](../../internal/pagecodec/viewer_png.go)，保留两行和目标区段，仍校验整条压缩流。带调色板、`tRNS`、动画或特殊块布局等 PNG 及其余需要裁剪的格式沿用有像素上限的整图解码。

单段静态 PNG 透传前检查至 IEND，避免截断的图片被设备当成空白页。正文响应带长度，[连接层](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/Connection.kt)直接读入目标数组，每次最多使用应用堆上限的 1/4，无长度时为 1/8。大静图按采样后的尺寸解码。普通 GIF 和动态 WebP 沿用原播放器，超过工作画布预算或长边 8192 时由系统播放器缩放，按应用堆为三张原始 RGBA 帧留出空间。

服务端每次 `page` 或 `check` 都重开核验。预开册首次实际取图或复核通过前，仍按新开册门槛让出打包资源。

[服务端取图](../../internal/pagecodec/viewer.go)在有界图头中识别 APNG 的 `acTL`，整页按需转为动态 WebP，不写回 CBZ。包版本加上正文格式前缀 `p2-`，旧客户端连接新版电脑时也会重新取图，避免把先前缓存的 APNG 第一段当成整页。新客户端另按尺寸记录的 `apng` 标记区分缓存。动图校验或转换失败时尝试返回静态首帧，以响应类型参数 `ucm-first-frame=1` 标记。[设备解码](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/Picture.kt)保留能安全显示的首帧，失败时走坏页重试。见[取图测试](../../internal/pagecodec/viewer_test.go)和[远程阅读测试](../../internal/library/viewer_test.go)。

手机与电视在应用设置和阅读面板共用本机预加载距离。修改时更新现有会话的预读范围。默认按页码和页内区段编号递增的方向准备 3 个区段、递减的方向准备 1 个，也可选关闭、1 + 1、5 + 1 或 8 + 1。[预读顺序](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/ReadingWindow.kt)从可见窗口两端向外算。先取末尾可见区段的下一段，再取开头可见区段的上一段，最后按编号递增补齐。两端都可跨章，连续短章按预读距离继续向后补齐。回滑和反向跳页都不反转顺序。条漫新手势仍复核可见内容，能在原区段内平移时保留在途预取，需要重建窗口时再让位给前台取图。在现有位图额度内预解码紧邻静图及 GIF、动态 WebP 的首帧。预读用与正式播放相同的解码器提取首帧，缓存不持有播放器。使用系统播放器的大动图按显示宽度准备首帧，播放分辨率仍按原画布预算计算。命中已核验的首帧后，拖动预览直接显示该帧，正式可见时在后台重建播放器，收到绘制回调前保留首帧。重建失败时仅对仍可见的页面清缓存并重取，失败沿用前台错误处理。空间不足时仅保留压缩数据，首次取图或复核仍需等待时照常显示占位。往后超过第 3 段的预取在电视上只进磁盘，手机有剩余空间才同时放内存。

手机内存最多保留 64 个区段的压缩数据（32 MiB 与应用堆上限 1/8 取小），位图（含动图首帧）最多 5 张（48 MiB 与堆上限 1/6 取小），优先保留最近三次前台取图，再按本轮下一段、上一段和更远区段的顺序保留，避免远册挤掉紧邻页。准备上一页时预留已准备好的下一页位图所占空间。

电视含当前页最多 5 个区段，压缩数据和位图（含动图首帧）共用 24 MiB 与堆上限 1/12 中较小的额度。电视每轮预读先保留可见区段的压缩数据，再依次照顾下一段、上一段、最近读过和更远的区段。

用 [WindowTest](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/WindowTest.kt) 核对前后章预读、跨短章惯性、反向取消慢请求以及远册回收后的版本检查。用 ReaderCacheTest 限制位图空间，核对预读动图在按键翻页、回翻和拖动时直接显示首帧、下一页复用同一张位图、连翻两页回看无额外前台请求、远页仍可读盘且 30 秒后重新核验。

同一开册会话、版本、页码和区段在成功收取或复核后 30 秒内直接复用，跨章、过期重新核验。在一次前台滚动中，进入已预开的邻册时核验过的同一位置和区段，可在 30 秒内供紧接着的内存命中使用一次。换操作、换区段和从磁盘读取仍须单独核验。切后台、前台进入错误占位或后台确认失效时清空正文内存缓存。预读失败保持静默，前台重新请求仍失败才在占位页提示，连接层撤权和切库仍然立即生效。见[缓存与重试测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/ReaderCacheTest.kt)。

前台请求收到 `updated` 时，[阅读状态](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/ReaderState.kt)只保存重开提示与章、页、图像标识和图内位置，立即撤下画面和滑动预览，关闭本次阅读会话并清空预取。重开中途切后台则恢复提示。断网或电脑忙时保留上次已核验的场景供重试。相邻册尚未打开时，临时错误和手动选到不可读册都保留原来的页码，已显示的正文继续可见，换章提示提供重试。画面拼好后保留当前窗口、滑动预览、失败待重试的册及最多两册离屏会话。优先保留两侧紧邻册，跨多个短章时暂留在途请求使用的册。关闭预读或折返取消后，按最新可见范围回收，不关闭新操作已接手的册。压缩数据按路径、作品、包版本、页、区段和 APNG 标记区分，重新开册后用新会话复核。`close` 或闲置 5 分钟使会话失效。见[服务端测试](../../internal/library/viewer_test.go)和[翻页与迟到响应](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/reader/ReaderTest.kt)。

**[磁盘缓存](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/shelf/ShelfCache.kt)与[正文区段](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/PageCache.kt)**　同一登录的书目、详情、封面和正文共用一个实例。按本机「缓存大小」设置缩减额度时先淘汰旧图片，保留当前完整索引。压缩正文连同图片标识和类型按页、区段与包版本校验摘要，临时文件写完才替换。读盘命中后先向电脑发当前会话的 `check`，通过后才解码和复用。注销与缓存读写互斥，旧实例不能在清理后重新写入。见[磁盘回归](../../viewer/app/src/test/java/com/ulleo/ucm/viewer/reader/PageCacheTest.kt)、[内存与重新核验](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/ReaderCacheTest.kt)和[手机及电视容量选择](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/ConnectionPanelTest.kt)。

**[打包优先](../../internal/library/viewer_http.go)**　替换过程中暂停对应册。详情只传卡片编号，需按各册 GID 复核，单本或包含该册的系列返回 `busy`。详情核验失败或 `open`、`check`、`page` 判断不可读时，若请求期间有替换开始则返回 `retry`，以免把短暂缺包或双硬链接状态存入缓存或当作跳章依据。后三个请求核验成功后，若回包前替换计数有变化，再按本次会话核验登记包。换成新版返回 `updated`，其他册打包或原包回滚后复核通过则照常返回。只额外核验一次，期间再发生替换则提示重试。开册通过最终检查才登记会话，写网络响应时不持锁。见[单册重打时的详情、开册和取页测试](../../internal/library/viewer_test.go)。批量打包和转换期间先拒绝预取和封面，按转码占用情况暂停开册、跨章和取页。重试由读者发起。

### 翻页与连读

[清单](../../viewer/app/src/main/AndroidManifest.xml)声明由 MainActivity 处理方向和尺寸变化，保留当前页面并按新视口重排。手机横划直接平移当前页，同册已确认且已解码的邻页在触摸事件内交给界面。未取到时，松手动画独立于取图完成。横划和条漫滚动露出的缺口以及整屏占位都透出所选阅读背景。手机点按两侧、音量键翻普通页、电视方向键翻普通页和两端进度条跳页先切换逻辑页码。直接跳页时，若当前场景已经绘制且没有错误，[阅读画布](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/ReaderScreen.kt)保留它直到新图就绪，避免复核或解码期间闪过整屏底色。已滑离、未画过或失败的场景不能用作过渡。继续翻页取消已越过的请求，保留最后实际显示的 Scene 供回退，迟回不得覆盖新页或写进度。

[单页错误占位](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/PageMessage.kt)和正文互斥。前台先记录补取尺寸的目标页，新册已打开但正文不可读时使用新册的目标页码。保留重试操作及条漫待滚动距离，改为翻页、换章或切换排版时舍弃旧位移。条漫已显示到图底时，再往前滑一次就显示下一页的错误。错误页允许触控、按键和进度条继续翻页，电视确认键重试。用 ReaderToolsTest 检查错误页交互和进度，用 WindowTest 检查首页失败、跨章重试、图底续读和短条漫回翻。

加载提示延迟 500 毫秒，工具栏展开时加载圈跟随页码。直接跳页仍保留画面、工具收起时，在画面中央用小面板显示加载圈和目标页码。收起工具栏且有足够占位时，加载圈放在缺口正中，目标页码放在下方。没有正文时整页居中，仍显示当前页且缺口小于 32 dp 时在当前页码旁显示小圈。

放大后只有超过图片左右边缘的位移参与翻页。复核已显示区段时，同一册的多个区段合并为一次检查，跨章分别检查。

条漫用 VelocityTracker 记录单指速度，松手后沿用 Compose 列表的减速曲线，复用手指滚动的边界与可见区段检查。再次按下只停止滑行，不误开工具。同册取图期间继续消耗位移。屏幕顶端越过已显示的整张图后，按每张未加载图片一屏计算目标页和偏移，保留到原图的距离以便反向滑回。缺口扩展至整屏时复用在途取图，越过落点才切换请求。条漫首次复核期间只在绘制阶段平移已显示区段，跨页缺口先显示页码，复核通过后才提交位置或拼入新区段。

[阅读设置](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/ReaderSettings.kt)分别记住手机和电视的背景、时间、页码和进度条偏好。手机竖屏双行、横屏单行，控件避开系统手势。电视确认打开进度条，下键优先选下一章，左右选择后确认换章，上键回进度条，再上选齿轮。菜单直达设置，返回恢复原层级。错误页在工具收起时确认重试，工具打开后由面板处理确认。

手机和电视把本次模式保存在 `ReaderState`，取相邻册和重排时共用。只在首次成功打开漫画时读取按册偏好，记录该册的自动识别结果。后续换章不会改变排版。点选模式时只写当前册的登记键，手机与电视分别保存。选自动会清除当前册的偏好并使用首次识别结果。手机音量键翻页和平滑滚动分别保存在本机 `reader` 偏好中。电视同册翻页复用占位，适宽回翻从上页底部开始，加载时打开工具显示目标页码。[电视阅读工具](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/ReaderControls.kt)拦截进度条的上下方向键用于焦点移动，左右键只改当前册的预选值，确认才交给跳页逻辑。用 ReaderToolsTest 核对连按、长按松手、迟到的图片、失焦、错误返回及短屏滚动，用 WindowTest 验证普通章手动连读、按册保存与清除、退出重开及音量键开关的作用范围。

[阅读状态](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/ReaderState.kt)在上下连读时对电视上下键和已开启平滑滚动的手机音量键区分点按和长按。180 毫秒内松手执行约八成屏的一步，长按用 Compose 帧时钟按每秒 0.8 屏滚动，等待在途帧，松手取消未完成的滚动。其余阅读按键仍按下立即翻一次，达到系统长按阈值后每隔至少 300 毫秒前进一步，忽略系统重复按键。松开、失焦、离开阅读或电视打开菜单时停止。按占位页码和偏移或当前页与预览位移判断是否已移动，同册落点已变化就能继续，跨章等落点未定时才等前次操作结束。见[手机和电视阅读交互测试](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/ReaderToolsTest.kt)。

手机「刷新率」保存在本机 `reader` 的 `dynamicRefresh`，默认开启。音量键平滑滚动达到长按阈值后发出请求，随每次位移续期。拖动、横翻松手后的翻页或回弹、惯性滑动和缩放共用同一计时器，200 毫秒没有移动时撤回。松键仍立即停止位移。[阅读画布](../../viewer/app/src/main/java/com/ulleo/ucm/viewer/reader/ReaderScreen.kt)仅在手机阅读窗口前台且有焦点时请求高刷。Android 15 起使用 Compose 的 `FrameRateCategory.High`。Android 16 起确认屏幕支持自适应刷新率时仅使用此提示，其余设备兼用或单用窗口的 `preferredRefreshRate`，在系统公布的刷新率中取最高档，跳过普通 60 Hz 屏和已有指定显示模式的窗口。结束时只恢复自己设置的值。

用 ReaderToolsTest 和 WindowTest 核对手机偏好、长按首帧、跨章与反向、惯性滑动、停指后回弹、原地双指触摸、停止和窗口偏好恢复。真机用同一组合成图片，在「动态高刷」和「跟随系统」下分别长按音量键、拖动、轻扫和缩放，对比屏幕刷新率和实际绘制帧间隔。长按期间不要触屏，以免系统触摸提速影响结果。检查静止、失焦、退后台和返回书架时结束请求。

手机通过系统手势左右边距扣除导航栏占用来识别侧边手势区。有侧边手势时只隐藏状态栏，正文延伸到透明导航栏下方，工具避开手势条。侧边开始的单指拖动留给系统返回，避免系统接管前先翻页。其他设备保留原有全屏方式。阅读设置打开时停用底层画布手势。手机顶部和进度条面板在内边距外参与触控命中，文字、边框与空白均不向下透传。切章后保留工具，切章失败时在顶栏下方提供重试。用手势导航从左右边缘各滑一次，逐层核对设置、工具、正文和详情，检查页码不变。

手动回归时在普通册中间或条漫半屏来回旋转，核对页码、图内位置和返回层级。展开工具、设置后分别用音量键翻页，再关闭开关核对是否交还系统。手机点按进度条立即跳页，拖动时只预览目标页，松手才跳转。两种操作提交后都清空预览并保持工具展开，电视确认跳页仍收起工具。用 [MotionTest.jumpPastPendingPage](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/MotionTest.kt) 核对只唤出一次工具就能跳过加载中的页，再按返回只收起工具。

### 滑动测量

[滑动测量](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/MotionTest.kt)默认跳过。用独立的竖屏 Android 模拟器，先关闭系统的首次全屏提示，设 `ANDROID_SERIAL` 指向该模拟器。日常验收只安装正式签名试用包，连接隔离的合成工作库，分别验证快速连按、长按、松手停止、反向回翻、适宽触边换页和条漫跨页。下方的仪器测试命令只适用于已有配套测试环境，不能直接给试用包安装旧调试签名的测试组件。

```sh
adb -s "$ANDROID_SERIAL" shell am instrument -w -e motion true -e delay 140 \
  -e class com.ulleo.ucm.viewer.reader.MotionTest \
  com.ulleo.ucm.viewer.test/androidx.test.runner.AndroidJUnitRunner
```

复跑旧版时，在独立目录取出 `0d6feed` 的 `viewer/` 并复制同一份测试。该版手机主题是私有变量，在测试源集同包补一个 `ViewerTheme(false)` 的适配函数，复用旧版 `MainActivity.kt` 的手机配色调用 `MaterialTheme`。

对照时固定分辨率、刷新率和模拟器负载，分别以 0、140、260 毫秒模拟取页和复核。加 `-e miss true` 模拟预取失败，比较命中和前台重新加载。

测试向实际 Compose 窗口分发触摸事件，用 PixelCopy 采样画面中线。比较首次移动到像素变化的时间、相邻正文出现时间、连续 36 次移动中采到的变化次数，以及 FrameMetrics 的窗口帧耗时。普通单次拖动的像素变化只统计首次移动派发至抬手，帧统计包含抬手后约 40 毫秒。`revealMs` 和 `previewMs` 分别估计横划右边缘开始露出正文与完全显色的时间。

`neighbors` 正反向测试采到抬手后模拟延迟再加 260 毫秒，`rapid` 连划测试另记每笔变化和末次抬手后 1.2 秒的过渡。两者同时采样最外侧和内侧的合成色带。区分黑帧、夜间阅读背景、旧灰色遮罩和其他偏色，并用红通道确认确实看到了邻页。暖缓存时正反向长划和短划都应在手指抬起前直接显色。

`loadingInPageGap` 暂停下一页响应，检查横划和条漫的加载圈跟随缺口中心，正文到达后消失。新增反馈可用同一份测试复制到 `18b3d52` 的独立副本复现，无需主题适配。

`fling` 在 1080 × 2220 竖屏从条漫第 1 页的 80% 开始，测松手后 40–160 毫秒和再次按下后 50–210 毫秒的绿通道变化，核对滑行越过接缝、反向回滚、按停后无漂移且未打开工具，再单击确认工具仍可用。另测从条漫回翻到普通章时不松手继续横拖，确认仍沿用连读，竖拖可回到原章。实际显示延迟还受屏幕和设备影响。确认四次快速拖动落在第 5 页，条漫已显示区段的移动不等待网络。

用 `turnPastPendingPage`、`scrollPastPendingPage`、`jumpPastPendingPage` 挂起第 2 页，核对横划、条漫和点击进度条能分别显示第 4、3、10 页，横划落地后不留旧图，直接跳页保留原图，两者等图时都不记进度。`volumeTurnsPastPendingPage` 和 `heldVolumeScrollsPastPendingPage` 向阅读窗口发送音量键，检查占位回翻、连续按键和条漫长按松手后的落点。用 [WindowTest](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/WindowTest.kt) 验证惯性越过占位、反向回到原图和落点图内偏移。

### 回归与真机验收

在仓库根目录完成[常规验证](../development.md#测试与验证)和 [Android 构建](../development.md#viewer-构建与签名)。以下 Go 命令用合成数据检查并发和书目处理耗时。[遥控器连翻与适宽](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/ReaderCacheTest.kt)等设备测试在前述 Android 构建中编译。配套设备测试还覆盖[动图播放与换包后清除旧画面](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/AnimationTest.kt)及[重开中断后的迟回与进度、同册短末图、普通章和条漫之间按首册或手选模式连续滚动、多册同屏、坏页前的尾部、跨章续读与上下章换包重开](../../viewer/app/src/androidTest/java/com/ulleo/ucm/viewer/reader/WindowTest.kt)。

```sh
go test -race -count=1 ./internal/remote
go test -race -count=1 ./internal/library -run '^TestViewer'
go test ./internal/library -run '^$' -bench '^BenchmarkViewerCatalog' -benchtime=3x
go test ./internal/pagecodec -run '^TestViewer' -bench '^BenchmarkViewerPNGPart' -benchmem -benchtime=3x
```

[双设备撤权回归](../../internal/remote/reading_test.go)用真实导入和打包流程，经回环 HTTPS 验证两台设备不能互用会话，撤权后服务端立即拒绝该设备复核和重新取图。设备本地已确认的正文仍受上述 30 秒复用期限限制。历史版本曾用 API 26 和 37 模拟器联调登录、独立续读和撤权。当前最低系统用 API 30 回归。回环绕过实际局域网发现，电视入口模拟也无法验证遥控器和电视系统安装限制。书目基准不含网络、解码和渲染。

**正式验收待实测**　按 [#60 的验收路线与性能目标](https://github.com/ulleo/ucm/issues/60)记录设备、系统、版本、网络、初始状态、预期、实得和计时。仅用隔离配置、临时工作库和合成图片，前后核对原件，纯浏览还要比对书目与 CBZ。

1. macOS 接一台安卓手机和一台电视或盒子。分别试发现、手填、拒绝权限和重新登录。用《雨》《四季》《鲸落之夜》核对跨组章序、手机合章第 15 页和电视首章第 2 页独立续读、条漫图内位置、GIF、APNG 和动态 WebP 播放次数。电视用方向、确认、菜单和返回。另测断线、撤权、同名换库、搬迁、扫描中断、换包和打包繁忙。
2. Windows 复验开关、授权、发现与手填、登录、读图、重打、撤权、导出和升级。比对两种 Mac 和 Windows 导出、独立下载、局域网更新的 APK 字节。用同签名高构建号完成系统确认和覆盖安装，核对记录保留，另测取消、损坏、错误签名与协议不兼容。
3. 在真机分别测 2,048 册与 10,000 册的首屏、封面、完整索引及缓存启动，再测阅读响应。家中局域网正常阅读每项 20 次至少 19 次达标。外出网络、打包并发和内存压力单列。模拟器和本地构建结果不能替代真机性能、Windows 运行或正式签名升级验收。
