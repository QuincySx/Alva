"use strict";

// Each connection owns its keys, counters and pending work. The invitation
// fragment stays in this tab. Public relays only receive a room identifier.
const RelayWire = (() => {
  const utf8 = new TextEncoder();
  const decoder = new TextDecoder("utf-8", {fatal: true});
  const mode = document.documentElement.dataset.relay;
  const remote = mode === "public";
  const valid = code => mode === "local" ? /^[A-Za-z0-9_-]{43}$/.test(code) :
    remote && /^v1\.[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(code);

  function encode(bytes) {
    let str = "";
    for (let i = 0; i < bytes.length; i += 8192) {
      str += String.fromCharCode(...bytes.subarray(i, i + 8192));
    }
    return btoa(str);
  }
  function decode(str) {
    if (typeof str !== "string") throw new Error();
    const raw = atob(str);
    const bytes = new Uint8Array(raw.length);
    for (let n = 0; n < raw.length; n++) bytes[n] = raw.charCodeAt(n);
    return bytes;
  }
  const rawURL = bytes => encode(bytes).replaceAll("+", "-").replaceAll("/", "_").replace(/=+$/, "");
  function parse32(str) {
    if (typeof str !== "string" || str.length !== 43) throw new Error();
    const bytes = decode(str.replaceAll("-", "+").replaceAll("_", "/"));
    if (bytes.length !== 32 || rawURL(bytes) !== str) throw new Error();
    return bytes;
  }

  // Each direction starts at zero with an independent key. The counter is
  // implicit in the ordered stream; any gap ends the whole connection.
  async function cipher(master, salt, sender, operation) {
    const info = utf8.encode("alva-relay-v1/" + sender);
    const key = await crypto.subtle.deriveKey({name: "HKDF", hash: "SHA-256", salt, info},
      master, {name: "AES-GCM", length: 256}, false, [operation]);
    let seq = 0n;
    return async bytes => {
      if (seq >= 1n << 32n) throw new Error();
      const iv = new Uint8Array(12);
      new DataView(iv.buffer).setBigUint64(4, seq++);
      return new Uint8Array(await crypto.subtle[operation]({name: "AES-GCM", iv}, key, bytes));
    };
  }

  // GUI V1. All lists are bounded before traversal. No generic object payloads.
  const kinds = ["input","message","message_delta","error","tool_start","tool_end","completed","session_started","execution_activity"];
  const actions = ["submit","stop","allow","deny","answer"];
  const textDecoder = new TextDecoder("utf-8", {fatal:true, ignoreBOM:true});
  function readGUI(data) {
    if (data.length > 65536) throw new Error();
    const view = new DataView(data.buffer, data.byteOffset, data.length);
    let at = 0;
    function byte(max = 255) {
      const v = view.getUint8(at++);
      if (v > max) throw new Error();
      return v;
    }
    function id() {
      const v = view.getBigUint64(at,true);
      at += 8;
      return v;
    }
    function num() {
      let n = 0n;
      for (let i = 0; ; i++) {
        const v = byte(i === 9 ? 1 : 255);
        if (i && v === 0) throw new Error();
        n |= BigInt(v & 127) << BigInt(7*i);
        if (v < 128) return n;
      }
    }
    function attributes(item,k) {
      const m = view.getUint16(at,true);
      at += 2;
      // Each record kind has a closed set of legal attributes.
      const identity = 7, tool = identity | 128 | 256 | 512;
      const allowed = [identity|16|8192, identity|16|32|8192, identity|16|32,
        identity|16, tool, tool|8|1024|2048, identity|64|4096, identity, identity|16|256];
      if ((m & 8192) && !(m & 16)) throw new Error();
      if (!m || (m & ~allowed[k])) throw new Error();
      for (const [bit,key] of [[1,"turn"],[2,"attempt"],[4,"item"]]) {
        if (!(m & bit)) continue;
        const next = id();
        if (item[key] === next) throw new Error();
        item[key] = next;
      }
      function choice(names) {
        const n = byte(names.length);
        if (!n) throw new Error();
        return names[n-1];
      }
      if (m & 8) item.failed = true;
      if (m & 16) item.truncated = true;
      if (m & 32) item.phase = choice(["commentary","partial_answer","final_answer"]);
      if (m & 64) item.outcome = choice(["completed","failed","cancelled","interrupted","waiting"]);
      if (m & 128) item.tool = choice(["command","read","edit","search","subagent","todo","skill","other"]);
      if (m & 256) item.effect = choice(["read","write","none","execute","network","unknown"]);
      if (m & 512) { item.child = id(); if (!item.child) throw new Error(); }
      if (m & 1024) { const v = num(); item.exit = (v >> 1n) ^ -(v & 1n); }
      if (m & 2048) { item.added = num(); item.removed = num(); }
      if (m & 4096) { item.input = num(); item.output = num(); }
      if (m & 8192) {
        item.total = view.getUint32(at,true);
        at += 4;
        if (item.total <= 4096) throw new Error();
        item.crc = view.getUint32(at,true);
        at += 4;
      }
    }
    function text(limit) {
      let n = byte();
      if (n >= 128) {
        const high = byte(127);
        if (!high) throw new Error();
        n = (n & 127) + high * 128;
      }
      if (n > limit || at + n > data.length) throw new Error();
      const start = at;
      at += n;
      return textDecoder.decode(data.subarray(start,at));
    }
    if (byte() !== 1) throw new Error();
    let msg;
    const op = byte();
    switch (op) {
      case 0x1b: {
        const seq = id(), offset = view.getUint32(at,true);
        at += 4;
        const more = !!byte(1), body = text(8192);
        if (!seq || (more && !body)) throw new Error();
        msg = {type:"body",seq,offset,more,body};
        break;
      }
      case 0x1d:
      case 0x18: {
        const seq = view.getUint32(at,true);
        at += 4;
        const flags = byte(3);
        if ((!seq && (flags & 2)) || (op === 0x1d && (!seq || (flags & 2)))) throw new Error();
        msg = {type:"attached",unknown:op === 0x1d,seq,resumed:!!(flags&1),ok:!!(flags&2)};
        break;
      }
      case 0x19: {
        const from = id();
        const span = num();
        if (from + span > 0xffffffffffffffffn) throw new Error();
        msg = {type:"checkpoint",from,through:from+span};
        break;
      }
      case 0x1c:
      case 0x17: {
        const scope = op === 0x1c ? Array.from({length:16},()=>byte().toString(16).padStart(2,"0")).join("") : "";
        msg = {type:"ready",backend:"gui",device:"Alva",scope,write:!!byte(1),title:text(256),target:text(1024)};
        if (scope && (!msg.write || /^0+$/.test(scope))) throw new Error();
        break;
      }
      case 0x14:
      case 0x1a: {
        const count = byte(32);
        if (!count) throw new Error();
        let last, previous = {turn:0n,attempt:0n,item:0n};
        msg = {type:"facts",items:Array.from({length:count}, () => {
          const tag = byte(), k = tag & (op === 0x1a ? 63 : 127);
          if (k >= kinds.length || (last === undefined && !(tag & 128))) throw new Error();
          const seq = tag & 128 ? id() : last + 1n;
          if (seq > 0xffffffffffffffffn ||
              (last !== undefined && (tag & 128) && seq <= last + 1n)) throw new Error();
          last = seq;
          const item = {kind:kinds[k],seq,turn:previous.turn,attempt:previous.attempt,item:previous.item};
          if (tag & 64) attributes(item,k);
          previous = item;
          if (k === 4 || k === 5) item.name = text(192);
          else if (k !== 6 && k !== 7) item.text = text(4100);
          return item;
        })};
        break;
      }
      case 0x15: {
        const mask = byte(31), kind = (mask >> 1) & 3;
        if (kind === 3) throw new Error();
        msg = {type:"state",running:!!(mask & 1),kind:["","permission","question"][kind],
          stop:mask & 8 ? text(64) : "",handle:mask & 16 ? text(64) : ""};
        if (((mask & 8) && !msg.stop) || ((mask & 16) && !msg.handle)) throw new Error();
        if (msg.kind) { msg.name = text(160); msg.detail = text(1100); }
        if (msg.kind === "question") msg.questions = Array.from({length:byte(4)}, () => {
          const flags = byte(3);
          return {multiple:!!(flags&1),other:!!(flags&2),text:text(1100),
            options:Array.from({length:byte(16)}, () => text(270))};
        });
        break;
      }
      case 0x16: {
        const seq = view.getUint32(at,true);
        at += 4;
        if (!seq) throw new Error();
        msg = {type:"receipt",seq,ok:!!byte(1)};
        break;
      }
      default: throw new Error();
    }
    if (at !== data.length) throw new Error();
    return msg;
  }

  function writeGUI(msg) {
    if (msg.type === "read_body") {
      const buf = new Uint8Array(14), view = new DataView(buf.buffer);
      buf.set([1,0x2c]);
      view.setBigUint64(2,msg.seq,true);
      view.setUint32(10,msg.offset,true);
      return buf;
    }
    if (msg.type === "visibility") return Uint8Array.of(1,0x2b,+msg.hidden);
    if (msg.type === "attach") {
      const resume = msg.after !== null;
      const buf = new Uint8Array(resume ? 27 : 19);
      buf.set([1,0x2a,+resume | (+msg.hidden << 1)]);
      buf.set(msg.client,3);
      if (resume) new DataView(buf.buffer).setBigUint64(19,msg.after,true);
      return buf;
    }
    const op = actions.indexOf(msg.type);
    if (op < 0 || !Number.isSafeInteger(msg.seq) || msg.seq < 1 || msg.seq > 0xffffffff) throw new Error();
    const parts = [new Uint8Array(6)];
    parts[0].set([1,0x25+op]);
    new DataView(parts[0].buffer).setUint32(2,msg.seq,true);
    function text(value, limit) {
      if (value.length > limit) throw new Error();
      const bytes = utf8.encode(value);
      if (bytes.length > limit) throw new Error();
      let n = bytes.length;
      const prefix = [];
      while (n >= 128) { prefix.push(128 | (n & 127)); n >>>= 7; }
      parts.push(Uint8Array.of(...prefix,n),bytes);
    }
    if (!op) text(msg.text,16384);
    else text(msg.handle,64);
    if (op === 4) {
      if (msg.answers.length > 4) throw new Error();
      parts.push(Uint8Array.of(msg.answers.length));
      for (const answer of msg.answers) {
        text(answer.text,16384);
        let mask = 0;
        for (const i of answer.options) {
          if (!Number.isInteger(i) || i < 0 || i >= 16 || (mask & (1 << i))) throw new Error();
          mask |= 1 << i;
        }
        parts.push(Uint8Array.of(mask,mask >>> 8));
      }
    }
    const size = parts.reduce((n,p) => n+p.length,0);
    if (size > 65536) throw new Error();
    const out = new Uint8Array(size);
    let at = 0;
    for (const p of parts) { out.set(p,at); at += p.length; }
    return out;
  }

  // The three lanes share one ordered connection. Only the grid and file
  // bodies fragment. Reassembly belongs to this connection, never a retry.
  function channelReader(data) {
    const view = new DataView(data.buffer,data.byteOffset,data.length);
    let at = 0;
    function byte(max=255) {
      const v = view.getUint8(at++);
      if (v > max) throw new Error();
      return v;
    }
    function num(limit=Number.MAX_SAFE_INTEGER) {
      let v=0;
      for (let i=0;i<8;i++) {
        const b=byte();
        v += (b&127) * 2**(7*i);
        if (v>limit || (i && !b)) throw new Error();
        if (b<128) return v;
      }
      throw new Error();
    }
    function text() {
      const n=num(data.length);
      if (at+n>data.length) throw new Error();
      const s=textDecoder.decode(data.subarray(at,at+n));
      at+=n;
      return s;
    }
    function color() {
      const v=view.getInt32(at,true);
      at+=4;
      return v;
    }
    return {byte,num,text,color,tail:()=>data.subarray(at),done:()=>{if(at!==data.length) throw new Error();}};
  }

  async function inflate(bytes) {
    const stream = new Blob([bytes]).stream().pipeThrough(new DecompressionStream("gzip"));
    const parts = [];
    let total = 0;
    for await (const chunk of stream) {
      if ((total += chunk.length) > 2 << 20) throw new Error();
      parts.push(chunk);
    }
    return new Uint8Array(await new Blob(parts).arrayBuffer());
  }

  function readGrid(seq, bytes) {
    const {num,text,byte,color,done}=channelReader(bytes);
    const base=num(), Renderer=text(), flags=byte(7);
    const signed=()=>{const v=num(0xffffffff); return (v>>>1)^-(v&1);};
    const screen={Renderer, CursorVisible:!!(flags&1), ApplicationCursor:!!(flags&2),
      BracketedPaste:!!(flags&4), CursorX:flags&1?signed():0, CursorY:flags&1?signed():0};
    const rows=[];
    if (!base) {screen.Lines=[];screen.Runs=[];}
    for(let i=0,n=num(8192);i<n;i++){
      const Index=base?num(8191):i, Line=text(), Runs=[];
      for(let j=0,count=num(8192);j<count;j++){
        const X=num(65535),Width=num(65535),FG=color(),BG=color(),style=byte(15);
        Runs.push({X,Width,FG,BG,Text:text(),Bold:!!(style&1),Italic:!!(style&2),
          Underline:!!(style&4),Strike:!!(style&8)});
      }
      if(base) rows.push({Index,Line,Runs});
      else {screen.Lines.push(Line);screen.Runs.push(Runs);}
    }
    done();
    return {type:"screen",seq,base,screen,rows};
  }

  function terminalDecoder() {
    let vt, seq=0;
    let file, partial;
    return async data=>{
      const r=channelReader(data);
      if(r.byte()!==1) throw new Error();
      const op=r.byte();
      if(op===0x3e) {
        r.done();
        try { vt=await RelayVT.open(); } catch { vt=null; }
        return {type:"vtOffer",cap:vt?(typeof DecompressionStream==="function" &&
          typeof ReadableStream.prototype[Symbol.asyncIterator]==="function"?2:1):0};
      }
      if(op===0x3f && vt && !partial && !file && data.length===6) {
        vt.resize(r.byte()+256*r.byte(),r.byte()+256*r.byte());
        return;
      }
      if(op>=0x40) {
        const kind=op&~0x20, id=r.num(), part=r.tail();
        if(![0x40,0x41,0x42,0x80,0x81].includes(kind) || !id || !part.length) throw new Error();
        if((kind===0x40)!==!!file || (file && id!==file.request)) throw new Error();
        const limit=file?65536:2<<20;
        if(!partial) partial={kind,id,size:0,parts:[]};
        if(partial.kind!==kind || partial.id!==id || (partial.size+=part.length)>limit ||
           partial.parts.length>=34) throw new Error();
        partial.parts.push(part);
        if(op&0x20) return;
        const bytes=partial.parts.length===1?part:new Uint8Array(await new Blob(partial.parts).arrayBuffer());
        partial=null;
        if(file) {
          const msg=file;
          file=null;
          msg.text=textDecoder.decode(bytes);
          return msg;
        }
        if(kind===0x41 || kind===0x42) {
          if(!vt || id!==++seq) throw new Error();
          vt.feed(kind===0x42?await inflate(bytes):bytes);
          return {type:"screen",seq,screen:vt.screen(),vt:true};
        }
        if(seq) throw new Error();
        return readGrid(id,kind===0x81?await inflate(bytes):bytes);
      }
      if(file || partial) throw new Error();
      let msg;
      if(op===0x30) {
        const flags=r.byte(7);
        msg={type:"ready",channels:true,render:"rows-v1",canBrowse:!!(flags&1),canControl:!!(flags&2),
          manualCursor:!!(flags&4),device:r.text(),backend:r.text(),target:r.text(),title:r.text()};
        if(msg.backend==="gui") throw new Error();
      } else if(op===0x31) {
        const request=r.num(), flags=r.byte(31);
        msg={type:"files",request,more:!!(flags&1),truncated:!!(flags&2),binary:!!(flags&4),
          unchanged:!!(flags&8),revision:r.text(),problem:r.text(),rows:[]};
        for(let i=0,n=r.num(100);i<n;i++) msg.rows.push({folder:!!r.byte(1),name:r.text()});
        if(flags&16){file=msg;msg=null;}
      } else if(op===0x32) msg={type:"control",active:!!r.byte(1)};
      else if(op===0x33) msg={type:"error",message:r.text()};
      else throw new Error();
      r.done();
      return msg;
    };
  }

  function terminalCommand(m) {
    const op=["painted","resync","list","preview","control","release","key","text","paste","visibility"].indexOf(m.type);
    if(op<0) throw new Error();
    const out=[1,0x34+op];
    function num(n) {
      if(!Number.isSafeInteger(n)||n<0) throw new Error();
      while(n>=128){out.push(128|(n&127));n=Math.floor(n/128);}
      out.push(n);
    }
    function text(s) {
      const bytes=utf8.encode(s);
      num(bytes.length);
      if(out.length+bytes.length>65536) throw new Error();
      for(const b of bytes) out.push(b);
    }
    if(op<=1){
      num(m.seq);
      if(!op && m.vt){out[1]=0x3f;out.push(+m.application,+m.bracketed);}
      else if(!op) out.push(+m.gzip);
    }
    if(op===2||op===3){num(m.request);num(m.offset);text(m.path);text(m.revision);}
    if(op===6){out.push(+m.application);text(m.key);}
    if(op===7 && utf8.encode(m.text).length>16384) throw new Error();
    if(op===7||op===8) text(m.text);
    if(op===9) out.push(+m.hidden);
    return Uint8Array.from(out);
  }

  function classifyDirectHost(hostname) {
    const h = hostname.replace(/^\[|\]$/g, "").toLowerCase();
    if (h === "127.0.0.1" || h === "::1" || h.startsWith("127.")) {
      return {tier: 0, label: "局域网直连"};
    }
    if (h.startsWith("100.")) {
      const oct = Number(h.split(".")[1]);
      if (oct >= 64 && oct <= 127) return {tier: 2, label: "私网直连"};
    }
    return {tier: 1, label: "局域网直连"};
  }

  function parseDirectRoutes() {
    if (!remote || !location.pathname || !location.pathname.startsWith("/direct/")) return [];
    const raw = location.pathname.slice(8);
    if (!raw) return [];
    const parts = raw.split(",").filter(Boolean).slice(0, 3);
    const routes = [];
    const seen = new Set();
    for (const addr of parts) {
      if (seen.has(addr)) continue;
      seen.add(addr);
      try {
        const parsed = new URL("wss://" + addr + "/viewer");
        const meta = classifyDirectHost(parsed.hostname);
        routes.push({url: parsed.href, addr, tier: meta.tier, label: meta.label, isDirect: true});
      } catch {}
    }
    routes.sort((a, b) => a.tier - b.tier);
    return routes;
  }

  const directRoutes = parseDirectRoutes();
  const direct = directRoutes[0]?.url || "";

  function connect(code, receive, ended, startTierOrPreferRelay = 0) {
    if (!valid(code) || remote && (location.protocol !== "https:" || !crypto.subtle)) throw new Error();
    const url = (location.protocol === "https:" ? "wss://" : "ws://") + location.host + "/viewer";
    const minTier = typeof startTierOrPreferRelay === "boolean"
      ? (startTierOrPreferRelay ? 3 : 0)
      : (Number.isInteger(startTierOrPreferRelay) ? startTierOrPreferRelay : 0);
    const ladder = [
      ...directRoutes.filter(r => r.tier >= minTier),
      {url, addr: location.host, tier: 3, label: remote ? "公网中继" : "本机直连", isDirect: false}
    ];
    const candidates = new Set();
    let ws, activeRoute = ladder[ladder.length - 1], hedge, nextStep = 0, activity = false, guiMask = 0;
    // Only race the transport upgrade tier by tier. Exactly one socket may join
    // a room, send a credential, start a session, or receive keyboard input.
    function retire(peer) {
      peer.onclose = peer.onmessage = peer.onopen = null;
      peer.close();
    }
    function stopDialing() {
      clearTimeout(hedge);
      for (const peer of candidates) retire(peer);
      candidates.clear();
    }
    function scheduleNextTier() {
      clearTimeout(hedge);
      if (closed || ws || nextStep >= ladder.length) return;
      if (location.protocol !== "https:" && ladder[nextStep].isDirect === false && nextStep > 0) return;
      hedge = setTimeout(() => {
        try { dialNext(); } catch { /* active attempt still owns the deadline */ }
      }, 1200);
    }
    function dialRoute(route) {
      if (closed || ws) return;
      const peer = new WebSocket(route.url);
      peer.binaryType = "arraybuffer";
      candidates.add(peer);
      peer.onclose = () => {
        candidates.delete(peer);
        if (!ws) {
          if (nextStep < ladder.length) {
            clearTimeout(hedge);
            dialNext();
          } else if (!candidates.size) {
            fail("连接未建立");
          }
        }
      };
      peer.onopen = () => {
        if (closed || ws) return retire(peer);
        ws = peer;
        activeRoute = route;
        candidates.delete(peer);
        stopDialing();
        ws.onopen = null;
        ws.onmessage = onFrame;
        ws.onclose = () => fail("");
        join();
      };
    }
    function dialNext() {
      if (closed || ws || nextStep >= ladder.length) return;
      const route = ladder[nextStep++];
      dialRoute(route);
      // Bounded tier-by-tier escalation: wait up to 1200ms on a direct tier
      // before stepping up one level (LAN -> Overlay -> Public Relay).
      if (nextStep < ladder.length && (route.isDirect || location.protocol === "https:")) {
        scheduleNextTier();
      }
    }
    let gui = false, terminal = false, offered=false;
    let decodeTerminal=terminalDecoder(), count=0, switching=-1;
    let closed = false, idle, phase = "joining", seal, unseal;
    function close() {
      closed = true;
      clearTimeout(idle);
      stopDialing();
      if (ws) retire(ws);
    }
    function fail(message = "加密连接中断，输入未重发") {
      if (closed) return;
      close();
      ended(message);
    }
    function write(frame) {
      if (closed) return;
      if (!ws || ws.readyState !== WebSocket.OPEN || ws.bufferedAmount > 65536) {
        return fail("连接不可用，输入未重发");
      }
      ws.send(frame instanceof Uint8Array ? frame : JSON.stringify(frame));
    }

    // Web Crypto finishes asynchronously. Serialize each direction without
    // making keyboard events wait for a screen to finish decrypting.
    function queue(limit, work) {
      let tail = Promise.resolve(), pending = 0, size = 0;
      return (value, length) => {
        if (++pending > 128 || (size += length) > limit) return fail("连接积压，输入未重发");
        tail = tail.then(async () => {
          if (!closed) await work(value);
          pending--;
          size -= length;
        }).catch(() => fail());
      };
    }

    async function encrypt(bytes) {
      const data = await seal(bytes);
      if (gui || terminal || count || offered) write(data);
      else write({type: "box", data: encode(data)});
    }
    const outgoing = queue(65536, encrypt);

    async function handshake(frame) {
      if (frame.type !== "hello") throw new Error();
      const host = parse32(frame.nonce);
      const viewer = crypto.getRandomValues(new Uint8Array(32));
      const salt = new Uint8Array([...host, ...viewer]);
      const master = await crypto.subtle.importKey("raw", parse32(code.slice(3)), "HKDF", false, ["deriveKey"]);
      [seal, unseal] = await Promise.all([
        cipher(master, salt, "viewer", "encrypt"), cipher(master, salt, "host", "decrypt")
      ]);
      if (closed) return;
      write({type: "hello", nonce: rawURL(viewer)});
      await encrypt(utf8.encode('{"type":"open","channels":true,"vt":true}'));
      phase = "paired";
    }

    async function deliver(msg) {
      if (msg.type === "grid-gzip") {
        msg = JSON.parse(decoder.decode(await inflate(decode(msg.data))));
        if (msg.type !== "screen") throw new Error();
      }
      if (!closed) receive(msg);
    }
    const incoming = queue(8 << 20, async frame => {
      if (frame instanceof Uint8Array) {
        if (remote && phase !== "paired") throw new Error();
        const bytes=remote ? await unseal(frame) : frame;
        if(bytes[0]!==1) throw new Error();
        if(bytes[1]===0xf0) {
          if(gui || terminal || count) throw new Error();
          const r=channelReader(bytes.subarray(2));
          count=r.byte(16);
          if(!count) throw new Error();
          const slots=Array.from({length:count},()=>({gui:!!r.byte(1),title:r.text()}));
          r.done();
          if (activity) {
            slots.forEach((slot,i) => { if (slot.gui) guiMask |= 1 << i; });
            const watch = Uint8Array.of(1,0xf4);
            if (remote) outgoing(watch,watch.length); else write(watch);
          }
          return deliver({type:"workspace",slots});
        }
        if (count && activity && bytes[1] === 0xf4) {
          const mask = bytes[2] | (bytes[3] << 8);
          const waiting = bytes[4] | (bytes[5] << 8);
          if (bytes.length !== (waiting ? 6 : 4) || (mask & ~guiMask) || (waiting & ~mask)) throw new Error();
          return deliver({type:"activity",mask,waiting});
        }
        if(count && bytes[1]===0xf2) {
          if(bytes.length!==3 || switching!==bytes[2]) throw new Error();
          gui=terminal=offered=false;
          decodeTerminal=terminalDecoder();
          switching=-1;
          return deliver({type:"selected",index:bytes[2]});
        }
        if(switching>=0) return;
        if(count && bytes[1]===0xf3) {
          gui=terminal=offered=false;
          return deliver({type:"tabClosed"});
        }
        if(!terminal && !gui && !offered && bytes[1]===0x3e) {
          offered=true;
          const {cap}=await decodeTerminal(bytes);
          if(closed || switching>=0) return;
          const answer=Uint8Array.of(1,0x3e,cap);
          if(remote) return outgoing(answer,answer.length);
          return write(answer);
        }
        if(bytes[1]===0x3e) throw new Error();
        if (!gui && bytes[1]>=0x30) {
          if (!terminal && bytes[1]!==0x30 || terminal && bytes[1]===0x30) throw new Error();
          terminal=true;
          const msg=await decodeTerminal(bytes);
          if (msg) return deliver(msg);
          return;
        }
        if (terminal) throw new Error();
        const msg = readGUI(bytes);
        if ((!gui && msg.type !== "ready") || (gui && msg.type === "ready")) throw new Error();
        gui = true;
        return deliver(msg);
      }
      if (gui || terminal) throw new Error();
      if (phase === "joining" && frame.type === "connected") activity = frame.activity === true;
      if (!remote) {
        if (frame.backend === "gui" || ["state","facts","receipt"].includes(frame.type)) throw new Error();
        return deliver(frame);
      }
      if (phase === "joining") {
        if (frame.type === "connected") phase = "challenge";
        else if (frame.type !== "busy" && frame.type !== "denied") throw new Error();
        return receive(frame);
      }
      if (phase === "challenge") return handshake(frame);
      if (frame.type !== "box") throw new Error();
      const data = await unseal(decode(frame.data));
      const msg = JSON.parse(decoder.decode(data));
      if (msg.backend === "gui" || !["ready", "files", "screen", "grid-gzip", "control", "error"].includes(msg.type)) throw new Error();
      await deliver(msg);
    });

    async function join() {
      if (!remote) return write({type: "join", token: code, channels:true, vt:true});
      try {
        const input = new Uint8Array([...utf8.encode("alva-relay-v1:"), ...parse32(code.slice(3))]);
        const id = new Uint8Array(await crypto.subtle.digest("SHA-256", input));
        write({type: "join", token: rawURL(id)});
      } catch { fail(); }
    }
    function onFrame(event) {
      try {
        clearTimeout(idle);
        idle = setTimeout(() => fail("连接已超时"), 75000);
        if (event.data instanceof ArrayBuffer) {
          if (event.data.byteLength > 65536 + (remote ? 16 : 0)) throw new Error();
          return incoming(new Uint8Array(event.data),event.data.byteLength);
        }
        if (typeof event.data !== "string" || event.data.length > 3 << 20) throw new Error();
        const frame = JSON.parse(event.data);
        if (frame.type === "ping") return write({type: "pong"});
        incoming(frame, event.data.length);
      } catch { fail("无法读取工作台数据"); }
    }
    dialNext();
    if (ladder.length === 1 && location.protocol === "https:") {
      hedge = setTimeout(() => {
        try { dialRoute(ladder[0]); } catch { /* the original attempt still owns the deadline */ }
      }, 1200);
    }
    function send(msg) {
      if (closed || switching>=0) return false;
      if(msg.type==="selectTab") {
        if(!Number.isInteger(msg.index) || msg.index<0 || msg.index>=count) return fail();
        switching=msg.index;
        const b=Uint8Array.of(1,0xf1,switching);
        return remote ? outgoing(b,b.length) : write(b);
      }
      if(count && !gui && !terminal) return false;
      if (gui || terminal) {
        try {
          const bytes = gui ? writeGUI(msg) : terminalCommand(msg);
          if(remote) outgoing(bytes,bytes.length);
          else write(bytes);
          return !closed;
        } catch {
          receive({type:"localError",message:"输入过长或格式无效，未发送"});
          return false;
        }
      }
      if (!remote) return write(msg);
      if (phase !== "paired") return fail();
      const data = utf8.encode(JSON.stringify(msg));
      outgoing(data, data.length);
    }
    return {
      close,
      send,
      get localRoute() { return !!activeRoute?.isDirect; },
      get routeTier() { return activeRoute ? activeRoute.tier : 3; },
      get routeLabel() { return activeRoute ? activeRoute.label : (remote ? "公网中继" : "本机直连"); }
    };
  }
  return {connect, valid, remote, direct, directRoutes};
})();
