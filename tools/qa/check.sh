#!/usr/bin/env bash
# INPUT: Repository Go packages, MyGo Tester fixtures and an explicit check mode.
# OUTPUT: Headless tests, workbench screenshots and full maintainer checks.
# POS: Maintainer entry point for routine checks without starting an app.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: bash tools/qa/check.sh [ui | test ./package... | race ./package... | full | smoke | screenshots]
  ui           Run fast cached headless MyGo UI tests (default).
  test         Run fast cached desktop-tagged tests for the given local package paths.
  race         Run uncached desktop-tagged -race tests for the given local package paths.
  full         Run all desktop-tagged Go -race tests (sharded Hub desktop), vet and QA script tests.
  smoke        Run tests for the isolated Hub desktop smoke build.
  screenshots  Save eight headless Hub workbench frames in build/qa/screenshots/.
EOF
}

usage_error() {
  printf '%s\n' "$1" >&2
  usage >&2
  exit 2
}

run_fast_tests() {
  local timeout=$1
  shift
  go test -mod=readonly -timeout "$timeout" "$@"
}

run_tests() {
  local timeout=$1
  shift
  go test -mod=readonly -race -timeout "$timeout" -count=1 "$@"
}

run_serial_tests() {
  local timeout=$1
  shift
  go test -mod=readonly -race -p 1 -timeout "$timeout" -count=1 "$@"
}

# MyGo's headless ui.NewTester holds process-global runtime state, so intra-process
# t.Parallel() races. Compile apps/hub/desktop once and shard tests across parallel
# OS processes for race-free multi-core execution.
run_sharded_hub_desktop() (
  local race_flag=$1
  local tmp bin shards ncpu i status=0
  local -a build_args=(-mod=readonly -tags desktop)
  local -a pids=()
  local -a logs=()

  if [[ $race_flag == race ]]; then
    build_args+=(-race)
  fi
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/alva-hub-desktop-shards.XXXXXXXX")
  trap 'rm -rf -- "$tmp"' EXIT
  bin="$tmp/hub_desktop.test"
  go test -c "${build_args[@]}" -o "$bin" ./apps/hub/desktop || exit $?

  ncpu=$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || echo 4)
  shards=$(( ncpu < 6 ? ncpu : 6 ))
  (( shards < 1 )) && shards=1

  "$bin" -test.list '^Test' > "$tmp/all_tests.txt" || exit $?
  python3 - "$tmp/all_tests.txt" "$tmp" "$shards" <<'PY'
import sys, pathlib
tests = [l.strip() for l in pathlib.Path(sys.argv[1]).read_text().splitlines() if l.strip().startswith("Test")]
out_dir = pathlib.Path(sys.argv[2])
shards = int(sys.argv[3])
buckets = [[] for _ in range(shards)]
for idx, name in enumerate(tests):
    buckets[idx % shards].append(name)
for idx, bucket in enumerate(buckets):
    if bucket:
        (out_dir / f"shard_{idx}.regex").write_text("^(" + "|".join(bucket) + ")$")
