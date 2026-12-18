#!/usr/bin/env bash
set -euo pipefail

# Quiet in-place macOS UI preview runner for Alva Hub desktop.
# Compiles the updated binary first (while the current window stays open),
# then swaps the process at the exact same window position/size without
# stealing macOS focus (MYGO_DEV_BACKGROUND=1 + ALVA_DEV_WINDOW_STATE).

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
DIR="$ROOT/build/qa/dev-preview"
BIN="$DIR/alva-hub-desktop"
PID_FILE="$DIR/preview.pid"
STATE_FILE="$DIR/window.json"
LOG_FILE="$DIR/preview.log"
DATA_DIR="${ALVA_PREVIEW_DATA_DIR:-$DIR/data}"

mkdir -p "$DIR"
mkdir -m 0700 -p "$DATA_DIR"
chmod 0700 "$DATA_DIR"

usage() {
  echo "Usage: $0 {start|reload|stop|status} [--data-dir /abs/path]" >&2
  exit 2
}

CMD="${1:-reload}"
shift || true

while [[ $# -gt 0 ]]; do
  case "$1" in
    --data-dir)
      DATA_DIR="${2:-}"
      shift 2
      ;;
    *)
      usage
      ;;
  esac
done

case "$DATA_DIR" in
  /*) ;;
  *) echo "data dir must be absolute: $DATA_DIR" >&2; exit 2 ;;
esac

stop_preview() {
  if [[ -f "$PID_FILE" ]]; then
    local pid
    pid="$(cat "$PID_FILE" 2>/dev/null || true)"
    if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
      for _ in $(seq 1 40); do
        if ! kill -0 "$pid" 2>/dev/null; then
          break
        fi
        sleep 0.1
      done
      if kill -0 "$pid" 2>/dev/null; then
        kill -KILL "$pid" 2>/dev/null || true
      fi
    fi
    rm -f "$PID_FILE"
  fi
}

build_preview() {
  echo "==> building alva-hub-desktop (incremental)..."
  (cd "$ROOT" && go build -tags desktop -o "$BIN.new" ./cmd/alva-hub-desktop)
  mv -f "$BIN.new" "$BIN"
}

launch_preview() {
  local bg="$1"
  MYGO_DEV_BACKGROUND="$bg" \
  ALVA_DEV_WINDOW_STATE="$STATE_FILE" \
    nohup "$BIN" --data-dir "$DATA_DIR" >"$LOG_FILE" 2>&1 </dev/null &
  local pid=$!
  echo "$pid" >"$PID_FILE"
  sleep 1.0
  if kill -0 "$pid" 2>/dev/null; then
    echo "==> preview running (pid=$pid, data=$DATA_DIR, background=$bg)"
  else
    echo "==> preview failed to start; log:" >&2
    cat "$LOG_FILE" >&2
    exit 1
  fi
}

case "$CMD" in
  start)
    build_preview
    stop_preview
    launch_preview 0
    ;;
  reload)
    build_preview
    stop_preview
    launch_preview 1
    ;;
  stop)
    stop_preview
    echo "==> preview stopped"
    ;;
  status)
    if [[ -f "$PID_FILE" ]] && kill -0 "$(cat "$PID_FILE" 2>/dev/null || true)" 2>/dev/null; then
      echo "running (pid=$(cat "$PID_FILE"), data=$DATA_DIR)"
    else
      echo "stopped"
    fi
    ;;
  *)
    usage
    ;;
esac
