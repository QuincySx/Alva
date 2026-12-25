# libghostty-vt

Alva 使用 [Ghostty 上游发行的 Wasm 模块](https://lib.ghostty.org/vt/installing.html) 解码终端字节流。界面由 MyGo 和 Hub TUI 各自绘制。默认构建不需要额外安装终端应用、Zig 或动态库。`-tags novt` 去掉模块并使用原有纯文本观察。

每个观察者单独实例化一个无宿主导入的 wasm32 模块，线性内存上限为 64 MiB。关闭观察时释放实例。只有编译结果在进程内共享。观察者不向程序回复终端查询，也不将远端转义序列写进本地终端。键盘输入由已获授权的工作台单独发送。

## 发行资产与校验

[官方 1.1.0 目录](https://release.files.ghostty.org/libghostty-vt/1.1.0/) 中的两个文件与签名清单对应。

| 文件 | SHA-256 |
|---|---|
| `ghostty-vt-1.1.0-small.wasm` | `88a0576be140e0e2202b8308973f72dc4a218a0802f3223593fadcb816a2101b` |
| `libghostty-vt-1.1.0.tar.gz` | `e6bc7f1299b57c74c61fbf8d8a05cc102974d0a848731dae568bb7a362eee570` |

在空目录下载并核对文件后，将 Wasm 原样改名为 `ghostty-vt.wasm`，将源码包根目录的 `LICENSE` 原样保存为 `LICENSE.ghostty`。

```sh
set -eu
base=https://release.files.ghostty.org/libghostty-vt/1.1.0
for file in SHA256SUMS SHA256SUMS.minisig ghostty-vt-1.1.0-small.wasm libghostty-vt-1.1.0.tar.gz
do
  curl -fLSsO "$base/$file"
done
minisign -V -P RWQlAjJC23149WL2sEpT/l0QKy7hMIFhYdQOFy0Z7z7PbneUgvlsnYcV -m SHA256SUMS
for file in ghostty-vt-1.1.0-small.wasm libghostty-vt-1.1.0.tar.gz
do
  grep -F "  $file" SHA256SUMS | shasum -a 256 -c -
done
```

升级时核对模块导出的 `ghostty_type_json()` 和同版本的 `include/ghostty/vt/{terminal,render,screen,modes}.h`。适配器直接读取 wasm32 小端布局的单元、颜色、样式、光标和模式。同步更新固定摘要、ABI 测试、NOTICE 与许可，再验证两个入口的真实终端。