PY

  # Respect an explicit CPU budget for concurrent test processes as well
  # as for the Go scheduler. Keep all six partitions and the same deadlines.
  local parallel=$shards joined=0
  if [[ ${GOMAXPROCS:-} =~ ^[1-5]$ ]] && (( GOMAXPROCS < parallel )); then
    parallel=$GOMAXPROCS
  fi
  for ((i = 0; i < shards; i++)); do
    [[ -f "$tmp/shard_${i}.regex" ]] || continue
    if (( ${#pids[@]} - joined >= parallel )); then
      if ! wait "${pids[$joined]}"; then
        status=1
        cat "${logs[$joined]}" >&2
      fi
      joined=$((joined + 1))
    fi
    local regex log
    regex=$(cat "$tmp/shard_${i}.regex")
    log="$tmp/shard_${i}.log"
    logs+=("$log")
    (cd apps/hub/desktop && "$bin" -test.timeout 6m -test.run "$regex") > "$log" 2>&1 &
    pids+=($!)
  done

  for ((i = joined; i < ${#pids[@]}; i++)); do
    if ! wait "${pids[$i]}"; then
      status=1
      cat "${logs[$i]}" >&2
    fi
  done
  if (( status == 0 )); then
    printf 'ok  \tgithub.com/QuincySx/Alva/apps/hub/desktop\t(%d shards, %s)\n' "${#pids[@]}" "$race_flag"
  fi
  exit "$status"
)

run_desktop_tests() {
  local mode_flag=$1
  shift
  local packages package status=0
  local hub_desktop=github.com/QuincySx/Alva/apps/hub/desktop
  local hub_desktop_selected=false
  local -a standard=()
  local -a cold_build=()
  local -a list_flags=(-mod=readonly -tags desktop)
  [[ $mode_flag == race ]] && list_flags+=(-race)

  # Expand once so Go deduplicates overlapping package patterns before we split them.
  packages=$(go list "${list_flags[@]}" "$@") || return $?
  if [[ -z $packages ]]; then
    printf 'No Go packages matched the requested paths.\n' >&2
    return 1
  fi
  while IFS= read -r package; do
    case "$package" in
      "$hub_desktop")
        hub_desktop_selected=true
        ;;
      github.com/QuincySx/Alva/cmd/alva|\
      github.com/QuincySx/Alva/extension/loader|\
      github.com/QuincySx/Alva/tests/extensibility|\
      github.com/QuincySx/Alva/apps/hub/bootstrap)
        cold_build+=("$package")
        ;;
      *)
        standard+=("$package")
        ;;
    esac
  done <<< "$packages"

  if [[ $mode_flag == fast ]]; then
    if [[ ${standard[0]+selected} ]]; then
      run_fast_tests 6m -tags desktop "${standard[@]}" || status=$?
    fi
    if [[ ${cold_build[0]+selected} ]]; then
      run_fast_tests 6m -tags desktop "${cold_build[@]}" || status=$?
    fi
    if [[ $hub_desktop_selected == true ]]; then
      run_sharded_hub_desktop fast || status=$?
    fi
    return "$status"
  fi

  if [[ ${standard[0]+selected} ]]; then
    run_tests 6m -tags desktop "${standard[@]}" || status=$?
  fi
  # Packages whose tests spawn nested `go build` subprocesses run serially so
  # cold compilers do not contend on wall-clock test budgets.
  if [[ ${cold_build[0]+selected} ]]; then
    run_serial_tests 6m -tags desktop "${cold_build[@]}" || status=$?
  fi
  if [[ $hub_desktop_selected == true ]]; then
    run_sharded_hub_desktop race || status=$?
  fi
  return "$status"
}

run_screenshots() (
  destination=$PWD/build/qa/screenshots
  mkdir -p "$destination"
  capture=$(mktemp -d "$destination/.capture.XXXXXXXX")
  trap 'rm -rf -- "$capture"' EXIT
  ALVA_CHAT_SCREENSHOT_DIR="$capture" run_serial_tests 6m -tags desktop -v \
    -run '^TestWorkspaceWorkbenchReviewFrames$' ./apps/hub/desktop

  files=(workbench{,-process}-{960,1440}-dark={false,true}.png)
  for name in "${files[@]}"; do
    if [[ ! -s $capture/$name || -d $destination/$name ]]; then
      printf 'Cannot update %s from this capture\n' "$destination/$name" >&2
      exit 1
    fi
  done
  for name in "${files[@]}"; do
    mv -f "$capture/$name" "$destination/$name"
  done
  printf 'Saved %s workbench screenshots to %s\n' "${#files[@]}" "$destination"
)

mode=${1-ui}
if (( $# > 0 )); then
  shift
fi
if [[ $mode != test && $mode != race ]] && (( $# > 0 )); then
  usage_error "Unexpected arguments for $mode."
fi
case "$mode" in
  -h|--help) usage; exit 0 ;;
  ui|full|smoke|screenshots) ;;
  test|race)
    (( $# > 0 )) || usage_error 'Specify at least one local package path.'
    package_path='^\./([[:alnum:]_-][[:alnum:]_.-]*/)*([[:alnum:]_-][[:alnum:]_.-]*/?|\.\.\.)$'
    for package in "$@"; do
      [[ $package =~ $package_path && $package != *.go ]] || usage_error "Expected a local package path, got $package."
    done
    ;;
  *) usage_error "Unknown check mode: $mode." ;;
esac

CDPATH= cd -- "$(dirname "${BASH_SOURCE[0]}")/../.."

# Keep real-window, screenshot, soak and other ALVA_* test opt-ins out of routine checks.
while IFS= read -r variable; do
  unset "$variable"
done < <(compgen -e ALVA_)
# A space overrides saved Go flags too, while supplying no flags to Go.
export GOFLAGS=' ' GOWORK=off

case "$mode" in
  ui)
    run_fast_tests 6m -tags desktop ./apps/ui/... ./apps/direct/desktop
    run_fast_tests 6m -tags desktop -run '^TestWorkspaceWelcome' ./apps/hub/desktop
    ;;
  test)
    run_desktop_tests fast "$@"
    ;;
  race)
    run_desktop_tests race "$@"
    ;;
  full)
    run_desktop_tests race ./...
    go vet -mod=readonly -tags desktop ./...
    go test -mod=readonly -vet=all -tags desktop,relaybrowser -run='^$' ./apps/hub/workbench/relay ./cmd/alva-hub-desktop
    python3 -B -m unittest discover -s tools/qa -p 'test_*.py'
    ;;
  smoke)
    run_serial_tests 6m -tags desktop,smoke ./cmd/alva-hub-desktop
    ;;
  screenshots)
    run_screenshots
    ;;
esac
