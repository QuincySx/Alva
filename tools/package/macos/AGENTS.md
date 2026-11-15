# macOS packaging
> 显式调用的 Alva.app 打包脚本：编译、组装、签名、产出 zip/dmg。

## 地位
维护者发布工具，不进入生产包、不被测试或 CI 隐式运行；不启动 GUI。
## 逻辑
build.sh 以 CGO_ENABLED=0 构建 -tags desktop 的 cmd/alva-hub-desktop，组装 build/macos/Alva.app（Info.plist、Alva.icns、Resources/alva-launch.json），ad-hoc 签名后用 ditto 出 zip、hdiutil 出 dmg。ALVA_SIGN_IDENTITY 切换 Developer ID（hardened runtime），ALVA_NOTARY_PROFILE 再追加 notarytool 公证与 stapler。默认不写 launch profile，App 运行时使用当前用户的 ~/Library/Application Support/Alva；只有显式 ALVA_DATA_DIR 才在签名前写入只含 --data-dir 的 profile（之后改动会使签名失效），不含 --demo 与秘密。
## 约束
ALVA_DATA_DIR 必须绝对路径（launch_profile 拒绝相对路径且不展开 ~ 或 $HOME）；默认取构建机 HOME，仅适合本机，分发需 launch_profile 支持 home 相对目录。输出仅在被忽略的 /build/。公证需 Apple Developer 账号，脚本默认不执行。图标源图为仓库内 icon-1024.png，由 make_icon_source.py（仅标准库）生成，用 sips/iconutil 派生 icns。
## 业务域清单
| 路径 | 职责 |
|---|---|
| build.sh | 构建、组装、签名、可选公证、zip/dmg |
| make_icon_source.py | 确定性生成占位图标源图 |
| icon-1024.png | 图标源图（1024 透明底圆角方块 + A） |
