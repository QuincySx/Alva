"use strict";

const assert = require("node:assert/strict");
const outboxMod = require("./viewer_mobile_outbox.js");

(async () => {
  // 1. Outbox idempotency and reconnect flush
  const ob = outboxMod.createOutbox();
  ob.enqueue({ clientId: "c1", sessionId: "s1", text: "approve step", afterClientId: "m9" });
  ob.enqueue({ clientId: "c1", sessionId: "s1", text: "duplicate ignored" });
  ob.enqueue({ clientId: "c2", sessionId: "s1", text: "next step", afterClientId: "c1" });
  assert.equal(ob.list().length, 2);

  let sent = [];
  const r1 = await ob.flush(async item => {
    if (item.clientId === "c1") {
      sent.push(item.clientId);
      return true;
    }
    return false; // still offline for c2
  });
  assert.deepEqual(r1.delivered, ["c1"]);
  assert.equal(r1.remaining.length, 1);
  assert.equal(r1.remaining[0].clientId, "c2");
  assert.equal(r1.remaining[0].attempts, 1);

  const r2 = await ob.flush(async item => { sent.push(item.clientId); return true; });
  assert.deepEqual(r2.delivered, ["c2"]);
  assert.equal(ob.list().length, 0);
  assert.deepEqual(sent, ["c1", "c2"]);

  // 2. Pending action guard (slow hint + timeout unlock)
  const states = [];
  const guard = outboxMod.createPendingActionGuard({
    slowMs: 20,
    timeoutMs: 60,
    onState: s => states.push(s.state),
  });
  assert.equal(guard.begin("btn-approve"), true);
  assert.equal(guard.begin("btn-approve"), false); // double click blocked
  await new Promise(r => setTimeout(r, 90));
  assert.equal(guard.isLocked(), false);
  assert.deepEqual(states, ["pending", "slow", "timeout"]);

  // 3. Touch coordinate normalization clamping
  const pt = outboxMod.normalizeTouchCoords(250, 150, { left: 50, top: 50, width: 400, height: 200 });
  assert.equal(pt.normX, 0.5);
  assert.equal(pt.normY, 0.5);
  const clamped = outboxMod.normalizeTouchCoords(-10, 999, { left: 0, top: 0, width: 100, height: 100 });
  assert.equal(clamped.normX, 0);
  assert.equal(clamped.normY, 1);

  console.log("viewer_mobile_outbox_test OK");
})();
