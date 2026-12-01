# macOS packaging
> 构建 macOS 正式发行包，在本机安装 Alva Debug。

## 地位

供维护者打包正式版和安装本机 Debug 版。

## 逻辑

两个渠道均以 `CGO_ENABLED=0` 和 `-tags desktop` 构建同一个生产入口 `cmd/alva-hub-desktop`，组装 Info.plist、图标与许可并验证签名。

| 渠道 | 构建命令 | 应用包与标识 |
|---|---|---|
| Release（默认） | `tools/package/macos/build.sh` | `build/macos/Alva.app`、zip 和 dmg，默认 `work.alva.hub` |
| Debug | `ALVA_CHANNEL=debug tools/package/macos/build.sh` | `build/macos-debug/Alva Debug.app`，固定 `work.alva.hub.debug` |

Debug 保留 Go 符号和本地源码路径，仅产出 ad-hoc 签名的应用包。Release 可通过 `ALVA_BUNDLE_ID` 指定专用标识，`work.alva.hub.debug` 由 Debug 保留。Release 默认使用 ad-hoc 签名，`ALVA_SIGN_IDENTITY` 可切换至 Developer ID（hardened runtime），`ALVA_NOTARY_PROFILE` 启用 notarytool 公证与 stapler。

本机安装脚本默认选择 Debug，先校验签名与渠道标识，再原位替换 Debug 应用包。开发、实机验收和正式发版的操作顺序见[开发与测试手册](../../qa/AGENTS.md)。

## 约束

两个渠道无参启动时默认使用当前用户的 `~/Library/Application Support/Alva`，顺次运行可复用已保存的连接、模型及会话。直接执行开发版程序时可传 `--use-app-data`。单独调用打包脚本且显式指定绝对路径 `ALVA_DATA_DIR` 时，签名前写入仅含 `--data-dir` 的启动配置。启动配置使用字面路径，改动后须重新签名。

构建输出仅在被忽略的 `/build/` 下，各渠道独立。公证需 Apple Developer 账号，由 Release 显式启用。仓库内的图标源图 `icon-1024.png` 由只用标准库的 `make_icon_source.py` 生成，打包使用 sips 和 iconutil 派生 icns。截图与报告使用同一份构建。临时预览程序退出后清理，保留用户数据和评测原件。

## 业务域清单

| 路径 | 职责 |
|---|---|
| build.sh | 按渠道构建、组装及签名，声明局域网模型连接用途，在 `Contents/Resources/Licenses` 收录根 LICENSE/NOTICE 与 Mermaid 上游许可。Release 额外打包 zip/dmg，可选公证 |
| install.sh | 构建并验证 Debug，原位更新 `~/Applications/Alva Debug.app` |
| make_icon_source.py | 绘制 Alva 极简几何星核与分段光环标识及紫靛色 macOS 底板 |
| icon-1024.png | 带透明留白的 1024 像素应用图标，供打包脚本生成各尺寸图标 |
| LICENSE.x-image / LICENSE.go-mp3 | 随应用包附带的图片与 MP3 解码器许可 |
