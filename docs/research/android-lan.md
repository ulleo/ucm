# Android 访问电脑上的局域网阅读服务有哪些平台限制？

2026-12-28 核对，适用于手机或 Android TV 应用从 UCM 设置取得地址后访问电脑的场景。尚未实测或选定方案。

**手填地址省去服务发现，仍受局域网权限限制。** Android 17 上目标 SDK ≥ 37 时，直连和自行扫描都需要授权。若电脑发布了可发现的服务，用户可以通过系统选择器只授权该服务。两条路径都要另外满足 HTTP 或 HTTPS 的要求。[Android 17 行为变更](https://developer.android.com/about/versions/17/behavior-changes-17) · [网络安全配置](https://developer.android.com/privacy-and-security/security-config)

## 首次连接需要哪些权限

应用在清单声明 `INTERNET` 用于联网。读取网络状态或用 `NetworkRequest` 指定发现网络时还需 `ACCESS_NETWORK_STATE`。两者都是安装时授予的普通权限。[联网指南](https://developer.android.com/develop/connectivity/network-ops/connecting) · [NsdManager](https://developer.android.com/reference/android/net/nsd/NsdManager)

| 设备系统与应用目标 SDK | 手填电脑 IP 或主机名 | 应用自行发现服务 |
| --- | --- | --- |
| Android 16 及以前，默认配置，任意目标 SDK | 无额外局域网运行时授权 | 无额外局域网运行时授权，Wi-Fi 组播另见下文。[局域网权限](https://developer.android.com/privacy-and-security/local-network-permission) |
| Android 16，开发者主动开启旧预览开关 `RESTRICT_LOCAL_NETWORK` | 进程内连接被拦，测试时在清单声明 `NEARBY_WIFI_DEVICES` 并由用户在设置中授予后可恢复 | 自行发送 mDNS 包受限，进程外 `NsdManager` 当时不受限，可能发现后连不上。该测试机制已弃用。[Android 16 测试说明](https://developer.android.com/about/versions/16/behavior-changes-16) |
| Android 17 及以上，目标 SDK ≤ 36 | 凭 `INTERNET` 暂获隐式授权 | 同左。官方要求此时不声明、不申请新权限。[兼容规则](https://developer.android.com/privacy-and-security/local-network-permission) |
| Android 17 及以上，目标 SDK ≥ 37 | 清单声明 `ACCESS_LOCAL_NETWORK`，连接前检查并按需申请运行时权限。TCP 直连和 `.local` 解析都受限 | 自行枚举服务、收发组播同样受限。可改用系统选择器。[正式版规则](https://developer.android.com/privacy-and-security/local-network-permission) |

Android 17（API 37）已于 2026-06-16 正式发布。新权限属于“附近的设备”组，已有同组授权时可能不再弹窗。拒绝或撤销后，受限 TCP 常表现为超时，UDP 常返回 `EPERM`。仅凭超时无法判断电脑离线。可在设置中恢复授权，或改用系统选择器。改填 IP 无法绕过限制。[发布公告](https://developer.android.com/blog/posts/android-17-is-here) · [授权与错误](https://developer.android.com/privacy-and-security/local-network-permission)

### 系统选择器与重新连接

- 电脑须通过 DNS-SD 发布匹配的服务，且 mDNS 组播可达。系统选择器不能直接导入任意地址。选择器标志从 API 37 或 T 扩展版本 22 提供，旧系统按扩展版本检查可用性。[服务发现指南](https://developer.android.com/develop/connectivity/wifi/use-nsd) · [DiscoveryRequest](https://developer.android.com/reference/android/net/nsd/DiscoveryRequest#FLAG_SHOW_PICKER)
- `FLAG_SHOW_PICKER` 让用户选择一个服务。取消即停止发现。没有局域网权限时，省略选择器标志会打开选择器，显式禁止选择器且要求全量发现会返回 `FAILURE_PERMISSION_DENIED`。[发现标志](https://developer.android.com/reference/android/net/nsd/DiscoveryRequest#FLAG_NO_PICKER)
- 选中后，无需申请整个局域网的权限即可在返回的网络上连接该服务解析出的地址。授权可跨重启，也可能被撤销。重连时可用 `FLAG_USER_APPROVED_ONLY` 重新发现获准服务，换网或地址变化后要重新获取带授权的地址，不能只保存旧 IP。[服务授权与重连](https://developer.android.com/reference/android/net/nsd/NsdManager)
- Wi-Fi 上接收 mDNS 时，T 扩展版本低于 7 的设备需声明普通权限 `CHANGE_WIFI_MULTICAST_STATE` 并持有 `MulticastLock`。从版本 7 起，系统为前台应用管理组播接收。[组播锁](https://developer.android.com/reference/android/net/nsd/NsdManager) · [组播权限](https://developer.android.com/reference/android/Manifest.permission#CHANGE_WIFI_MULTICAST_STATE)

## 电脑设置里给出的地址能否直接用

- **HTTP** 从 Android 9 起，遵守平台策略的网络栈对目标 SDK ≥ 28 默认禁止明文，≤ 27 默认允许。Android 17 对本机回环地址的默认例外不覆盖另一台电脑。已知域名可在网络安全配置中单独放行，任意手填地址难以预先列举。全局放开会扩大明文范围，传输内容可被读取、篡改。[明文策略与回环例外](https://developer.android.com/privacy-and-security/security-config) · [执行范围与风险](https://developer.android.com/guide/topics/manifest/application-element#usesCleartextTraffic)
- **明文配置** 从 Android 7 起，有网络安全配置时它优先于清单的 `usesCleartextTraffic`。原始套接字未必执行明文策略。官方预告目标 SDK ≥ 38 将忽略该清单属性，此项不作为 API 37 的现行行为。[清单属性](https://developer.android.com/guide/topics/manifest/application-element#usesCleartextTraffic)
- **HTTPS** 要同时校验证书链和地址身份。Android 7 起，目标 SDK ≥ 24 默认只信任系统 CA，≤ 23 还默认信任用户添加的 CA。私有 CA 或自签证书不受信任时，应用需显式配置信任锚，不能跳过校验。若设置给的是 IP，证书的主题备用名称须包含匹配的 IP，仅有域名证书不足。[默认证书信任](https://developer.android.com/privacy-and-security/security-config) · [Android TLS 校验](https://developer.android.com/privacy-and-security/security-ssl) · [RFC 9525 §6.4](https://www.rfc-editor.org/rfc/rfc9525.html#section-6.4)
- **证书透明度**检查在 Android 16 默认关闭，可选择开启。Android 17 默认开启。使用应用自带或用户证书作为信任锚时，默认不做这项检查，仍须校验证书与地址。[证书透明度配置](https://developer.android.com/privacy-and-security/security-config)

## 自行通过 VPN 回家

局域网权限覆盖 Wi-Fi、以太网等可广播接口，排除 VPN 和蜂窝接口。连接 VPN 后，应用是否走隧道、家庭网段是否被路由、使用哪台 DNS 服务器均取决于 VPN 配置。实际走本地 Wi-Fi 的连接仍按局域网规则处理。[权限定义](https://developer.android.com/reference/android/Manifest.permission#ACCESS_LOCAL_NETWORK) · [VPN 的应用、路由和 DNS 配置](https://developer.android.com/reference/android/net/VpnService.Builder)

Android 系统的 `.local` 解析排除 VPN 和移动数据。加上服务发现依赖组播，无法承诺跨 VPN 自动发现电脑。即使手填可路由的 IP 或可解析的域名，也需分别验证可达性、明文策略和证书身份。[Android DNS 解析器](https://source.android.com/docs/core/ota/modular-system/dns-resolver) · [网络安全配置](https://developer.android.com/privacy-and-security/security-config)

## 仍需实机验证

- 在手机和电视上记录系统与扩展版本，分别试手填、选择、取消、拒绝、撤销和换网重连。电视另测有线网络和遥控器能否完成输入、选中及返回。Android TV 的系统版本与功能覆盖需按设备确认。[Android TV 版本说明](https://developer.android.com/tv/release/16) · [遥控器导航](https://developer.android.com/training/tv/get-started/navigation)
- 比较同网直连、组播不可达和 VPN 分流三种环境，分别记录发现、解析、连接及 TLS 校验结果。待讨论的是首次连接入口、电脑是否发布服务，以及如何让用户提供的地址与证书身份一致。
