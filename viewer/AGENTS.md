# Viewer 试用包

在维护者 Mac 上构建前先按[本机环境核对](../docs/development.md#本机环境核对)检查 Homebrew 工具、Android SDK 和缓存。命令不在 PATH 时先查安装位置，复用已有组件。编译工具和依赖缓存放在持久目录，测试数据仍用隔离的临时目录。

交付给用户试用的 APK 一律沿用正式发布密钥。在项目根目录运行 `node viewer-trial.mjs`，核对本机试用清单和 APK 后优先通过 UCM 的「提供本机试用版」分发，保留 `build/viewer-trial/` 下的 APK 用于手动安装。开发打包和交付只用正式签名的试用包，不生成调试签名 APK。配置完成后，`npm run package` 自动复用或生成对应源码的试用包。发布与导出的 APK 文件名使用 Viewer 实际版本号，保留旧桌面更新需要的同内容固定文件名。缺少发布密钥或授权时说明阻塞，不另建密钥或交付调试包。详见[构建与签名](../docs/development.md#viewer-构建与签名)。
