<p align="center">
  <img src="frontend/public/ucm.svg" width="104" height="104" alt="ucm 图标">
</p>
<h1 align="center">ucm</h1>
<p align="center">ulleo Comic Manager · 在电脑上整理漫画，用电脑、手机或电视阅读</p>
<p align="center">
  <a href="https://github.com/ulleo/ucm/releases/latest">下载正式版</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="docs/operations.md">操作手册</a> ·
  <a href="docs/development.md">开发文档</a> ·
  <a href="https://github.com/ulleo/ucm/issues">反馈问题</a>
</p>

**ucm** 把图片文件夹、ZIP 和 EhViewer 下载的漫画放在一起管理。你可以在电脑上翻看原件，整理标题、标签和系列，再生成带 `ComicInfo.xml` 的 CBZ，交给 Kavita 或配套的 **ucm Viewer** 阅读。

- **在电脑上整理**　支持 macOS 和 Windows。已有原件始终只读。扫描、编辑、打包和 WebP 转换可以离线完成，也可按需联网补全标签。
- **在电脑上阅读**　同一个桌面版可以在「整理」和「书架」之间切换。从书架读本机或局域网另一台电脑已入库的 CBZ。阅读进度和收藏各自保存在阅读设备上。
- **在手机或电视上阅读**　用同一份 Android 应用连接电脑，按书名和多个标签找书，收藏常用标签。普通漫画左右翻页，条漫上下连读。大图按设备能力缩放，遇到坏页可在原页重试或翻到下一页。两台设备分别记住阅读位置。

## 下载与安装

