# Viewer 试用包

交付给用户试用的 APK 一律沿用正式发布密钥。在项目根目录运行 `node viewer-trial.mjs`，核对本机试用清单和 APK 后优先通过 UCM 的「提供本机试用版」分发，保留 `build/viewer-trial/` 下的 APK 用于手动安装。调试签名只用于内部验证。缺少发布密钥或授权时说明阻塞，不另建密钥或交付调试包。详见[构建与签名](../docs/development.md#viewer-构建与签名)。
