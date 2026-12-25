# 自托管 Alva Relay

手机和工作台都主动连接同一个 HTTPS 域名。默认模式下工作台不需要入站端口，服务器不需要安装 herdr、hc、桌面应用或配置模型。只在你管理并信任的独立域名上部署，因为浏览器运行的查看器由该域名提供。

发布包和镜像均包含 LICENSE、NOTICE、LICENSE.ghostty、LICENSE.uniseg 和 LICENSE.yamux。分发时请保留这些文件。

## 1. 准备服务

将示例中的 `relay.example.com` 替换为实际域名。DNS 指向服务器，示例对外提供 TCP 8443。证书需覆盖这个域名，并受手机和工作台信任。服务直接处理 TLS 1.3 和 WebSocket 升级，使用 HTTP/1.1。需要外部 443 时，可以把 TCP 443 转发至服务的 8443，并把两端使用的地址改为 `https://relay.example.com`。此版本不接收由其他代理终止 TLS 后转来的 HTTP。

源码构建可在仓库根运行 `bash tools/package/relay/build.sh`。按 CPU 选择 `build/relay/` 下的 Linux amd64 或 arm64 压缩包。校对 SHA256SUMS 后解压，进入对应目录。二进制可独立运行。下面两种部署方式任选一种。

### Linux 进程或 systemd

准备专用的非特权账号 `alva-relay`。将二进制安装为 `/usr/local/bin/alva-relay`，准备仅该账号可读的证书链和私钥。首次用该账号在可写的专用目录生成一份注册文件。初始化命令拒绝覆盖已有文件。

```sh
alva-relay init --registration-file /etc/alva-relay/registration
alva-relay serve --listen :8443 --origin https://relay.example.com:8443 \
  --tls-cert /etc/alva-relay/chain.pem --tls-key /etc/alva-relay/server.pem \
  --registration-file /etc/alva-relay/registration
```

要交给 systemd 管理，先修改包内 `alva-relay.service` 的域名、端口、路径。确认已停止前台进程后，将文件安装到 `/etc/systemd/system/`，执行 `systemctl daemon-reload` 和 `systemctl enable --now alva-relay`。服务从磁盘加载证书和注册文件，续证或更换注册文件后须重启。

### Docker

在与服务器架构匹配的解压目录中构建。镜像只包含二进制和许可文件。准备一个专用目录 `/etc/alva-relay`，放入 `chain.pem` 和 `server.pem`。容器默认 UID/GID 为 65532，注册文件必须归服务账号所有。可使用 `--user UID:GID` 指定专用账号，两次运行需一致。首次初始化需要写权限，常驻服务只读挂载。

```sh
docker build -t alva-relay:local .
docker run --rm -v /etc/alva-relay:/config alva-relay:local \
  init --registration-file /config/registration
docker run -d --name alva-relay --restart unless-stopped \
  --read-only --cap-drop ALL --security-opt no-new-privileges \
  -v /etc/alva-relay:/config:ro -p 8443:8443 alva-relay:local \
  serve --listen :8443 --origin https://relay.example.com:8443 \
  --tls-cert /config/chain.pem --tls-key /config/server.pem \
  --registration-file /config/registration
```

## 2. 在工作台发起分享

升级时请同时更新服务端的 alva-relay 和工作台的 alva-hub，并重新加载查看器。当前查看器在配对阶段协商 [Data、Stream、Frame](../../../docs/design/alva/proposals/remote-viewers.md)，同一条连接分别承载操作和元数据、授权文件正文、终端画面。旧终端查看器仍可按原协议连接新主机。浏览器按刷新周期绘制并确认画面，恢复连接时重新获取完整终端网格。控制权和未发出的按键不会随连接恢复。

用可信的文件传输渠道把**注册文件**复制给要授权的工作台用户。两端各自保存一份仅当前运行账号可读的普通文件，权限设为 0600，不接受软链接或硬链接。注册文件只用于允许工作台创建分享。不要将它发给查看者，也不要把服务器 TLS 私钥复制到工作台。

先用 `alva-hub --tui` 确认现有终端 ID。在运行终端的电脑上执行以下命令，保持该进程运行。经典版可把 `hc` 和 `t1` 替换为 `herdr` 和实际面板 ID，例如 `w1:p1`。

```sh
alva-hub relay --backend hc --terminal t1 \
  --server https://relay.example.com:8443 \
  --registration-file "$HOME/alva-relay-registration" --ttl 15m
```

对可信查看器，可在 `hc` 分享命令中加 `--vt-stream` 传送原生观察流，浏览器在本地解码。观察流可能含隐藏文本和控制序列。默认仍分享网格。请同时升级工作台与中继，允许查看器从同一来源获取固定版本的 Wasm 文件。没有额外的监听端口，控制权仍需 `--allow-input`。

