# Android TV 对纯遥控器应用有哪些兼容要求？

[ucm Viewer 决策地图](https://github.com/ulleo/ucm/issues/41)要求电视独立连接电脑。验收时关掉手机，在目标电视或盒子上安装候选包，从系统桌面冷启动，只用四个方向键、确认和返回走完全程。以下按 Android TV OS 核对，普通安卓盒子的桌面和输入法需逐机确认。本文不决定框架、分包、接入方式或分发渠道。

## 从安装到打开

| 检查项 | 平台行为与工程影响 |
| --- | --- |
| 系统能否安装 | 设备 API 级别低于 `minSdk` 时系统拒装。含原生库时核对设备支持的 ABI。目标 API ≥ 31 时，带意图过滤器的组件须显式声明 `android:exported`，供桌面启动的 Activity 设为 `true`。[最低版本](https://developer.android.com/guide/topics/manifest/uses-sdk-element) · [原生库](https://developer.android.com/ndk/guides/abis) · [Android 12 变更](https://developer.android.com/about/versions/12/behavior-changes-12) |
| 电视桌面能否找到 | 电视入口声明 `MAIN` 和 `LEANBACK_LAUNCHER`，提供图标与本地化横幅。缺少该过滤器，即使通过开发工具装上，标准电视桌面也不显示，电视端 Play 同样不可见。[电视入口与资源](https://developer.android.com/training/tv/get-started/create) |
| 手机与电视共用安装包 | 保留手机的 `MAIN` 和 `LAUNCHER`，另提供电视入口。`android.software.leanback` 设 `required="false"`，否则 Play 只向电视提供。共用入口逻辑可用 `FEATURE_LEANBACK` 识别电视，提供适合遥控器的布局。[电视工程](https://developer.android.com/training/tv/get-started/create) · [设备识别](https://developer.android.com/training/tv/get-started/hardware) |
| 同一工程分别构建 | 可按构建变体拆清单、资源和依赖，电视专用包可要求 Leanback。逐包看合并清单，依赖带入的 `uses-feature` 与本地声明冲突时，`required` 默认取逻辑或，可能重新变为必需。[构建变体](https://developer.android.com/build/build-variants) · [清单合并规则](https://developer.android.com/build/manage-manifests) |

任何支持电视的包都要显式声明 `android.hardware.touchscreen` 的 `android:required="false"`。检查模拟触摸、竖屏、相机及自动对焦、麦克风、GPS、电话等依赖。相机、录音和 Wi-Fi 状态权限也可能让 Play 推断硬件必需，排除无摄像头或只有网线的设备。可选能力要显式标为可选，运行时检查并提供替代路径。Android 安装器本身不按 `uses-feature` 逐项拒装，Play 会据此过滤。[电视硬件与权限](https://developer.android.com/training/tv/get-started/hardware) · [特性过滤](https://developer.android.com/guide/topics/manifest/uses-feature-element)

## 只用遥控器走一遍

| 场景 | 系统行为或官方设计建议 | Viewer 原型和真机检查 |
| --- | --- | --- |
| 独立连接 | 电视版 Gboard 只支持部分输入类型。软键盘不保证逐键发送硬件事件，返回键可收起键盘。[屏幕键盘](https://developer.android.com/training/tv/get-started/onscreen-keyboard) · [键盘事件](https://developer.android.com/develop/ui/views/touch-and-input/keyboard-input/commands) · [收起键盘](https://developer.android.com/develop/ui/views/touch-and-input/keyboard-input/visibility) | 按电脑给出的信息完成连接。若需手输，实测地址中的点号、端口分隔符等所需字符，验证纠错、提交、取消和失败重试。收起键盘后仍能操作表单。无需手机扫码、语音或实体键盘。 |
| 书墙、分组、详情 | 方向键按可聚焦元素的位置移动焦点，确认激活当前项。建议首次进入就有清晰可见的焦点，滚动时保持可达。[电视导航](https://developer.android.com/training/tv/get-started/navigation) | 从书墙进出分组菜单，选「甲」→《四季》→ 第 1 章。试长列表、首尾、不满一行、加载后和空结果，从沙发距离确认焦点清晰可见、移得出去，边缘控件未被裁切。 |
| 阅读 | 普通遥控器有方向、确认、返回和系统主页键，额外键和确认键码可能因控制器而异。长按会重复触发按下事件，蓝牙遥控器休眠重连可能触发配置变化，需处理界面重建风险。[控制器](https://developer.android.com/training/tv/get-started/controllers) · [按键重复](https://developer.android.com/develop/ui/views/touch-and-input/keyboard-input/commands) | 用原配遥控器验证单次翻页、长按、打开和关闭阅读控件、断连重连。确认一次只执行当前操作，不误翻页，不依赖菜单键或触摸。 |
| 返回原位置 | 建议返回上个目的地，连续返回最终到系统桌面，避免退出确认或菜单循环。主页键直接回系统桌面。页面临时状态与跨会话数据的生命周期不同。[返回设计](https://developer.android.com/design/ui/tv/guides/foundations/navigation-on-tv) · [状态恢复](https://developer.android.com/topic/libraries/architecture/saving-states) | 收起浮层后从阅读页返回原章节，再回「甲」中《四季》的焦点和滚动位置。另测退出重开，电视续读自己的章页，手机仍停在合章第 15 页。 |

**直连局域网电脑**需声明 `INTERNET`。在 Android 17 及以上且目标 API ≥ 37 时，直接访问手输的局域网地址还要声明并在运行时检查、申请 `ACCESS_LOCAL_NETWORK`，实测拒绝和撤销。系统服务选择器授予的特定地址有例外。若考虑明文 HTTP，目标 API ≥ 28 时 Android 网络安全配置默认禁用明文流量。[联网权限](https://developer.android.com/develop/connectivity/network-ops/connecting) · [局域网权限边界](https://developer.android.com/privacy-and-security/local-network-permission) · [网络安全配置](https://developer.android.com/privacy-and-security/security-config)

## 选择 Google Play 时才适用的分发条件

- 上传支持电视的 AAB，由 Play 按设备生成 APK。上传电视截图，选择加入 Android TV 并通过审核。电视专用发布轨道可选。[应用包](https://developer.android.com/guide/app-bundle) · [电视分发](https://developer.android.com/training/tv/publishing/distribute) · [发布轨道](https://support.google.com/googleplay/android-developer/answer/13295490?hl=en)
- [TV Ready 最低质量清单](https://developer.android.com/docs/quality-guidelines/tv-app-quality)要求五向键可达全部功能、无需菜单键、连续返回能到桌面。横屏全屏，文字和控件不被屏幕边缘裁切。启动横幅含应用名，尺寸 320 × 180，图标至少 160 × 160 像素（xhdpi）。`minSdk` ≤ 31。TV-G6 自 2026 年 8 月 1 日起要求支持 32 位和 64 位架构及 16 KB 内存页。语音搜索属于更高等级。
- [同一清单](https://developer.android.com/docs/quality-guidelines/tv-app-quality)的 TV-WB 要求网页内容使用 WebView，不能拉起外部浏览器。若接入涉及登录，TV-G5 要求提供审核凭据。静态漫画阅读还应按 TV-BY 允许设备进入环境模式，音视频播放键规则只针对相应媒体。

[本次调研](https://github.com/ulleo/ucm/issues/44)仅核对官方资料。尚未在目标电视或盒子上验证，具体翻页键位、刷新后原条目消失时的焦点去向留给原型确认。
