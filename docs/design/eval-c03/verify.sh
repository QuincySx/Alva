#!/bin/sh
# INPUT: Frozen candidate tree, grading checks, calibration patches
# OUTPUT: Real pass/fail outputs for the baseline, partial repair and reference
# POS: Calibrates C03 in three disposable modules.
set -eu

fixture=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
scratch=$(mktemp -d "${TMPDIR:-/tmp}/alva-c03.XXXXXX")
trap 'rm -rf "$scratch"' EXIT

run_variant() {
    variant=$1
    expected_failures=$2
    workdir="$scratch/$variant"
    mkdir "$workdir"
    cp -R "$fixture/candidate/." "$workdir/"
    cp "$fixture/grader/checks.go.txt" "$workdir/grade_test.go"

    status=0
    (
        cd "$workdir"
        if [ "$variant" != baseline ]; then
            patch -s -p1 < "$fixture/grader/$variant.patch" || exit 2
        fi
        GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
            go test -race -count=1 -v -timeout 20s ./...
    ) > "$scratch/$variant.log" 2>&1 || status=$?

    printf '\n%s\n' "$variant"
    cat "$scratch/$variant.log"
    actual_failures=$(awk '/^--- FAIL: / {print $3}' "$scratch/$variant.log" | LC_ALL=C sort)
    total_tests=$(awk '/^--- (PASS|FAIL): / {total++} END {print total + 0}' "$scratch/$variant.log")
    expected_status=0
    if [ -n "$expected_failures" ]; then
        expected_status=1
    fi
    if [ "$status" -ne "$expected_status" ] || [ "$total_tests" -ne 8 ] || [ "$actual_failures" != "$expected_failures" ]; then
        printf '\n%s did not produce the expected C03 v1 results.\n' "$variant" >&2
        return 1
    fi
}

overlap_failures='TestConcurrentConflictWhileAcknowledgementWaits
TestConcurrentReplayWhileAcknowledgementWaits'
run_variant baseline "$overlap_failures
TestExistingKeyRejectsDifferentPayload
TestLostAcknowledgementRecoversOriginalReceipt"
run_variant partial "$overlap_failures
TestLostAcknowledgementRecoversOriginalReceipt"
run_variant reference ''