如果要额外分享项目文件，在工作台命令中加上 `--files-root /absolute/path/to/project`。请使用可以共享的项目真实绝对路径。在本版工作台和中继上，浏览器会显示「文件」入口，支持目录分页与文本首段预览。点开头的路径、受保护路径、跳过的目录和符号链接不可访问。分享前请检查普通文件中的敏感信息。文件授权默认关闭，开启后只读。文件窗口会定期核对版本，意外断开时在只读模式下尝试自动重连，恢复原路径。每台设备使用独立邀请。

工作台验证服务器证书后才提交注册凭据。若使用自建证书机构，可用 `--ca-file /absolute/path/ca.pem` 为本次连接单独指定信任根，手机也要独立信任该证书机构。没有跳过校验的选项。

## 3. 打开与撤销

1. 命令输出一条带 `#v1.` 的临时邀请。把完整链接通过可信渠道传给查看者，避免写入共享日志。在手机浏览器打开，展开「连接详情」核对中继域名、目标终端和状态。
2. 默认只读。仅当你允许邀请持有者操作目标程序时，才在发起分享时加 `--allow-input`。对方点击「开启输入」后可直接操作，若目标是 shell，相当于授予该账号的命令执行能力。失焦、切换邀请、断线后需要重新开启输入。
3. 工作台按 `Ctrl+C` 可撤销整条邀请，不停止目标终端。默认 15 分钟，最长 1 小时。断网后工作台在原剩余期限内尝试重新注册，浏览器用「重新连接」恢复只读，不重放按键。「忘记配对码」只影响当前浏览器标签页。更换注册文件并重启中继会断开该实例的全部会话。

### 自动切换私网与公网

先更新中继的查看器和主机。桌面端和 Hub Server 在原有 `--workspace-relay`、`--workspace-registration` 基础上追加 `--workspace-direct 192.168.1.20:0 --workspace-cert /path/to/chain.pem --workspace-key /path/to/key.pem`。端口 0 为每份邀请分配独立端口。需要固定防火墙规则时可指定空闲端口，同一端口不能同时用于多份邀请。私网证书必须包含该 IP 并受查看器信任。终端独立分享示例

```sh
alva-hub relay --backend hc --terminal t1 --server https://relay.example.com \
  --registration-file "$HOME/alva-relay-registration" --auto-route \
  --listen 192.168.1.20:8443 --tls-cert /path/to/chain.pem --tls-key /path/to/key.pem
```

首次打开仍需从可信中继加载页面。链接路径包含私网 IP 和端口，中继可见，邀请密钥只在片段中。页面优先连接私网 WSS，连接慢时在 1.2 秒后并行尝试中继，浏览器拒绝局域网访问时可走中继。直连中断后优先重试中继，在网络恢复、网络变化或返回前台时探测私网。主动回切避开终端正在输入和 GUI 操作等待确认的时段。主机先结束旧观察和输入再接管，新连接重新认证。GUI 按确认过的进度恢复，终端控制权需重新申请。

### 开发端口代理

主机和接收端各运行一个 `alva-hub`，中继只需部署 `alva-relay`。这份独立邀请允许访问一个开发服务的全部 HTTP 路径、写请求和 WebSocket。只分享可交给对方操作的开发应用。不要选择管理端口或带有本机隐式授权的服务。

```sh
# 主机上仅分享 127.0.0.1:5173，保持运行
alva-hub relay --dev-port 5173 --server https://relay.example.com \
  --registration-file "$HOME/alva-relay-registration" --ttl 15m

# 接收端从受保护的文件读取完整 #dev1. 邀请
alva-hub relay --open-dev --server https://relay.example.com < invitation.txt
```

接收端在浏览器打开命令输出的随机 `.localhost` 网址。只监听本机回环，支持相对资源、流式响应和同源 WebSocket 热更新。开发服务需使用 HTTP，热更新地址应跟随页面来源。代理不转发浏览器 Cookie、Authorization 或服务端 Set-Cookie。没有通用 TCP 转发、任意主机选择或 HTTPS 上游支持。主机退出或到期会关闭隧道。中断后在剩余有效期内重新运行接收命令，不自动重放 HTTP 请求。普通工作台邀请和开发端口邀请不能互换。

## 运行边界

每个实例最多 32 个同时在线的分享，每份分享只接入一个浏览器。配对状态只在内存保存，使用一个服务实例或保证双方连接抵达同一实例。心跳间隔 15 秒，连续 45 秒无应答会收回连接。状态页只显示当前终端，不列出其他分享。

浏览器把链接片段从地址栏移除，配对码暂存当前标签页。工作台和浏览器用独立的临时随机数、HKDF-SHA256 和分方向的 AES-256-GCM 密钥保护画面和操作。中继仍能看到房间标识、连接地址、流量大小及时间。加密不能防止被篡改的查看器网页读取邀请，部署时应单独保护服务域名和构建产物。中继没有通用端口转发、命令执行 API、Hub API 或终端历史查询接口。
