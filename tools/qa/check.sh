#!/usr/bin/env bash
# INPUT: Repository Go packages, MyGo Tester fixtures and an explicit check mode.
# OUTPUT: Headless tests, workbench screenshots and full maintainer checks.
# POS: Maintainer entry point for routine checks without starting an app.
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: bash tools/qa/check.sh [ui | test ./package... | full | smoke | screenshots]
  ui           Run representative MyGo headless tests (default).
  test         Run desktop-tagged race tests for the given local package paths.
  full         Run all desktop-tagged Go race tests, vet, module verification and QA script tests.
  smoke        Run tests for the isolated Hub desktop smoke build.
  screenshots  Save eight headless Hub workbench frames in build/qa/screenshots/.

The full and test modes allow 12 minutes for the Hub desktop package and 6 for other packages.
EOF
}

usage_error() {
  printf '%s\n' "$1" >&2
  usage >&2
  exit 2
}

run_tests() {
  local timeout=$1
  shift
  go test -mod=readonly -race -p 1 -timeout "$timeout" -count=1 "$@"
}

run_desktop_tests() {
  local packages package status=0
  local hub_desktop=github.com/QuincySx/Alva/apps/hub/desktop
  local hub_desktop_selected=false
  local -a standard=()

  # Expand once so Go deduplicates overlapping package patterns before we split them.
  packages=$(go list -mod=readonly -race -tags desktop "$@") || return $?
  if [[ -z $packages ]]; then
    printf 'No Go packages matched the requested paths.\n' >&2
    return 1
  fi
  while IFS= read -r package; do
    if [[ $package == "$hub_desktop" ]]; then
      hub_desktop_selected=true
    else
      standard+=("$package")
    fi
  done <<< "$packages"

  if [[ ${standard[0]+selected} ]]; then
    run_tests 6m -tags desktop "${standard[@]}" || status=$?
  fi
  if [[ $hub_desktop_selected == true ]]; then
    run_tests 12m -tags desktop "$hub_desktop" || status=$?
  fi
  return "$status"
}

run_selected_tests() {
  local tags=$1 package=$2 pattern output name status=0
  shift 2
  pattern=$(IFS='|'; printf '%s' "$*")
  printf '\n%s\n' "$package"
  output=$(run_tests 6m -tags "$tags" -v -run "^($pattern)$" "$package" 2>&1) || status=$?
  printf '%s\n' "$output"
  (( status == 0 )) || return "$status"

  # Go can exit successfully even when a named test is missing or skipped.
  for name in "$@"; do
    if [[ $'\n'"$output" != *$'\n'"--- PASS: $name ("* ]]; then
      printf '%s: expected %s to run and pass\n' "$package" "$name" >&2
      return 1
    fi
  done
}

run_screenshots() (
  destination=$PWD/build/qa/screenshots
  mkdir -p "$destination"
  capture=$(mktemp -d "$destination/.capture.XXXXXXXX")
  trap 'rm -rf -- "$capture"' EXIT
  ALVA_CHAT_SCREENSHOT_DIR="$capture" run_selected_tests \
    desktop ./apps/hub/desktop TestWorkspaceWorkbenchReviewFrames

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
if [[ $mode != test ]] && (( $# > 0 )); then
  usage_error "Unexpected arguments for $mode."
fi
case "$mode" in
  -h|--help) usage; exit 0 ;;
  ui|full|smoke|screenshots) ;;
  test)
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
    run_selected_tests desktop ./apps/ui/kit \
      TestInputGeometryTypingAndFillByAppearance \
      TestSelectOpensChoosesByKeyboardAndSkipsDisabled \
      TestDialogEscapeClosesAndReturnsFocusToTheOpener
    run_selected_tests desktop ./apps/ui/chat \
      TestNativeComposerRequiresExplicitSend \
      TestNativeHistoryVirtualizationAndReadingAnchor \
      TestNativeStopAndTerminalMarkdown
    run_selected_tests desktop ./apps/ui/modules TestNativeModulesAndRawFallback
    run_selected_tests desktop ./apps/direct/desktop TestDiagnosticActionsUseActualNativeComposerAndCallbacks
    run_selected_tests desktop ./apps/hub/desktop \
      TestWorkspaceWelcomeIsColdAndSuggestionsEditDraft \
      TestWorkspaceWelcomeUsesCanonicalHeadingGhostAndInsets \
      TestWorkspaceEnterOnBlankOrBlockedDraftSendsNothingAndKeepsDraft
    ;;
  test)
    run_desktop_tests "$@"
    ;;
  full)
    run_desktop_tests ./...
    go vet -mod=readonly -tags desktop ./...
    go mod verify
    python3 -B -m unittest discover -s tools/qa -p 'test_*.py'
    ;;
  smoke)
    run_tests 6m -tags desktop,smoke ./cmd/alva-hub-desktop
    ;;
  screenshots)
    run_screenshots
    ;;
esac
