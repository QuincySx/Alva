const assert = require("node:assert/strict");
const {test} = require("node:test");
const vm = require("node:vm");
const fs = require("node:fs");

const source = name => fs.readFileSync(__dirname + "/" + name, "utf8");

function makeClock() {
  let id = 0;
  const timers = new Map();
  return {
    setTimeout(fn, ms) {
      const handle = ++id;
      timers.set(handle, {fn, ms});
      return handle;
    },
    clearTimeout(handle) { timers.delete(handle); },
    count(ms) { return [...timers.values()].filter(t => t.ms === ms).length; },
    fire(ms) {
      const entry = [...timers.entries()].find(([, t]) => t.ms === ms);
      assert.ok(entry, "missing timer " + ms);
      timers.delete(entry[0]);
      entry[1].fn();
    }
  };
}

const VALID_REMOTE_CODE = "v1." + "A".repeat(42) + "A";

test("RelayWire parses multi-tier /direct/ paths in strict tier order and escalates tier-by-tier", () => {
  const dialed = [];
  const sockets = [];
  const timer = makeClock();
  class WebSocket {
    static OPEN = 1;
    constructor(url) {
      this.url = url;
      this.readyState = 0;
      dialed.push(url);
      sockets.push(this);
    }
    send() {}
    close() { this.closed = true; }
  }
  const wire = vm.runInNewContext(source("viewer-wire.js") + "\nRelayWire", {
    ...timer, WebSocket, TextEncoder, TextDecoder, URL,
    crypto: require("node:crypto").webcrypto,
    location: {protocol: "https:", host: "relay.example.com", pathname: "/direct/100.64.0.9:8443,192.168.1.10:8443"},
    document: {documentElement: {dataset: {relay: "public"}}}
  });

  // Must sort LAN (tier 1) ahead of CGNAT Overlay (tier 2) regardless of URL order.
  assert.equal(wire.directRoutes.length, 2);
  assert.equal(wire.directRoutes[0].url, "wss://192.168.1.10:8443/viewer");
  assert.equal(wire.directRoutes[0].tier, 1);
  assert.equal(wire.directRoutes[1].url, "wss://100.64.0.9:8443/viewer");
  assert.equal(wire.directRoutes[1].tier, 2);

  // Connect starts ONLY with Tier 1 (LAN).
  const handle = wire.connect(VALID_REMOTE_CODE, () => {}, () => {});
  assert.deepEqual(dialed, ["wss://192.168.1.10:8443/viewer"]);
  assert.equal(timer.count(1200), 1);

  // Escalation step 1: LAN fails -> immediately tries Tier 2 (CGNAT Overlay), NOT jumping straight to Relay.
  sockets[0].onclose();
  assert.deepEqual(dialed, [
    "wss://192.168.1.10:8443/viewer",
    "wss://100.64.0.9:8443/viewer"
  ]);

  // Escalation step 2: Overlay stalls past 1200ms -> escalates to Tier 3 (Public Relay).
  timer.fire(1200);
  assert.deepEqual(dialed, [
    "wss://192.168.1.10:8443/viewer",
    "wss://100.64.0.9:8443/viewer",
    "wss://relay.example.com/viewer"
  ]);

  // Overlay opens just in time: wins and retires Relay socket!
  sockets[1].readyState = 1;
  sockets[1].onopen();
  assert.equal(sockets[2].closed, true);
  assert.equal(handle.localRoute, true);
  assert.equal(handle.routeTier, 2);
  assert.equal(handle.routeLabel, "私网直连");
  handle.close();
});

test("viewer bounded LAN upgrade probing respects probe cap and resets on online", () => {
  const timer = makeClock();
  let now = 10000;
  const DateMock = class extends Date { static now() { return now; } };
  const probes = [];
  const connectCalls = [];
  const listeners = new Map();
  const noop = () => {};
  const element = () => ({
    hidden: false, childNodes: [], children: [], dataset: {}, style: {},
    classList: {toggle: noop, remove: noop},
    setAttribute: noop, append: noop, prepend: noop, replaceChildren: noop,
    close: noop, scrollTo: noop, blur: noop, querySelectorAll: () => [],
    addEventListener(name, fn) {
      if (!listeners.has(name)) listeners.set(name, []);
      listeners.get(name).push(fn);
    }
  });
  const nodes = new Map();
  const get = id => {
    if (!nodes.has(id)) nodes.set(id, element());
    return nodes.get(id);
  };
  const win = element();
  const doc = {
    hidden: false,
    body: element(),
    getElementById: get,
    createElement: element,
    addEventListener(name, fn) {
      if (!listeners.has("doc:" + name)) listeners.set("doc:" + name, []);
      listeners.get("doc:" + name).push(fn);
    }
  };
  class ProbeWebSocket {
    constructor(url) {
      this.url = url;
      probes.push(this);
    }
    close() { this.closed = true; }
  }

  const directRoutes = [
    {url: "wss://192.168.1.10:8443/viewer", addr: "192.168.1.10:8443", tier: 1, label: "局域网直连", isDirect: true}
  ];
  const storage = new Map([["alva.relay.v1192.168.1.10:8443", VALID_REMOTE_CODE]]);
  let receive;
  vm.runInNewContext(source("viewer.js"), {
    ...timer, Date: DateMock, WebSocket: ProbeWebSocket, TextEncoder, TextDecoder,
    innerHeight: 800, innerWidth: 900,
    ResizeObserver: class { observe() {} },
    setInterval: noop, cancelAnimationFrame: noop,
    location: {host: "relay.example.com", pathname: "/direct/192.168.1.10:8443", hash: ""},
    history: {replaceState: noop},
    window: win, navigator: {}, matchMedia: element, document: doc,
    crypto: require("node:crypto").webcrypto,
    sessionStorage: {getItem: k => storage.get(k), setItem: (k, v) => storage.set(k, v), removeItem: k => storage.delete(k)},
    RelayWire: {
      valid: () => true,
      remote: true,
      direct: directRoutes[0].url,
      directRoutes,
      connect(token, read, _ended, minTier) {
        connectCalls.push(minTier);
        receive = read;
        return {send: () => true, close: noop, localRoute: false, routeTier: 3, routeLabel: "公网中继"};
      }
    }
  });

  receive({type: "ready", backend: "gui", write: false});
  const vis = () => (listeners.get("doc:visibilitychange") || []).forEach(fn => fn());
  const online = () => (listeners.get("online") || []).forEach(fn => fn());

  // 1st passive visibility probe allowed, fails.
  vis();
  assert.equal(probes.length, 1);
  probes[0].onclose();

  // Immediate 2nd passive visibility probe blocked by 3s cooldown!
  vis();
  assert.equal(probes.length, 1);

  // Advance past cooldowns: allowed up to MAX_UPGRADE_PROBES (3), then capped!
  now += 4000;
  vis();
  assert.equal(probes.length, 2);
  probes[1].onclose();

  now += 10000;
  vis();
  assert.equal(probes.length, 3);
  probes[2].onclose();

  now += 60000;
  vis(); // 4th passive probe MUST be blocked by epoch cap!
  assert.equal(probes.length, 3);

  // Real network change ("online") resets epoch budget and upgrades when LAN responds!
  online();
  assert.equal(probes.length, 4);
  probes[3].onopen();
  // Upgraded reconnect starts at tier 1 (LAN)!
  assert.equal(connectCalls[connectCalls.length - 1], 1);
});
