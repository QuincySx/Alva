"use strict";

// AlvaMobileOutbox provides idempotent offline queuing keyed by clientId
// (with timeline anchor preservation) plus 4s slow-network / 45s timeout
// pending guards for mobile approval & card buttons.
const AlvaMobileOutbox = (() => {
  const SLOW_HINT_MS = 4000;
  const TIMEOUT_MS = 45000;

  function createOutbox(storage) {
    const store = storage || new Map();
    const key = "alva_mobile_outbox_v1";

    function load() {
      const raw = typeof store.getItem === "function" ? store.getItem(key) : store.get(key);
      if (!raw) return [];
      try {
        const parsed = JSON.parse(raw);
        return Array.isArray(parsed) ? parsed : [];
      } catch {
        return [];
      }
    }

    function save(items) {
      const raw = JSON.stringify(items);
      if (typeof store.setItem === "function") store.setItem(key, raw);
      else store.set(key, raw);
    }

    function enqueue(entry) {
      if (!entry || !entry.clientId) throw new Error("clientId required");
      const items = load();
      if (items.some(it => it.clientId === entry.clientId)) {
        return items; // idempotent deduplication
      }
      const next = items.concat([{
        clientId: String(entry.clientId),
        sessionId: String(entry.sessionId || ""),
        text: String(entry.text || ""),
        afterClientId: String(entry.afterClientId || ""),
        createdAt: Number(entry.createdAt || Date.now()),
        attempts: 0,
      }]);
      save(next);
      return next;
    }

    async function flush(sendFn) {
      const items = load();
      const remaining = [];
      const delivered = [];
      for (const item of items) {
        try {
          const ok = await sendFn(item);
          if (ok) {
            delivered.push(item.clientId);
          } else {
            remaining.push({ ...item, attempts: item.attempts + 1 });
          }
        } catch {
          remaining.push({ ...item, attempts: item.attempts + 1 });
        }
      }
      save(remaining);
      return { delivered, remaining };
    }

    function list() { return load(); }
    function clear() { save([]); }

    return { enqueue, flush, list, clear };
  }

  function createPendingActionGuard({ slowMs = SLOW_HINT_MS, timeoutMs = TIMEOUT_MS, onState }) {
    let locked = false;
    let slowTimer = null;
    let timeoutTimer = null;

    function clearTimers() {
      if (slowTimer) { clearTimeout(slowTimer); slowTimer = null; }
      if (timeoutTimer) { clearTimeout(timeoutTimer); timeoutTimer = null; }
    }

    function begin(actionId) {
      if (locked) return false;
      locked = true;
      if (onState) onState({ state: "pending", actionId });
      slowTimer = setTimeout(() => {
        if (locked && onState) onState({ state: "slow", actionId, hint: "网络较慢，仍在处理…" });
      }, slowMs);
      timeoutTimer = setTimeout(() => {
        if (locked) {
          locked = false;
          clearTimers();
          if (onState) onState({ state: "timeout", actionId, hint: "上次点击未得到确认，可以重试" });
        }
      }, timeoutMs);
      return true;
    }

    function settle(actionId, ok, reason) {
      locked = false;
      clearTimers();
      if (onState) onState({ state: ok ? "settled" : "rejected", actionId, reason: reason || "" });
    }

    return { begin, settle, isLocked: () => locked };
  }

  function normalizeTouchCoords(clientX, clientY, rect) {
    if (!rect || rect.width <= 0 || rect.height <= 0) return { normX: 0, normY: 0 };
    const x = Math.min(1, Math.max(0, (clientX - rect.left) / rect.width));
    const y = Math.min(1, Math.max(0, (clientY - rect.top) / rect.height));
    return { normX: x, normY: y };
  }

  return { createOutbox, createPendingActionGuard, normalizeTouchCoords, SLOW_HINT_MS, TIMEOUT_MS };
})();

if (typeof module !== "undefined" && module.exports) {
  module.exports = AlvaMobileOutbox;
}
