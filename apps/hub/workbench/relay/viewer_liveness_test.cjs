const assert = require("node:assert/strict");
const {test} = require("node:test");
const vm = require("node:vm");
const fs = require("node:fs");
const source = name => fs.readFileSync(__dirname + "/" + name, "utf8");
function clock() {
  const timers = new Map();
  return {
    setTimeout(fn, ms) { timers.set(fn, ms); return fn; },
    clearTimeout(fn) { timers.delete(fn); },
    count(ms) { return [...timers.values()].filter(n => n === ms).length; },
    fire(ms) {
      const fn = [...timers.keys()].find(f => timers.get(f) === ms);
      assert.ok(fn, "missing timer " + ms);
      timers.delete(fn);
      fn();
    }
  };
}

test("local idle viewer stays live on pings and closes on silence", () => {
  let peer, ended;
  const timer = clock();
  class WebSocket {
    static OPEN = 1;
    constructor() { peer = this; this.readyState = 1; }
    send(data) { this.last = JSON.parse(data); }
    close() { this.closed = true; }
  }
  const wire = vm.runInNewContext(source("viewer-wire.js")+"\nRelayWire", {
    ...timer, WebSocket, TextEncoder, TextDecoder, location:{protocol:"http:",host:"localhost"},
    document:{documentElement:{dataset:{relay:"local"}}}
  });
  wire.connect("a".repeat(43), assert.fail, reason => ended = reason);
  peer.onopen();
  for (let i = 0; i < 8; i++) {
    peer.onmessage({data:'{"type":"ping"}'});
    assert.equal(peer.last.type, "pong");
    assert.equal(timer.count(75000), 1);
    assert.equal(ended, undefined);
  }
  timer.fire(75000);
  assert.ok(peer.closed);
  assert.equal(ended,"连接已超时");
});

function viewer() {
  const timer = clock(), sent = [], nodes = new Map(), storage = new Map([["alva.relay","token"]]);
  const noop = () => {};
  const element = () => ({
    hidden:true, childNodes:[], children:[], dataset:{}, style:{}, classList:{toggle:noop,remove:noop},
    setAttribute:noop, addEventListener:noop, append:noop, prepend:noop, replaceChildren:noop,
    close:noop, scrollTo:noop, blur:noop, querySelectorAll:()=>[]
  });
  const get = id => {
    if (!nodes.has(id)) nodes.set(id,element());
    return nodes.get(id);
  };
  let receive;
  vm.runInNewContext(source("viewer.js"), {
    ...timer, TextEncoder, TextDecoder, innerHeight:800, innerWidth:900,
    ResizeObserver:class {observe(){}}, setInterval:noop, location:{}, window:element(), navigator:{}, matchMedia:element, cancelAnimationFrame:noop,
    document:{body:element(),getElementById:get,createElement:element,addEventListener:noop},
    crypto:require("node:crypto").webcrypto,
    sessionStorage:{getItem:k=>storage.get(k),setItem:(k,v)=>storage.set(k,v),removeItem:k=>storage.delete(k)},
    RelayWire:{valid:Boolean, connect(token,read){
      receive=read;
      return {send(msg){sent.push(msg);return true;},close:noop};
    }}
  });
  function ready(seq,ok) {
    receive({type:"ready",backend:"gui",write:true});
    receive({type:"attached",seq,ok});
    receive({type:"state"});
  }
  ready(0,true);
  timer.fire(15000); // stable connection
  get("prompt").value="draft";
  get("compose").onsubmit({preventDefault:noop});
  assert.equal(timer.count(15000),1);
  return {timer, sent, storage, get, ready, receive};
}

test("lost receipt reattaches without replaying or erasing edits", () => {
  for (const known of [true,false]) {
    const {timer, sent, storage, get, ready} = viewer();
    timer.fire(15000);
    assert.equal(storage.get("alva.relay.pending"),"1");
    assert.equal(get("prompt").value,"draft");
    assert.equal(get("status").textContent,"已断开");
    timer.fire(500);
    ready(known ? 1 : 0, true);
    assert.equal(get("prompt").value,known ? "" : "draft");
    assert.equal(get("send").disabled,false);
    assert.deepEqual(sent.map(m=>m.type),["attach","submit","attach"]);
  }
});

test("receipt, denial, closed tab and disconnect cancel watchdog", () => {
  for (const type of ["receipt","denied","tabClosed","disconnect"]) {
    const {timer,get,receive} = viewer();
    if (type==="disconnect") get("disconnect").onclick();
    else receive({type,seq:1,ok:true});
    assert.equal(timer.count(15000),0);
  }
});