打开[发布页](https://github.com/ulleo/ucm/releases)，展开 **Assets**。第一次使用先装桌面版。以 `v` 开头的版本提供桌面安装包，`android-` 开头的版本单独更新 Viewer。标有 **Pre-release** 的是预览版。可用同一版本的 `SHA256SUMS.txt` 核对下载文件。

| 设备 | 选择文件 | 安装 |
| --- | --- | --- |
| macOS 13 及以上，Apple 芯片 | `ucm-v…-macOS-arm64.dmg` | 打开镜像，把 `ucm.app` 拖到「应用程序」 |
| macOS 13 及以上，Intel | `ucm-v…-macOS-x64.dmg` | 同上。可在苹果菜单的「关于本机」查看芯片或处理器 |
| Windows x64 | `ucm-v…-windows-x64.zip` | 解压后运行 `ucm.exe`，需要 WebView2 |
| Android 11 及以上的手机、电视或盒子 | `ucm-viewer-<版本号>.apk` | 也可在桌面版「设置 → Viewer 安装与更新」点「导出 APK」 |

macOS 包使用临时签名，未经 Apple 公证。Windows 包未签名。系统可能提示无法验证开发者。

## 快速开始

首次打开选择「管理本地漫画」，ucm 会自动建库并进入「我的漫画」。只想阅读另一台电脑的书库，可直接选「连接远程书库」，无需在本机建库。[如何使用桌面书架](docs/operations.md#桌面书架)

**工作库**保存整理记录，**目标书库**存放打包后的 CBZ。

| 已有文件 | 从哪里开始 |
| --- | --- |
| 图片文件夹或 ZIP | 按[下方步骤](#从原件到第一本-cbz)先试一本 |
| 手机上的 EhViewer 下载 | 在电脑上设置下载目录，手机 Viewer 选书，电脑确认后[逐本同步](docs/operations.md#从手机同步-ehviewer)。 |
| 电脑上的 EhViewer 下载目录 | 「添加漫画来源 → 设置 EhViewer」，选择下载目录，保存后点「快速扫描」。会同步整个目录。[如何选择目录](docs/operations.md#同步-ehviewer-下载目录) |
| 只剩 ucm 打包的 CBZ | 先设置「目标书库」，再点「更多工具 → 从 CBZ 恢复」。[可恢复的内容](docs/operations.md#只有-cbz-时恢复工作库) |
| `.ucm-backup` 备份 | 「设置 → 备份与恢复 → 选择备份文件」，核对路径后恢复。默认打开新副本。[恢复与覆盖](docs/operations.md#从备份恢复) |

### 从原件到第一本 CBZ

1. **选来源**　在「添加漫画来源」中点「添加本地目录」。单本图片就选直接存放图片的文件夹，ZIP 就选它所在的文件夹。点「保存并预览」后，ucm 也会扫描所有子目录。
2. **只导入一本**　扫描完成后点「查看预览」。清空筛选，点「取消筛选内勾选」，再勾选一本，确认只选中一本后点「导入 1 本」。
3. **核对并分组**　打开作品详情，点封面就能在电脑上看原件。缺少作者时，点「编辑」和作者旁的「＋ 添加」，输入名字后点「添加」，再点「保存修改」。点「自动整理」并检查目标分组。多个作者可用「按标签分组」选择。
4. **选输出目录**　打开「设置 → 工作库与打包」，选择「目标书库」。来源和目标书库要分开，不能互相包含。默认转成 WebP，部分图片会有损压缩。想保留原图格式，先关闭「转换图片为 WebP」，最后点「保存设置」。
5. **打包入库**　回到作品详情，点「打包入库」。成功后核对「入库路径」，点「打包目录」即可找到 CBZ。

**请单独保管原件和 CBZ。** 工作库备份不含这两类文件。入库成功也不能证明原件中的全部内容都已收录。[如何核对扫描和打包结果](docs/operations.md#怎么看扫描和打包结果)

### 从书架阅读这本书

本机直接切到「书架」，无需开启服务。在另一台电脑上安装同一版本的 ucm，选「连接远程书库」，按下方步骤在主机开启服务并配对。

### 在手机或电视上打开这本书

1. 电脑和设备连接同一可信局域网。电脑打开「设置 → 远程阅读」，设置访问密码，打开「开启服务」，允许当前网络。记下显示的 IP 和服务端口。
2. 打开 Viewer，在「附近的电脑」选择这台电脑。找不到时用「手填地址」输入 IP 和端口。逐组核对两端校验码，完全相同后再输入密码登录。
3. 在「最近更新」打开刚入库的漫画，选「开始阅读」。手机轻点中间打开阅读工具。电视按确认键打开工具，左右预选页码后再按确认跳转。

登录的设备可以看到当前工作库的书目和详情，**正文只读已入库且核验通过的 CBZ**。阅读时电脑需保持运行。想关掉主窗口继续读，可启用[后台运行](docs/operations.md#在后台运行)。若通过内网穿透连接，请按[首次连接](docs/operations.md#首次连接)分别填写内外网地址。

## 继续使用

| 想做什么 | 查阅 |
| --- | --- |
| 整理更多漫画 | [复扫来源](docs/operations.md#复扫或移除本地来源) · [管理系列](docs/operations.md#编辑与系列) · [批量处理](docs/operations.md#批量操作) · [转换已有 CBZ](docs/operations.md#转换已有-cbz) |
| 阅读和找书 | [电脑阅读](docs/operations.md#独立窗口浏览漫画) · [手机手势](docs/operations.md#手机翻页和音量键) · [电视遥控器](docs/operations.md#电视遥控器) · [标签搜索](docs/operations.md#搜索组合和收藏标签) · [缓存和更新](docs/operations.md#断线切库与更新) |
| 恢复连接 | [固定端口](docs/operations.md#固定内网穿透的服务端口) · [改密码后登录](docs/operations.md#改密码后重新登录) · [重新配对](docs/operations.md#重新配对) |
| 迁移或排查 | [备份与日志](docs/operations.md#备份与日志) · [只能看封面](docs/operations.md#远程阅读连不上或只能看封面) · [常见问题](docs/operations.md#常见问题) |

从 EHV Organizer 升级时，请先退出旧版并做好备份，再按[迁移说明](docs/operations.md#从-ehv-organizer-迁移)核对工作库和文件位置。

## 许可证

项目代码采用 [GNU 通用公共许可证第 3 版](LICENSE)，仅限第 3 版（`GPL-3.0-only`）。
