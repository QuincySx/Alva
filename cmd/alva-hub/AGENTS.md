# L7 · Hub CLI
> Independent headless command/REPL over the same bootstrap/product authority as Hub desktop/server.

## 地位
Process entrypoint, separate from direct alva CLI. No second journal, runtime, old-data import or ambient account discovery.
## 逻辑
外部引擎参数由 cmd/internal/hubcli 注册并校验，初始快照交给 bootstrap。
Explicit data-dir/provider/approved executable snapshots. Cold sessions/history/handoff do not create a session or run an engine. New prompts explicitly create or resume one durable Hub session; manual engine switching uses Store.Switch and the same retained branches/handoff. REPL commands go to stderr, stdout receives only the actual successful final answer after execution owner cleanup. Alva display previews are expanded from their exact committed qualified native record. Pi completed safe replies larger than the event budget are reconstructed from committed bounded deltas; process journal references have no Inspector/full-answer reader here, so they are not presented as readable originals.
Optional --codex-config-dir/--claude-config-dir/--pi-config-dir each require their corresponding explicit command and external host approval. They select an absolute existing complete CLI configuration; only the CLI reads it. Approved Codex app-server inherits the native environment/HOME and overrides CODEX_HOME, following Cindy; Claude and explicit Codex exec retain private HOME. Canonical directory hashes bind durable account routes, and changing a directory requires explicit route selection. This is not login-only reuse: rules/hooks and configuration files stay CLI-owned; app-server sandbox/approval policy is an explicit execution override below.
Explicit --codex-command defaults to bidirectional app-server; --codex-transport exec selects the previous one-way transport without protocol-failure fallback. App-server defaults --codex-sandbox workspace-write and --codex-approval-policy on-request; explicit read-only/untrusted/never are native CLI policy choices, not Alva Ask/Auto/Full equivalence. Workspace writes stay inside the saved canonical cwd, with network and default temporary write roots disabled. Policy flags require app-server and their explicit Codex command; invalid flags fail before storage I/O. No login, token reading or account discovery is added.
Pi defaults to --pi-transport rpc with product tool approvals; explicit exec retains read-only print, with no failure fallback. Pi transport flags require their corresponding explicit command and are validated before storage I/O.
Native permission callbacks reuse deny-by-default or explicit REPL ask confirmation against the captured opaque product handle, with no repeat response while native resolution is in flight. Native human questions currently cancel/join with a clear desktop-required error; this CLI never guesses an answer or collects secret terminal input. Alva retains its separate brokers.
## 约束
密钥来源校验与有界读取由 `cmd/internal/cliutil` 共享，REPL 独占输入。

API key only via separate explicit regular/pipe Unix fd3..10 or portable --api-key-file; the latter reads an existing current-owner private regular file without symlink/hardlink/discovery or creation. Windows rejects Unix fd input rather than treating a CRT slot as a HANDLE. Sources are mutually exclusive; secret bodies never enter argv/environment. Stdin belongs to REPL/one-call HITL. Default permission deny; ask requires REPL and actual request-ID confirmation. No auto-allow or silent external bypass. Prompt≤32KiB, command line≤64KiB, commands≤1024/1MiB, final answer≤8MiB, per-Turn timeout1s..30min and owned cancellation/Close. Input is explicitly owned; non-Windows scanner uses settled Close cancellation while Windows file/pipe polls without closing the borrowed handle mid-read; no detached reader; disk/terminal OS I/O is not claimed hard realtime. Terminal control characters are escaped. Startup/EOF/observation do not execute or replay pending turns or automation. A process exit closes its own application background resources.
程序入口负责选择实际存储组件：direct显式打开后传Config.Storage；Hub明确传LocalStores/LocalMemory/LocalBindings配方。下层消费者只看共享插口，错误不触发默认后端fallback。

## 业务域清单
| 文件 | 职责 |
|---|---|
| main.go | REPL /rename /pin /unpin /delete <session-id> go through Conversations (soft delete names the id explicitly); the session title comes from product.SessionTitle (--title or the first prompt line); explicit grammar/configuration, private application owner, cold commands, resume/engine selection and REPL; preserve owner cancellation identity when bootstrap returns its own backend error, without backend-error matching |
| turn_test.go | Actual committed Hub history and the existing finalAnswer reader reconstruct a large safe Pi reply from honest deltas without a process Inspector |
| turn.go | Actual Runtime turn admission, scoped Alva/native permission deny/ask, explicit unsupported native-question cancel/join, timeout, SQLite interrupt under the Turn deadline kept as DeadlineExceeded, bounded final-answer reconstruction and stdout errors |
| input_windows.go / input_other.go | Windows文件/pipe不readahead的真正取消分发，其他平台保留既有owned scanner，不靠借用handle Close伪造中止 |
| input.go | Owned bounded command lines and terminal-safe output using the shared OS text primitive, no unjoined reader goroutine |
| main_test.go | Real local SDK/provider resume, cold reads/REPL/switch, invalid configuration, permissions, cancellation and output ownership; owned Codex app-server argv/wire fixture and explicit exec compatibility without running installed user CLIs |

Windows *os.File输入改用lineinput的regular-file/PeekNamedPipe逐行传输，不再依靠Close中断同步Scanner。非Windows和finite owned reader保持原scanner/Close owner。行/累计预算、Turn/审批政策不合并；console在读取前明确拒绝。

REPL 增 `/fork <turn-id>`：从明确的轮分叉出新会话并打印其 id（原生分叉不可用时标明只带摘要）；排队、插话、编辑重发与重新生成需要并发输入或进程所有的执行，留在桌面与 HTTP 入口。
