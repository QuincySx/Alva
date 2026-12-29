"use strict";

(() => {
  const $ = id => document.getElementById(id);
  const terminal = $("terminal"), grid = $("screen"), cursor = $("cursor");
  const grant = $("grant"), details = $("details");
  const {valid, remote, direct} = RelayWire;
  const directRoutes = Array.isArray(RelayWire.directRoutes)
    ? RelayWire.directRoutes
    : (direct ? [{url: direct, tier: 1, label: "局域网直连", isDirect: true}] : []);
  const hasDirect = directRoutes.length > 0;
  let minRouteTier = 0, resumeOnline = false, pendingRouteUpgrade = false, triggerRouteUpgrade = () => {};
  const storage = remote ? "alva.relay.v1" + (directRoutes.map(r => r.addr || r.url).join(",") || "") : "alva.relay";
  let token = "", paused = false;
  try {
    const saved = sessionStorage.getItem(storage);
    token = valid(saved) ? saved : "";
    paused = sessionStorage.getItem(storage + ".paused") === "true";
  } catch { /* Storage disabled: keep the pairing in memory. */ }

  function remember(code, pause = false) {
    if (code !== token) {
      client = null;
      writer = "";
      pendingSeq = 0;
      try {
        sessionStorage.removeItem(storage+".tab");
        sessionStorage.removeItem(storage+".client");
        sessionStorage.removeItem(storage+".pending");
      } catch {}
    }
    token = valid(code) ? code : "";
    paused = pause;
    try {
      if (token) sessionStorage.setItem(storage, token);
      else sessionStorage.removeItem(storage);
      sessionStorage.setItem(storage + ".paused", String(paused));
    } catch { /* Memory only. */ }
  }

  // Only the identity and outstanding sequence survive a reload. A cursor
  // is meaningful only while its matching transcript is still in memory.
  let client = null, pendingSeq = 0, historyCursor = null, page = [], attached = false;
  let writer = "";
  function selectWriter(scope) {
    const key = scope ? storage+".writer."+scope : storage;
    if (writer === key) return;
    writer = key;
    client = null;
    pendingSeq = 0;
    try {
      const id = sessionStorage.getItem(writer+".client");
      if (id && /^[0-9a-f]{32}$/.test(id)) {
        client = Uint8Array.from(id.match(/../g), x => parseInt(x,16));
        pendingSeq = Number(sessionStorage.getItem(writer+".pending")) || 0;
      }
    } catch {}
  }
  function pending(seq) {
    pendingSeq = seq;
    try { sessionStorage.setItem(writer+".pending",String(seq)); } catch {}
  }
  function attach() {
    if (!client) {
      client = crypto.getRandomValues(new Uint8Array(16));
      try { sessionStorage.setItem(writer+".client",Array.from(client,x=>x.toString(16).padStart(2,"0")).join("")); } catch {}
    }
    send({type:"attach",client,after:historyCursor,hidden:document.hidden});
  }
  document.addEventListener("visibilitychange", () => {
    if (host?.channels) return send({type:"visibility",hidden:document.hidden});
    if (host?.backend !== "gui") return;
    state = null;
    controls.replaceChildren();
    $("send").disabled = true;
    send({type:"visibility",hidden:document.hidden});
  });
  const transcript = $("conversation"), prompt = $("prompt"), controls = $("pending");
  let actionSeq = 0, awaiting = null, state = null, receiptTimer;
  let unconfirmed = null;
  function clearAwaiting() {
    clearTimeout(receiptTimer);
    awaiting = null;
    if (pendingRouteUpgrade) triggerRouteUpgrade();
  }
  const records = new Map();
  const bodyEncoder = new TextEncoder();
  // Keep original text separate from the preview for final CRC and
  // truncated-body matching. Rows are bounded by the transcript window.
  const streamNodes = new WeakMap();
  // Compare only already-rendered long messages. An equal byte count and
  // matching prefix alone cannot establish that the final tail is unchanged.
  function matchesFinal(text,item) {
    const bytes = bodyEncoder.encode(text);
    if (bytes.length !== item.total) return false;
    let crc = -1;
    for (const b of bytes) {
      crc ^= b;
      for (let n = 0; n < 8; n++) crc = (crc >>> 1) ^ ((crc & 1) ? 0xedb88320 : 0);
    }
    return (~crc >>> 0) === item.crc;
  }
  let bodyRequest = null;
  function enableBody(row,seq,offset) {
    const button = document.createElement("button");
    button.textContent = "继续读取";
    button.onclick = () => {
      if (bodyRequest || !attached || document.hidden) return;
      button.disabled = true;
      bodyRequest = {row,seq,offset,button};
      send({type:"read_body",seq,offset});
    };
    row.append(button);
  }
  function receiveBody(msg) {
    const req = bodyRequest;
    if (!req || req.seq !== msg.seq || req.offset !== msg.offset) throw new Error();
    bodyRequest = null;
    req.button.remove();
    if (!req.row.isConnected) return;
    if (!msg.body) { req.row.append("…"); return error("这段正文已不可用"); }
    req.row.append(msg.body);
    if (msg.more) enableBody(req.row,msg.seq,msg.offset + bodyEncoder.encode(msg.body).length);
  }
  function clearConversation(keep = false) {
    clearAwaiting();
    attached = false;
    if (bodyRequest) bodyRequest.button.disabled = false;
    bodyRequest = null;
    page = [];
    controls.replaceChildren();
    $("send").disabled = true;
    state = null;
    if (keep) return;
    historyCursor = null;
    actionSeq = 0;
    unconfirmed = null;
    retireSheet();
    records.clear();
    prompt.value = "";
    resizePrompt();
    transcript.replaceChildren();
    controls.replaceChildren();
  }
  // Only committed assistant text may offer a draft. Never parse user input,
  // tool output, deltas, HTML or partial/paged bodies as interactive content.
  let activeSheet;
  function retireSheet() {
    activeSheet?.remove();
    activeSheet = null;
  }
  function renderSheet(row, text, partial = false) {
    const src = text.trim(), start = src.lastIndexOf("```alva-ui\n");
    if (start < 0 || (start && src[start-1] !== "\n") || !src.endsWith("\n```")) return;
    const body = src.slice(start+"```alva-ui\n".length,-4);
    if (bodyEncoder.encode(body).length > 2048) return;
    const lines = body.trim().split(/\r?\n/).map(l=>l.split("|"));
    if (lines.length > 14 || lines.some(line=>line.some(v=>
      !v || v.trim()!==v || /[\p{Cc}\p{Cf}\u2028\u2029]/u.test(v) || bodyEncoder.encode(v).length>64))) return;
    const header = lines.shift();
    if (header.length!==3 || header[0]!=="v1" || !/^[a-z0-9_-]{1,32}$/.test(header[1])) return;
    const facts = new Map(), asks = new Set();
    let options;
    for (const [kind,...args] of lines) {
      if (kind==="fact" && args.length===2 && facts.size<8 && !facts.has(args[0])) facts.set(...args);
      else if (kind==="ask" && args.length===1 && asks.size<4 && !asks.has(args[0])) asks.add(args[0]);
      else if (kind==="choose" && !options && args.length>=3 && args.length<=7 &&
               new Set(args.slice(1)).size===args.length-1) options=args;
      else return;
    }
    if (!partial && !asks.size) return;
    row.textContent=src.slice(0,start).trimEnd();
    function add(parent,tag,label) {
      const el=document.createElement(tag);
      el.textContent=label;
      parent.append(el);
      return el;
    }
    const sheet=add(row,"section","");
    sheet.className="action-sheet";
    add(sheet,"strong",header[2]);
    for (const [label,value] of facts) add(sheet,"div",label+"　"+value);
    if (partial) { sheet.setAttribute("aria-busy","true"); return true; }
    if (!host.write) return;
    const actions=activeSheet=add(sheet,"div","");
    let select;
    if (options) {
      const label=add(actions,"label",options[0]+" ");
      select=add(label,"select","");
      add(select,"option","请选择").value="";
      for (const o of options.slice(1)) add(select,"option",o);
    }
    for (const ask of asks) {
      const b=add(actions,"button",ask);
      b.title="填入输入框";
      b.onclick=()=>{
        if (actions!==activeSheet || !actions.isConnected || !state || !host?.write || awaiting) return;
        if (select && !select.value) return select.focus();
        const next=(prompt.value ? prompt.value+"\n" : "")+ask+(select ? " · "+options[0]+"："+select.value : "");
        if (bodyEncoder.encode(next).length>16384) return error("草稿过长，请先缩短内容");
        prompt.value=next;
        resizePrompt();
        prompt.focus();
      };
    }
  }
  function streamFact(row, item) {
    let node = streamNodes.get(row);
    if (!node) {
      node = document.createTextNode("");
      streamNodes.set(row,node);
      row.append(node);
    }
    if (node.length >= 65536) {
      if (!row.dataset.clipped) { row.append("…"); row.dataset.clipped = "1"; }
      return;
    }
    node.appendData(item.text);
    // Preview complete, bounded lines only. Ordinary text stays append-only.
    if (node.length <= 4096 && !item.truncated) {
      if (!item.text.includes("\n")) return;
      const raw = node.data, fence = raw.lastIndexOf("```alva-ui\n");
      if (fence < 0) return;
      const end = raw.lastIndexOf("\n");
      const complete=raw.slice(0,end).trimEnd();
      if (end > fence+"```alva-ui\n".length && renderSheet(row,complete.endsWith("\n```") ? complete : complete+"\n```",true)) return;
    }
    if (row.firstChild !== node) row.replaceChildren(node);
  }
  function renderFacts(items) {
    const follow = transcript.scrollHeight - transcript.scrollTop - transcript.clientHeight < 60;
    for (const item of items) {
      const k = item.kind;
      if (k === "session_started") continue;
      if (k === "input" || k === "message" || k === "message_delta" || (k==="completed" && ["failed","cancelled","interrupted"].includes(item.outcome))) retireSheet();
      const tool = k === "tool_start" || k === "tool_end";
      const reply = k === "message" || k === "message_delta";
      const key = tool || reply ? [item.turn,item.attempt,tool ? "tool" : "reply",item.item].join("/") : "event/"+item.seq;
      let row = records.get(key);
      if (k === "completed" && !["failed","cancelled","interrupted"].includes(item.outcome)) continue;
      if (!row) {
        row = document.createElement("div");
        records.set(key,row);
        transcript.append(row);
      }
      if (k === "message" && streamNodes.has(row)) {
        const node=streamNodes.get(row);
        if (row.firstChild !== node) row.replaceChildren(node);
        streamNodes.delete(row);
      }
      row.dataset.kind = k;
      if (tool) {
        const failed = item.failed || (item.exit !== undefined && item.exit !== 0n);
        const symbol = k === "tool_start" ? "› " : failed ? "✗ " : "✓ ";
        if (item.name) row.dataset.name = item.name;
        row.textContent = symbol + (row.dataset.name || item.tool || "工具");
        if (item.exit !== undefined) row.append(" · 退出码 " + item.exit);
        if (item.added !== undefined) row.append(" · +" + item.added + " −" + item.removed);
      } else if (k === "completed") {
        row.textContent = {failed:"任务失败",cancelled:"任务已停止",interrupted:"任务中断"}[item.outcome];
      } else if (k === "message_delta") {
        streamFact(row,item);
      } else if (item.total) {
        const prefix = item.text.slice(0,-1);
        // A complete in-memory stream may already be longer than the preview.
        const current = row.textContent;
        if (!current.startsWith(prefix) || row.dataset.clipped || !matchesFinal(current,item)) {
          row.textContent = prefix;
          enableBody(row,item.seq,bodyEncoder.encode(prefix).length);
        }
      } else if (!(k === "message" && item.truncated && row.textContent.startsWith(item.text))) {
        row.textContent = item.text;
      }
      if (k === "message" && item.text && !item.total && !item.truncated) renderSheet(row,item.text);
      if (k === "message" || k === "tool_end" || !(reply || tool)) records.delete(key);
      while (transcript.childElementCount > 256) {
        const first = transcript.firstChild;
        for (const [id,node] of records) if (node === first) records.delete(id);
        first.remove();
      }
    }
    if (follow) transcript.scrollTop = transcript.scrollHeight;
  }
  const mobileOutbox = typeof AlvaMobileOutbox !== "undefined" ? AlvaMobileOutbox.createOutbox(window.sessionStorage) : null;
  const actionGuard = typeof AlvaMobileOutbox !== "undefined" ? AlvaMobileOutbox.createPendingActionGuard({
    onState(ev) {
      if (ev.state === "slow" || ev.state === "timeout") {
        error(ev.hint || "");
      }
    }
  }) : null;
  let desktopControlOn = false;

  function renderOutboxStatus() {
    const el = $("outbox-status");
    if (!el || !mobileOutbox) return;
    const queued = mobileOutbox.list();
    if (!queued.length) {
      el.hidden = true;
      el.textContent = "";
      return;
    }
    el.hidden = false;
    el.textContent = `离线队列 ${queued.length} 条 · 重连后自动发送`;
  }

  async function flushMobileOutbox() {
    if (!mobileOutbox || !host?.write || !attached || awaiting || !state || state.running || state.kind) return;
    const queued = mobileOutbox.list();
    if (!queued.length) return;
    await mobileOutbox.flush(async item => {
      if (!host?.write || awaiting || !state || state.running) return false;
      submitAction("submit", { text: item.text, clientId: item.clientId });
      return true;
    });
    renderOutboxStatus();
  }

  const desktopPane = $("desktop-pane");
  const desktopImg = $("desktop-img");
  const desktopMeta = $("desktop-meta");
  const desktopLocked = $("desktop-locked");
  const desktopEmpty = $("desktop-empty");
  const desktopCtrlBtn = $("desktop-control");
  const desktopBtn = $("desktop-btn");
  if (desktopBtn && desktopPane) {
    desktopBtn.onclick = () => {
      desktopControlOn = false;
      if (desktopCtrlBtn) {
        desktopCtrlBtn.textContent = "开启触控";
        desktopCtrlBtn.setAttribute("aria-pressed", "false");
      }
      if (desktopImg) desktopImg.classList.remove("control-on");
      desktopPane.showModal();
      send({ type: "desktop_subscribe", mode: "view_only" });
    };
    $("desktop-close").onclick = () => {
      desktopPane.close();
      send({ type: "desktop_unsubscribe" });
    };
    if (desktopCtrlBtn) {
      desktopCtrlBtn.onclick = () => {
        if (!host?.write) {
          error("当前会话为只读，无法开启远程桌面触控");
          return;
        }
        desktopControlOn = !desktopControlOn;
        desktopCtrlBtn.textContent = desktopControlOn ? "切换只读" : "开启触控";
        desktopCtrlBtn.setAttribute("aria-pressed", String(desktopControlOn));
        if (desktopImg) desktopImg.classList.toggle("control-on", desktopControlOn);
        send({ type: "desktop_mode", mode: desktopControlOn ? "control" : "view_only" });
      };
    }
    if (desktopImg) {
      desktopImg.addEventListener("click", ev => {
        if (!desktopControlOn || !host?.write || typeof AlvaMobileOutbox === "undefined") return;
        const { normX, normY } = AlvaMobileOutbox.normalizeTouchCoords(ev.clientX, ev.clientY, desktopImg.getBoundingClientRect());
        send({ type: "desktop_input", kind: "click", normX, normY });
      });
    }
  }

  function submitAction(type, data) {
    if (type === "submit" && mobileOutbox && (!socket || !host?.write || !attached)) {
      const text = String(data?.text || "").trim();
      if (!text) return;
      mobileOutbox.enqueue({
        clientId: "mob-" + Date.now() + "-" + Math.random().toString(36).slice(2, 8),
        sessionId: host?.scope || "",
        text,
      });
      prompt.value = "";
      resizePrompt();
      renderOutboxStatus();
      return;
    }
    if (!host?.write || awaiting || !state || (!tabs.hidden && tabs.disabled)) return;
    const fields = type==="submit" ? [data.text] : (data.answers || []).map(a=>a.text);
    if (fields.some(s=>bodyEncoder.encode(s).length>16384)) {
      error("每项输入最多 16 KiB，请缩短后再发送");
      return;
    }
    const action = {seq: actionSeq+1, type, ...data};
    if (!send(action)) return;
    error("");
    awaiting = unconfirmed = action;
    if (actionGuard) actionGuard.begin(String(action.seq));
    receiptTimer = setTimeout(() => {
      if (awaiting === action) retryConnection("操作回执超时");
    }, 15000);
    updateConnectionStatus();
    actionSeq = action.seq;
    pending(actionSeq);
    $("send").disabled = true;
    for (const button of controls.querySelectorAll("button")) button.disabled = true;
  }
  function resizePrompt() {
    if (!prompt.value) {
      prompt.style.height = "";
      return;
    }
    prompt.style.height = "auto";
    prompt.style.height = Math.min(prompt.scrollHeight, 140) + "px";
  }
  function renderState(msg) {
    state = msg;
    controls.replaceChildren();
    $("access").textContent = (host.write ? "可操作" : "只读") + (msg.running ? " · 运行中" : "");
    $("send").disabled = !!awaiting || msg.running || !!msg.kind;
    let actionRow = null;
    function ensureActions() {
      if (!actionRow) {
        actionRow = document.createElement("div");
        actionRow.className = "pending-actions";
      }
      return actionRow;
    }
    function button(label, cls, run) {
      const b = document.createElement("button");
      b.textContent = label;
      if (cls) b.className = cls;
      b.disabled = !!awaiting;
      b.onclick = run;
      ensureActions().append(b);
    }
    if (msg.kind) {
      const title = document.createElement("div");
      title.className = "pending-title";
      title.textContent = msg.name || (msg.kind === "question" ? "等待回答" : "等待审批");
      controls.append(title);
      if (msg.detail) {
        const detail = document.createElement("div");
        detail.className = "pending-detail";
        detail.textContent = msg.detail;
        controls.append(detail);
      }
      const handle = msg.handle;
      if (!handle) controls.append("请在主机处理");
      else if (msg.kind === "permission") {
        button("允许一次", "primary", () => submitAction("allow", {handle}));
        button("拒绝", "secondary", () => submitAction("deny", {handle}));
      } else {
        const fields = msg.questions.map((q,i) => {
          const group = document.createElement("fieldset");
          group.append(q.text);
          const options = (q.options || []).map(label => {
            const choice = document.createElement("label"), input = document.createElement("input");
            input.type = q.multiple ? "checkbox" : "radio";
            input.name = "q" + i;
            choice.append(input,label);
            group.append(choice);
            return input;
          });
          const other = document.createElement("input");
          if (q.other) group.append(other);
          controls.append(group);
          return () => ({text:other.value,options:options.flatMap((x,j) => x.checked ? [j] : [])});
        });
        button("回答", "primary", () => submitAction("answer", {handle,answers:fields.map(f => f())}));
      }
    }
    if (msg.stop) button("停止任务", "danger", () => submitAction("stop", {handle:msg.stop}));
    if (actionRow) controls.append(actionRow);
    controls.hidden = !controls.childNodes.length;
  }
  prompt.addEventListener("input", resizePrompt);
  prompt.addEventListener("keydown", event => {
    if (event.key !== "Enter" || event.isComposing) return;
    const coarse = window.matchMedia?.("(pointer: coarse)").matches;
    if ((event.metaKey || event.ctrlKey) || (!coarse && !event.shiftKey)) {
      event.preventDefault();
      if (prompt.value.trim() && !$("send").disabled) submitAction("submit",{text:prompt.value});
    }
  });
  $("compose").onsubmit = event => {
    event.preventDefault();
    if (prompt.value.trim() && !$("send").disabled) submitAction("submit",{text:prompt.value});
  };

  const clock = new Intl.DateTimeFormat("zh-CN", {timeStyle: "medium", hour12: false});
  function record(message) {
    const item = document.createElement("li"), time = document.createElement("time");
    time.textContent = clock.format(new Date());
    item.append(time, message);
    const list = $("history");
    list.prepend(item);
    if (list.children.length > 4) list.lastChild.remove();
  }
  function error(message) {
    $("error").textContent = message;
    $("error").hidden = !message;
  }

  let sequence = 0, painted = 0;
  let socket = null, host = null, screen = null, frames = 0, application = false;
  let mode = "read", composing = false, draw = 0, deadline = 0;
  const backendName = {gui:"Agent",hc: "herdr-core", herdr: "herdr", demo: "演示程序"};
  const labels = {read: "只读", request: "请求中", write: "可输入", release: "收回中"};

  // Some mobile browsers shrink only the visual viewport for the keyboard.
  function resize() {
    const viewport = window.visualViewport;
    const editing = mode === "request" || mode === "write" || host?.backend === "gui";
    document.body.style.height = editing && viewport && viewport.scale === 1 ? viewport.height + "px" : "";
    if (editing && (viewport?.height || innerHeight) < 650) details.open = false;
  }
  window.visualViewport?.addEventListener("resize", resize);

  function updateConnectionStatus() {
    const connected = !!host;
    const status = connected ? "已连接" : socket ? "连接中" : token ? "已断开" : "待配对";
    $("status").textContent = status;
    const next = waitingTab();
    const attention = $("attention");
    attention.hidden = !connected || next < 0;
    attention.disabled = !!awaiting || tabs.disabled;
    if (!attention.hidden) {
      attention.textContent = slots[next].title + " · 待确认";
      attention.title = "切换到" + slots[next].title;
    }
    $("status").classList.toggle("online", connected);
  }
  function update() {
    const connected = !!host, writing = mode === "write";
    updateConnectionStatus();
    $("disconnect").hidden = !socket;
    $("welcome").hidden = connected;
    $("terminal-view").hidden = !connected;
    const gui = host?.backend === "gui";
    terminal.hidden = gui;
    transcript.hidden = !gui;
    $("compose").hidden = !gui || !host.write;
    if (!gui) controls.hidden = true;
    $("welcome-title").textContent = socket ? "正在连接工作台…" : token ? "连接已断开" : "连接工作台";
    $("pair").hidden = !!socket || !!token;
    $("reconnect").hidden = !!socket || !token;
    $("forget").hidden = !token;
    $("paired").textContent = connected ? (remote ? "已加密" : "已配对") : token ? "已保存配对码" : "未配对";
    $("device").textContent = host?.device || "—";
    $("target").textContent = host?.target || "—";
    $("backend").textContent = backendName[host?.backend] || "终端";
    $("title").textContent = host?.title || host?.target || "";
    $("subtitle").textContent = connected ? [host.device, backendName[host.backend], host.target].filter(Boolean).join(" · ") : "";
    $("access").textContent = labels[mode];
    $("mode").textContent = gui && host.write ? "可操作" : connected ? labels[mode] + (screen?.Renderer ? " · " + screen.Renderer : "") : $("status").textContent;
    $("arrows").hidden = !host?.manualCursor || !host?.canControl;
    $("arrows").textContent = application ? "方向键 · 应用" : "方向键 · 普通";
    $("arrows").setAttribute("aria-pressed", String(application));
    $("files").hidden = !host?.canBrowse;
    grant.hidden = !host?.canControl;
    grant.disabled = !screen || mode === "request" || mode === "release";
    grant.setAttribute("aria-pressed", String(writing));
    $("grant-label").textContent = writing ? "恢复只读" : "开启输入";
    $("grant-icon").setAttribute("href", writing ? "#eye" : "#keyboard");
    terminal.setAttribute("aria-readonly", String(!writing));
    $("keys").hidden = !writing;
    resize();
  }

  function send(message) {
    return socket?.send(message);
  }

  const pane = $("file-pane"), rows = $("file-rows");
  let locationInProject = ".", previewing = false, offset = 0, version = "";
  let request = 0, reading = false, queued = false, resumeFiles = false, retries = 0, retryTimer;
  function readFiles(refresh = false) {
    if (!pane.open || !host?.canBrowse) return;
    if (reading) {
      if (!refresh) queued = true;
      return;
    }
    reading = true;
    send({type: previewing ? "preview" : "list", path: locationInProject,
      offset, revision: refresh ? version : "", request: ++request});
  }
  function navigateFiles(path, preview = false, start = 0) {
    locationInProject = path;
    previewing = preview;
    offset = start;
    version = "";
    $("file-path").textContent = path === "." ? "项目文件" : path;
    $("file-up").disabled = path === ".";
    $("file-prev").hidden = $("file-next").hidden = true;
    rows.textContent = "加载中…";
    rows.scrollTop = 0;
    readFiles();
  }
  function showFiles(msg) {
    if (msg.request !== request) return;
    reading = false;
    if (queued) { queued = false; readFiles(); return; }
    if (!pane.open || msg.unchanged) return;
    version = msg.revision || "";
    if (msg.problem) {
      rows.textContent = msg.problem;
      return;
    }
    if (previewing) {
      const pre = document.createElement("pre");
      pre.textContent = msg.binary ? "二进制文件" : msg.text || "";
      rows.replaceChildren(pre);
    } else {
      $("file-prev").hidden = !offset;
      $("file-next").hidden = !msg.more;
      rows.replaceChildren();
      for (const item of msg.rows || []) {
        const button = document.createElement("button");
        button.dir = "auto";
        button.textContent = item.name + (item.folder ? "/" : "");
        button.classList.toggle("folder", item.folder);
        button.onclick = () => navigateFiles((locationInProject === "." ? "" : locationInProject + "/") + item.name, !item.folder);
        rows.append(button);
      }
      if (!rows.childElementCount) rows.textContent = "暂无文件";
    }
    if (msg.truncated) rows.append(previewing ? "仅显示首段" : "已达目录上限");
  }
  $("files").onclick = () => {
    pane.showModal();
    navigateFiles(".");
  };
  $("file-close").onclick = () => pane.close();
  $("file-up").onclick = () => navigateFiles(locationInProject.split("/").slice(0, -1).join("/") || ".");
  $("file-prev").onclick = () => navigateFiles(locationInProject, false, Math.max(0, offset - 100));
  $("file-next").onclick = () => navigateFiles(locationInProject, false, offset + 100);
  setInterval(() => { if (!document.hidden) readFiles(true); }, 2000);

  const tabs = $("tabs"), drafts = new Map();
  let selected = 0, slots = [], gaps = 0, stableTimer;
  // Invitation-local LRU of committed transcript rows. Never retain an
  // approval, writer grant, incomplete page, terminal screen or command.
  const snapshots = new Map();
  function stashTab() {
    drafts.set(selected,prompt.value);
    snapshots.delete(selected);
    if (!attached || historyCursor === null || host?.backend !== "gui") return;
    let size = 0;
    for (const row of transcript.children) {
      size += row.textContent.length;
      if (size > 262144) return;
    }
    if (snapshots.size === 3) snapshots.delete(snapshots.keys().next().value);
    snapshots.set(selected,{scope:host.scope,cursor:historyCursor,
      rows:Array.from(transcript.children),streams:new Map(records),top:transcript.scrollTop});
  }
  function restoreTab(scope) {
    const saved = snapshots.get(selected);
    snapshots.delete(selected);
    if (!saved || saved.scope !== scope) return;
    historyCursor = saved.cursor;
    transcript.replaceChildren(...saved.rows);
    for (const [key,row] of saved.streams) records.set(key,row);
    transcript.scrollTop = saved.top;
  }
  function waitingTab() {
    return slots.findIndex((slot,i) => i !== selected && slot.waiting);
  }
  $("attention").onclick = () => {
    const next = waitingTab();
    if (next < 0 || tabs.disabled || awaiting || !host) return;
    tabs.selectedIndex = next;
    tabs.onchange();
  };
  tabs.onchange = () => {
    if ((host && awaiting) || tabs.disabled) { tabs.selectedIndex = selected; return; }
    tabs.disabled = true;
    updateConnectionStatus();
    clearTimeout(deadline);
    deadline = setTimeout(() => retryConnection("切换标签超时"),15000);
    send({type:"selectTab", index:tabs.selectedIndex});
  };
  function disconnect(reason = "", keep = false) {
    clearTimeout(retryTimer);
    clearTimeout(stableTimer);
    retries = 0;
    clearTimeout(deadline);
    resumeOnline = false;
    const previous = socket;
    socket = null;
    previous?.close();
    if (previous) record("已断开连接");
    remember(token, true);
    tabs.hidden = true;
    tabs.replaceChildren();
    slots = [];
    if (!keep) { drafts.clear(); snapshots.clear(); selected = gaps = 0; }
    resetView(keep);
    if (reason) error(reason);
  }

  function resetView(keep) {
    resumeFiles = false;
    pane.close();
    rows.replaceChildren();
    $("file-path").textContent = "";
    request++;
    queued = reading = false;
    cancelAnimationFrame(draw);
    sequence = painted = draw = frames = 0;
    screen = host = null;
    delete terminal.dataset.transport;
    clearConversation(keep);
    application = false;
    readOnly();
    grid.replaceChildren();
    $("stats").textContent = "";
    terminal.scrollTo(0, 0);
  }

  function retryConnection(reason) {
    const reopen = pane.open || resumeFiles;
    const n = retries;
    const retry = n < 4;
    if (hasDirect) {
      // Escalate strictly one tier upward when a direct route drops
      // (LAN -> Overlay -> Public Relay), rather than looping on a dead LAN IP.
      if (socket?.localRoute) {
        const curTier = Number.isInteger(socket.routeTier) ? socket.routeTier : 1;
        minRouteTier = Math.min(3, curTier + 1);
      } else {
        minRouteTier = 0;
      }
    }
    disconnect(reason,retry || !!unconfirmed);
    resumeOnline = hasDirect;
    if (!retry) return;
    retries = n + 1;
    resumeFiles = reopen;
    retryTimer = setTimeout(() => connect(), 500 * 2 ** n);
  }

  function connect(attempt = 0) {
    if (socket || !valid(token)) return;
    clearTimeout(retryTimer);
    if (attempt === 0 && retries === 0) gaps = 0;
    error("");
    remember(token);
    let ws;
    try {
      ws = RelayWire.connect(token, receive, reason => {
        if (socket === ws) retryConnection(reason);
      }, minRouteTier);
    } catch {
      return disconnect(remote ? "无法建立安全连接，请检查 HTTPS 和浏览器支持" : "无法连接工作台", !!unconfirmed);
    }
    socket = ws;
    update();
    if (!attempt) record("正在连接 Relay");
    deadline = setTimeout(() => retryConnection("连接工作台超时"), 15000);
    // A server that drops each new connection immediately after ready
    // must still exhaust its retry budget.
    function stableSoon() {
      clearTimeout(stableTimer);
      stableTimer = setTimeout(() => { if (socket === ws) retries = 0; }, 15000);
    }
    function receive(msg) {
      if (socket !== ws) return;
      switch (msg.type) {
        case "activity":
          slots.forEach((slot,i) => {
            slot.waiting = !!(msg.waiting & (1 << i));
            const title = slot.title + (slot.waiting ? " · 待确认" : (msg.mask & (1 << i)) ? " · 运行中" : "");
            if (tabs.options[i].text !== title) tabs.options[i].text = title;
          });
          updateConnectionStatus();
          break;
        case "workspace":
          slots = msg.slots;
          tabs.replaceChildren(...msg.slots.map(slot => new Option(slot.title)));
          tabs.hidden = false;
          // Restore only a confirmed slot in this exact invitation. On a
          // page reload there are no cached rows, cursor or control lease.
          if (!attached && historyCursor === null && !snapshots.size && !drafts.size) {
            try {
              const index = Number(sessionStorage.getItem(storage+".tab"));
              if (Number.isInteger(index) && index >= 0 && index < slots.length) selected = index;
            } catch {}
          }
          tabs.selectedIndex = selected < msg.slots.length ? selected : 0;
          tabs.disabled = true;
          send({type:"selectTab",index:tabs.selectedIndex});
          break;
        case "selected":
          try { sessionStorage.setItem(storage+".tab", String(msg.index)); } catch {}
          if (selected !== msg.index) {
            stashTab();
            resetView(false);
            selected = msg.index;
            prompt.value = drafts.get(selected) || "";
            resizePrompt();
          }
          error("");
          update();
          break;
        case "tabClosed":
          clearTimeout(deadline);
          resetView(true);
          // Keep wire indices stable and allow retrying even the only tab.
          if (tabs.selectedIndex === selected) {
            tabs.selectedIndex = -1;
            tabs.disabled = false;
          }
          update();
          error("标签已关闭");
          break;
        case "denied":
          remember("");
          disconnect("配对码无效或已被撤销");
          break;
        case "busy":
          // A refresh can race the previous viewer's teardown. Retry only
          // admission, never a connection that has delivered terminal data.
          if (!host && attempt < 3) {
            clearTimeout(deadline);
            ws.close();
            deadline = setTimeout(() => {
              if (socket !== ws) return;
              socket = null;
              connect(attempt + 1);
            }, 200 * 2 ** attempt);
          } else disconnect(remote ? "工作台不在线、邀请已过期或已有设备连接" : "工作台暂不可用或已有设备连接", !!unconfirmed);
          break;
        case "connected":
          if (hasDirect) {
            const label = ws.routeLabel || (ws.localRoute ? "局域网直连" : "公网中继");
            $("route-name").textContent = label;
            record("已通过" + label + "连接");
          }
          record(ws.localRoute ? "已连接局域网" : remote ? "已连接公网中继" : "Relay 配对成功");
          break;
        case "body":
          receiveBody(msg);
          break;
        case "attached":
          if (attached || (msg.resumed && historyCursor === null)) throw new Error();
          if (!msg.resumed) {
            transcript.replaceChildren();
            retireSheet();
            records.clear();
            historyCursor = null;
          }
          attached = true;
          tabs.disabled = false;
          clearTimeout(deadline);
          stableSoon();
          actionSeq = msg.seq;
          if (pendingSeq || msg.unknown) {
            const known = !msg.unknown && pendingSeq === msg.seq;
            if (known && msg.ok && unconfirmed?.type === "submit" && prompt.value === unconfirmed.text) { prompt.value = ""; resizePrompt(); }
            error(!known ? "上次操作结果未确认，请核对会话" : msg.ok ? "" : "上次操作未生效");
            pending(0);
          }
          clearAwaiting();
          unconfirmed = null;
          updateConnectionStatus();
          break;
        case "facts":
          if (!attached || page.length + msg.items.length > 32) throw new Error();
          page.push(...msg.items);
          break;
        case "checkpoint": {
          if (!attached) throw new Error();
          let last = msg.from;
          let validPage = (historyCursor ?? 0n) === msg.from && msg.through >= last;
          for (const item of page) {
            if (item.seq <= last || item.seq > msg.through) validPage = false;
            last = item.seq;
          }
          if (!validPage) {
            // A broken base cannot be patched with more deltas. Only retry
            // a fresh attachment, never the user's last action.
            historyCursor = null;
            if (++gaps > 2) disconnect("会话进度不一致，请重新连接");
            else retryConnection("正在重新同步会话");
            return;
          }
          gaps = 0;
          if (page.length) renderFacts(page);
          page = [];
          historyCursor = msg.through;
          break;
        }
        case "state":
          if (!attached || page.length) throw new Error();
          if (!document.hidden) renderState(msg);
          flushMobileOutbox();
          break;
        case "receipt":
          if (awaiting && awaiting.seq === msg.seq) {
            if (actionGuard) actionGuard.settle(String(msg.seq), !!msg.ok);
            pending(0);
            if (msg.ok && awaiting.type === "submit" && prompt.value === awaiting.text) { prompt.value = ""; resizePrompt(); }
            error(msg.ok ? "" : "操作未生效，请核对当前会话");
            clearAwaiting();
            unconfirmed = null;
            updateConnectionStatus();
            if (state) renderState(state);
          }
          break;
        case "localError":
          error(msg.message);
          break;
        case "ready":
          if (msg.backend !== "gui") {
            clearTimeout(deadline);
            stableSoon();
          }
          tabs.disabled = msg.backend === "gui";
          host = msg;
          if(host.channels && document.hidden) send({type:"visibility",hidden:true});
          if (host.backend === "gui") {
            if (innerWidth < 700) details.open = false;
            frames = 1;
            clearConversation(true);
            update();
            restoreTab(host.scope);
            selectWriter(host.scope);
            attach();
          }
          if (resumeFiles && host.canBrowse) {
            pane.showModal();
            navigateFiles(locationInProject, previewing, offset);
          }
          resumeFiles = false;
          if (remote && host.device === "这台 Mac") host.device = "远端 Mac";
          if (remote && host.device === "这台电脑") host.device = "远端电脑";
          if (desktopBtn) desktopBtn.hidden = !host;
          record(remote ? "工作台已加密连接" : "工作台已连接");
          update();
          renderOutboxStatus();
          break;
        case "desktop_frame":
          if (desktopImg && typeof msg.jpegBase64 === "string" && msg.jpegBase64.length > 0) {
            desktopImg.src = "data:image/jpeg;base64," + msg.jpegBase64;
            desktopImg.hidden = false;
            if (desktopEmpty) desktopEmpty.hidden = true;
            if (desktopLocked) desktopLocked.hidden = true;
            if (desktopMeta) {
              desktopMeta.textContent = `${msg.width || 0}×${msg.height || 0} · ${desktopControlOn ? "可触控" : "只读"} · #${msg.seq || 0}`;
            }
          }
          break;
        case "desktop_locked":
          if (desktopLocked) {
            desktopLocked.hidden = false;
            desktopLocked.textContent = msg.reason || "主机已锁屏，等待解锁或虚拟屏恢复…";
          }
          if (desktopMeta) desktopMeta.textContent = "已锁屏";
          break;
        case "files":
          showFiles(msg);
          break;
        case "screen":
          if (!host) return;
          if (msg.base) {
            if (!screen || msg.base !== sequence || msg.seq !== sequence + 1) {
              send({type: "resync", seq: msg.seq});
              return;
            }
            const {Lines, Runs} = screen;
            for (const row of msg.rows || []) {
              if (!Number.isInteger(row.Index) || row.Index < 0 || row.Index >= Lines.length ||
                  typeof row.Line !== "string") throw new Error();
              Lines[row.Index] = row.Line;
              if (Runs) Runs[row.Index] = row.Runs;
            }
            screen = {...msg.screen, Lines, Runs};
          } else {
            if (!Array.isArray(msg.screen?.Lines)) throw new Error();
            screen = msg.screen;
          }
          if(msg.vt) {
            host.vt=true;
            terminal.dataset.transport="vt";
          }
          sequence = msg.seq || 0;
          if (++frames === 1) {
            clearTimeout(deadline);
            record("已收到终端画面");
            update();
          }
          if (!draw) draw = requestAnimationFrame(paint);
          break;
        case "control":
          if (!msg.active) {
            readOnly();
            record("已恢复只读");
          } else if (mode === "request" && terminalFocused()) {
            mode = "write";
            update();
            record("已开启输入");
          } else if (mode !== "release" && mode !== "write") {
            readOnly("release");
            send({type: "release"});
          }
          break;
        case "error":
          error(msg.message);
          record("工作台报告错误");
          break;
      }
    }
  }

  // Match the fixed-cell renderer. Respect explicit color pairs and
  // adapt a lone foreground/background to the browser's appearance.
  const dark = matchMedia("(prefers-color-scheme: dark)");
  const rgb = color => "#" + color.toString(16).padStart(6, "0");
  function ink(fg, bg) {
    const light = color => {
      const channel = n => {
        const x = (n & 255) / 255;
        return x <= .04045 ? x / 12.92 : ((x + .055) / 1.055) ** 2.4;
      };
      return .2126 * channel(color >> 16) + .7152 * channel(color >> 8) + .0722 * channel(color);
    };
    const background = light(bg);
    const end = background < .18 ? 255 : 0;
    for (let step = 0; step < 4; step++) {
      const mix = n => Math.round(((n & 255) * (4 - step) + end * step) / 4);
      const color = mix(fg >> 16) << 16 | mix(fg >> 8) << 8 | mix(fg);
      const text = light(color);
      if (Math.max(text, background) + .05 >= 4.5 * (Math.min(text, background) + .05)) return rgb(color);
    }
    return end ? "#ffffff" : "#000000";
  }

  function runSpan(run) {
    const span = document.createElement("span");
    span.textContent = run.Text;
    const s = span.style;
    s.left = run.X + "ch";
    s.width = run.Width + "ch";
    if (run.BG >= 0) s.backgroundColor = rgb(run.BG);
    if (run.FG >= 0 && run.BG >= 0) s.color = rgb(run.FG);
    else if (run.FG >= 0) s.color = ink(run.FG, dark.matches ? 0x1c1f26 : 0xffffff);
    else if (run.BG >= 0) s.color = ink(dark.matches ? 0xeaecf3 : 0x272a34, run.BG);
    if (run.Bold) s.fontWeight = "bold";
    if (run.Italic) s.fontStyle = "italic";
    if (run.Underline || run.Strike) s.textDecoration = (run.Underline ? "underline " : "") + (run.Strike ? "line-through" : "");
    return span;
  }

  // Full-screen programs can occupy just a small rectangle of a large PTY.
  // Fit a fully painted grid without scaling ordinary shell lines as we type.
  function fit(rows) {
    const width = terminal.clientWidth, height = terminal.clientHeight;
    const first = screen.Runs?.[0]?.at(-1);
    const cols = first && first.X + first.Width;
    const colors = new Map();
    let full = cols > 0 && width > 0 && height > 0;
    for (let i = 0; full && i < rows; i++) {
      let x = 0;
      for (const r of screen.Runs[i] || []) {
        if (r.X !== x || r.BG < 0) { full = false; break; }
        x += r.Width;
        colors.set(r.BG, (colors.get(r.BG) || 0) + r.Width);
      }
      if (x !== cols) full = false;
    }
    terminal.classList.toggle("fitted", full);
    const style = terminal.style;
    if (!full) {
      style.fontSize = "";
      style.removeProperty("--row");
      return;
    }
    const size = Math.max(10, Math.min(24, width / (cols * .61), Math.floor(height / rows) / 1.5));
    const line = Math.round(size * 1.5);
    const bg = [...colors].sort((a, b) => b[1] - a[1])[0][0];
    style.fontSize = size + "px";
    style.setProperty("--row", line + "px");
    style.setProperty("--terminal-bg", rgb(bg));
    style.setProperty("--left", "max(0px, calc(50% - " + cols / 2 + "ch))");
    style.setProperty("--top", Math.max(0, (height - line * rows) >> 1) + "px");
    return line;
  }

  function paint() {
    draw = 0;
    $("stats").textContent = frames.toLocaleString() + " 帧";
    let rows = screen.Lines.length;
    while (rows > 1 && (!screen.CursorVisible || screen.CursorY < rows - 1) &&
           !screen.Lines[rows - 1].trim() && !screen.Runs?.[rows - 1]?.some(r => r.BG >= 0)) rows--;
    const lineHeight = fit(rows);
    while (grid.children.length > rows) grid.lastChild.remove();
    screen.Lines.slice(0, rows).forEach((line, i) => {
      const runs = screen.Runs?.[i];
      const row = grid.children[i] || grid.appendChild(document.createElement("div"));
      const signature = runs?.length ? JSON.stringify(runs) : line;
      if (row.signature === signature) return;
      row.signature = signature;
      row.style.width = "";
      if (runs?.length) {
        const last = runs[runs.length - 1];
        row.style.width = (last.X + last.Width) + "ch";
        row.replaceChildren(...runs.map(runSpan));
      } else row.textContent = line;
    });
    const x = Math.max(0, screen.CursorX) + "ch", row = Math.max(0, screen.CursorY);
    const y = lineHeight ? row * lineHeight + "px" : row * 1.5 + "em";
    const moved = cursor.style.left !== x || cursor.style.top !== y;
    cursor.style.left = x;
    cursor.style.top = y;
    cursor.classList.toggle("visible", !!screen.CursorVisible);
    if (mode === "write" && screen.CursorVisible && moved) revealCursor();
    if (host.render === "rows-v1" && sequence > painted) {
      painted = sequence;
      send({type: "painted", seq: painted, vt:host.vt, application:screen.ApplicationCursor, bracketed:screen.BracketedPaste, gzip: typeof DecompressionStream === "function" &&
        typeof ReadableStream.prototype[Symbol.asyncIterator] === "function"});
    }
  }
  dark.addEventListener("change", () => {
    grid.replaceChildren();
    if (screen && !draw) draw = requestAnimationFrame(paint);
  });
  new ResizeObserver(() => {
    if (screen && !draw) draw = requestAnimationFrame(paint);
  }).observe(terminal);

  // The terminal itself is the editing host. Keep its native composition
  // anchored at the cursor even while remote rows are being replaced.
  const terminalFocused = () => document.activeElement === terminal && !document.hidden;
  const writable = () => mode === "write" && terminalFocused();
  function revealCursor() {
    cursor.scrollIntoView({block: "nearest", inline: "nearest"});
  }
  function anchor() {
    if (!terminalFocused() || composing || terminal.contentEditable !== "true") return;
    cursor.textContent = "\u200b";
    getSelection().collapse(cursor.firstChild, 1);
  }
  function readOnly(next = "read") {
    mode = next;
    composing = false;
    terminal.classList.remove("composing");
    terminal.contentEditable = "false";
    terminal.blur();
    cursor.textContent = "";
    update();
  }
  function release() {
    if (mode !== "write" && mode !== "request") return;
    readOnly("release");
    send({type: "release"});
  }
  grant.onmousedown = event => event.preventDefault();
  grant.onclick = () => {
    if (mode === "write") return release();
    if (mode !== "read" || !host?.canControl || !screen) return;
    mode = "request";
    error("");
    // iOS opens its keyboard only for focus in the user's gesture.
    // Do not transmit any input until the host acknowledges this grant.
    terminal.contentEditable = "true";
    terminal.focus({preventScroll: true});
    if (!terminalFocused()) return readOnly();
    anchor();
    revealCursor();
    update();
    send({type: "control"});
  };
  terminal.onblur = release;
  terminal.onclick = anchor;
  window.addEventListener("blur", release);
  document.addEventListener("visibilitychange", () => { if (document.hidden) release(); });
  window.addEventListener("pagehide", () => {
    if (!socket) return;
    disconnect();
    remember(token);
  });

  function text(value, type = "text") {
    if (writable() && value) send({type, text: value});
  }
  function key(name) {
    if (writable()) send({type: "key", key: name, application});
  }
  // Suppress the pointer's focus change; the click alone sends the key.
  $("keys").onpointerdown = event => event.preventDefault();
  $("keys").onmousedown = event => event.preventDefault();
  $("keys").onclick = event => {
    const name = event.target.dataset.key;
    if (name && !composing) key(name);
  };
  terminal.onkeydown = event => {
    if (!writable() || composing || event.isComposing || event.keyCode === 229 || event.metaKey || event.altKey) return;
    let name = event.key.replace(/^Arrow/, "");
    if (event.ctrlKey && /^[A-Za-z]$/.test(name)) {
      if (name.toLowerCase() === "v") return; // let the browser deliver paste
      name = "Ctrl+" + name.toUpperCase();
    } else if (name === "Tab" && event.shiftKey) name = "BackTab";
    else if (!/^(Enter|Escape|Backspace|Tab|Up|Down|Left|Right|Home|End|Insert|Delete|PageUp|PageDown|F[1-9]|F1[0-2])$/.test(name)) return;
    event.preventDefault();
    key(name);
  };
  terminal.onpaste = event => {
    event.preventDefault();
    text(event.clipboardData?.getData("text/plain"), "paste");
  };
  terminal.ondrop = event => event.preventDefault();
  terminal.addEventListener("compositionstart", () => {
    composing = true;
    terminal.classList.add("composing");
  });
  let committed = null;
  terminal.addEventListener("compositionend", event => {
    composing = false;
    terminal.classList.remove("composing");
    committed = event.data;
    text(committed);
    anchor();
    setTimeout(() => { committed = null; }, 0);
  });
  terminal.onbeforeinput = event => {
    if (composing || event.isComposing) return;
    event.preventDefault();
    switch (event.inputType) {
      case "insertText":
        if (event.data !== committed) text(event.data);
        break;
      case "deleteContentBackward": key("Backspace"); break;
      case "deleteContentForward": key("Delete"); break;
      case "insertParagraph":
      case "insertLineBreak": key("Enter"); break;
    }
  };
  terminal.oninput = anchor;

  $("pair").onsubmit = event => {
    event.preventDefault();
    const code = $("code").value.trim();
    $("code").value = "";
    if (!valid(code)) return error("配对码格式不正确");
    remember(code);
    connect();
  };
  $("disconnect").onclick = () => { error(""); disconnect(); };
  $("reconnect").onclick = () => connect();
  $("forget").onclick = () => {
    try {
      sessionStorage.removeItem(writer+".client");
      sessionStorage.removeItem(writer+".pending");
    } catch {}
    remember("");
    disconnect();
    error("");
    record("本标签页已忘记配对码");
  };
  $("arrows").onclick = () => {
    application = !application;
    update();
    record($("arrows").textContent);
  };
  if (remote) $("route-name").textContent = "公网中继";
  $("host").textContent = $("host").title = location.host;
  details.open = matchMedia("(min-height: 760px)").matches;
  // Public invitations share an origin. A new fragment may navigate this
  // tab without a page load. Revoke the old connection before pairing.
  function openInvitation() {
    const fragment = location.hash.slice(1);
    if (!fragment) return;
    history.replaceState(null, "", location.pathname);
    disconnect();
    $("history").replaceChildren();
    $("code").value = "";
    remember(fragment);
    if (token) connect();
    else {
      update();
      error("配对码格式不正确");
    }
  }
  if (hasDirect) {
    // Bounded LAN/Overlay upgrade probing:
    // - At most 3 probe rounds per network-change epoch with exponential
    //   cooldown (3s -> 9s -> 27s) for passive visibility checks.
    // - Real network transitions (online / connection.change) reset the epoch
    //   budget immediately so returning to office/home Wi-Fi upgrades promptly.
    // - Probe strictly from shortest tier upward (< currentTier), stopping at
    //   the first reachable better tier without joining a room or sending input.
    const MAX_UPGRADE_PROBES = 3;
    let probe = null;
    let probeCount = 0;
    let nextAllowedAt = 0;
    function probeBetterTier(resetBudget) {
      if (resetBudget) {
        probeCount = 0;
        nextAllowedAt = 0;
      }
      if (!socket) {
        if (resumeOnline) { minRouteTier = 0; connect(); }
        return;
      }
      const curTier = Number.isInteger(socket.routeTier) ? socket.routeTier : (socket.localRoute ? 1 : 3);
      const better = directRoutes.filter(r => r.tier < curTier);
      if (!host || !better.length || probe || document.hidden) return;
      if (awaiting || mode === "write") {
        pendingRouteUpgrade = true;
        return;
      }
      const now = Date.now();
      if (!resetBudget && (probeCount >= MAX_UPGRADE_PROBES || now < nextAllowedAt)) return;
      pendingRouteUpgrade = false;
      const cooldownMs = 3000 * (3 ** probeCount);
      probeCount++;
      nextAllowedAt = now + cooldownMs;

      const previous = socket;
      let idx = 0;
      function tryNext() {
        if (socket !== previous || document.hidden || awaiting || mode === "write") {
          probe = null;
          return;
        }
        if (idx >= better.length) {
          probe = null;
          return;
        }
        const target = better[idx++];
        let candidate;
        try { candidate = new WebSocket(target.url); }
        catch { return tryNext(); }
        probe = candidate;
        let settled = false;
        const timer = setTimeout(() => {
          if (settled) return;
          settled = true;
          candidate.onopen = candidate.onclose = null;
          candidate.close();
          if (probe === candidate) probe = null;
          tryNext();
        }, 1800);
        candidate.onclose = () => {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          if (probe === candidate) probe = null;
          tryNext();
        };
        candidate.onopen = () => {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          candidate.onclose = null;
          candidate.close();
          probe = null;
          if (socket !== previous || awaiting || mode === "write") {
            pendingRouteUpgrade = true;
            return;
          }
          record("探测到" + target.label + "，正在切换链路");
          disconnect("", true);
          minRouteTier = target.tier;
          connect();
        };
      }
      tryNext();
    }
    triggerRouteUpgrade = () => {
      if (pendingRouteUpgrade) probeBetterTier(false);
    };
    window.addEventListener("online", () => probeBetterTier(true));
    navigator.connection?.addEventListener("change", () => probeBetterTier(true));
    document.addEventListener("visibilitychange", () => { if (!document.hidden) probeBetterTier(false); });
  }
  window.addEventListener("hashchange", openInvitation);
  if (location.hash) openInvitation();
  else if (token && !paused) connect();
  else {
    update();
    record(token ? "连接已断开" : "等待配对");
  }
})();
