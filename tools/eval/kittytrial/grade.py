# INPUT: A completed kitty trial, its exact answer artifact, vendored verifier, and local pilot route.
# OUTPUT: Unmodified local verifier reports, request receipts, and a graded trial if the verdict sealed.
# POS: Runs the offline verifier apart from the candidate and relays only the configured local judge calls.
"""Run pinned SWE-Atlas kitty tests in an isolated verifier with a local pilot judge."""

import argparse
import hashlib
import http.client
import http.server
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
from urllib.parse import urlsplit
import uuid

TASK = "qa-6905333b74f22949d97ba9e3"
TESTS = Path("docs/benchmarks/swe-atlas/data/qa") / TASK / "tests"
IMAGE = (
    "ghcr.io/scaleapi/swe-atlas-v1.1:qa-6905333b74f22949d97ba9e3-815df1e-v1.01.99"
    "@sha256:e99ced1f496ee8efa04c9d09d640108df1b21f3026da0474db8860b13ad20689"
)
RELAY_SCRIPT = "/tmp/_harbor_litellm_relay_18543.py"
QUEUE = Path("/tmp/kitty-verifier-queue")
MAX_POST = 128 * 1024
MAX_REPLY = 512 * 1024
DEADLINE = 240


class Handler(http.server.BaseHTTPRequestHandler):
    """Bridge the verifier's loopback HTTP to the isolated Docker exec queue."""

    def log_message(self, *_args):
        pass

    def do_POST(self):
        size = int(self.headers.get("Content-Length", "0"))
        if self.path != "/v1/chat/completions" or not 0 < size <= MAX_POST:
            self.send_error(400)
            return
        token = uuid.uuid4().hex
        request_path = QUEUE / f"{token}.request"
        message = QUEUE / f"{token}.tmp"
        message.write_bytes(self.rfile.read(size))
        message.replace(request_path)
        status_file = QUEUE / f"{token}.status"
        reply_file = QUEUE / f"{token}.response"
        until = time.monotonic() + 50
        try:
            while not status_file.exists() and time.monotonic() < until:
                time.sleep(0.1)
            if not status_file.exists():
                self.send_error(504)
                return
            status = int(status_file.read_text())
            reply = reply_file.read_bytes()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(reply)))
            self.end_headers()
            self.wfile.write(reply)
        finally:
            for path in (request_path, reply_file, status_file):
                path.unlink(missing_ok=True)


def serve():
    QUEUE.mkdir(mode=0o700)
    http.server.HTTPServer(("127.0.0.1", 18543), Handler).serve_forever()


def docker(*args, input_bytes=None, timeout=20):
    return subprocess.run(
        ["docker", *args],
        input=input_bytes,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        check=True,
        timeout=timeout,
    ).stdout


def forward(data, endpoint, model, timeout):
    request = json.loads(data)
    if not isinstance(request, dict) or request.get("model") != model:
        return 400, b'{"error":"Only the selected local pilot judge is available"}'
    connect = http.client.HTTPSConnection if endpoint.scheme == "https" else http.client.HTTPConnection
    connection = connect(endpoint.hostname, endpoint.port, timeout=timeout)
    try:
        connection.request(
            "POST", endpoint.path, body=data,
            headers={"Content-Type": "application/json"},
        )
        response = connection.getresponse()
        body = response.read(MAX_REPLY + 1)
        if len(body) > MAX_REPLY:
            return 502, b'{"error":"Judge response exceeds the relay limit"}'
        return response.status, body
    except (OSError, http.client.HTTPException):
        return 502, b'{"error":"Local pilot judge did not respond"}'
    finally:
        connection.close()


def relay_requests(container, grader, deadline, receipts, endpoint, model):
    count = 0
    while grader.poll() is None and time.monotonic() < deadline:
        try:
            files = docker(
                "exec", container, "find", str(QUEUE), "-type", "f",
                "-name", "*.request", "-printf", "%f\n", timeout=10,
            ).decode().splitlines()
        except subprocess.CalledProcessError:
            # The upstream prepare/seal sweep may catch a queue poll already in flight.
            time.sleep(0.2)
            continue
        for name in files:
            if not re.fullmatch(r"[0-9a-f]{32}\.request", name):
                continue
            if count == 40 or time.monotonic() >= deadline:
                return
            request = docker("exec", container, "/bin/cat", f"{QUEUE}/{name}", timeout=10)
            count += 1
            started = time.monotonic()
            if len(request) > MAX_POST:
                status, body = 400, b'{"error":"Judge request exceeds the relay limit"}'
            else:
                status, body = forward(request, endpoint, model, min(40, max(1, deadline - started)))
            receipts.write(json.dumps({
                "request": count,
                "http_status": status,
                "duration_ms": int((time.monotonic() - started) * 1000),
            }) + "\n")
            receipts.flush()
            base = name.removesuffix(".request")
            docker(
                "exec", "-i", container, "/bin/bash", "-c",
                'set -e; cat > "$1.response"; printf "%s" "$2" > "$1.status.tmp"; mv "$1.status.tmp" "$1.status"',
                "relay", f"{QUEUE}/{base}", str(status), input_bytes=body, timeout=10,
            )
            docker("exec", container, "/bin/rm", "-f", f"{QUEUE}/{name}", timeout=10)
        time.sleep(0.2)


def validate_answer(run_dir, allow_captured_answer):
    report = json.loads((run_dir / "trial.json").read_text())
    answer = (run_dir / "answer.txt").read_bytes()
    usable_run = report.get("status") == "completed" or (
        allow_captured_answer and report.get("run_error") == "maximum agent iterations reached"
    )
    if (
        not usable_run
        or report.get("task_id") != TASK
        or not 0 < len(answer) <= 65536
        or hashlib.sha256(answer).hexdigest() != report.get("answer_sha256")
        or answer.decode() != report.get("answer")
        or not answer.startswith(b"<<FINAL_ANSWER>>\n")
        or not answer.rstrip(b"\n").endswith(b"\n<<FINAL_ANSWER>>")
        or answer.count(b"<<FINAL_ANSWER>>") != 2
    ):
        raise ValueError("Answer artifact should belong to a completed pilot and match its recorded digest")
    rubrics = hashlib.sha256((TESTS / "rubrics.json").read_bytes()).hexdigest()
    if rubrics != report.get("rubrics_sha256"):
        raise ValueError("Pinned verifier rubric digest does not match")
    return report


def grade(run_dir, endpoint, model, allow_captured_answer):
    report = validate_answer(run_dir, allow_captured_answer)
    output = run_dir / "verifier"
    output.mkdir(mode=0o700)
    container = docker(
        "run", "--detach", "--rm", "--pull", "never", "--platform", "linux/amd64", "--network", "none",
        "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
        "--cpus", "4", "--memory", "8g", "--pids-limit", "256",
        "--entrypoint", "/bin/sleep", IMAGE, "300",
        timeout=30,
    ).decode().strip()
    relay = grader = None
    try:
        docker("exec", container, "/bin/mkdir", "-p", "/tests", "/logs/agent", "/logs/verifier")
        docker("cp", str(TESTS) + "/.", f"{container}:/tests")
        docker(
            "exec", "-i", container, "/bin/sh", "-c", "umask 077; cat > /logs/agent/answer.txt",
            input_bytes=report["answer"].encode(),
        )
        docker("cp", str(Path(__file__).resolve()), f"{container}:{RELAY_SCRIPT}")
        relay = subprocess.Popen(
            ["docker", "exec", container, "/usr/bin/python3", "-I", "-S", "-B", RELAY_SCRIPT, "--serve"],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
        for _ in range(20):
            try:
                docker("exec", container, "/usr/bin/test", "-d", str(QUEUE))
                break
            except subprocess.CalledProcessError:
                time.sleep(0.1)
        else:
            raise RuntimeError("Verifier relay did not start")
        with (output / "verifier.log").open("xb") as log, (output / "judge-requests.jsonl").open("x") as receipts:
            grader = subprocess.Popen(
                [
                    "docker", "exec",
                    "-e", f"JUDGE_MODEL={model}",
                    "-e", "JUDGE_VOTES=1",
                    "-e", "JUDGE_API_DIALECT=openai-chat",
                    "-e", "JUDGE_REASONING_EFFORT=model default",
                    "-e", "JUDGE_API_KEY=local-placeholder",
                    "-e", "JUDGE_BASE_URL=http://127.0.0.1:18543/v1",
                    container, "/bin/bash", "/tests/test.sh",
                ],
                stdout=log, stderr=subprocess.STDOUT,
            )
            deadline = time.monotonic() + DEADLINE
            relay_requests(container, grader, deadline, receipts, endpoint, model)
            if grader.poll() != 0:
                raise RuntimeError("Verifier exited with an error or hit the pilot request/time budget")
        docker("cp", f"{container}:/logs/verifier/.", str(output))
        evaluation = json.loads((output / "evaluation_results.json").read_text())
        integrity = json.loads((output / "integrity.json").read_text())
        seal = integrity["seal"]
        if seal["grader_exit_code"] != 0 or seal["problem"] is not None:
            raise RuntimeError("Upstream verifier integrity seal was unusable")
        if evaluation["error"] or evaluation["judge"]["model"] != model or evaluation["judge"]["votes"] != 1:
            raise RuntimeError("Upstream verifier did not produce a usable local judge result")
        rubrics = evaluation["rubrics"]
        if rubrics["num_unrated"] or rubrics["not_graded"] or rubrics["judge_unusable"]:
            raise RuntimeError("The local judge did not rate every criterion")
        if integrity["track"] != "qa" or integrity["run_id"] != evaluation["verifier_run_id"]:
            raise RuntimeError("Upstream verifier seal does not match the report")
        report.pop("grading_unavailable", None)
        report["grading"] = {
            "source": "local-upstream-verifier",
            "scope": "captured-answer-artifact",
            "run_id": report["run_id"],
            "answer_sha256": report["answer_sha256"],
            "evaluation_results": evaluation,
            "integrity": integrity,
        }
        generated = run_dir / "graded-trial.json"
        with generated.open("x") as file:
            file.write(json.dumps(report, indent=2, ensure_ascii=False) + "\n")
        return generated
    finally:
        docker("rm", "-f", "--volumes", container)
        for process in (grader, relay):
            if process is not None:
                process.wait(timeout=10)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--serve", action="store_true", help=argparse.SUPPRESS)
    parser.add_argument("run_dir", nargs="?", type=Path)
    parser.add_argument("--endpoint", help="full numeric-loopback judge Chat Completions endpoint")
    parser.add_argument("--model", help="explicit local judge model ID")
    parser.add_argument(
        "--allow-captured-answer", action="store_true",
        help="grade the captured tagged answer after iteration exhaustion and retain the failed run status",
    )
    args = parser.parse_args()
    if args.serve:
        serve()
    elif args.run_dir and args.endpoint and args.model:
        endpoint = urlsplit(args.endpoint)
        if (
            endpoint.scheme not in ("http", "https")
            or endpoint.hostname not in ("127.0.0.1", "::1")
            or endpoint.username is not None
            or endpoint.query
            or endpoint.fragment
            or not endpoint.path.endswith("/chat/completions")
        ):
            parser.error("--endpoint must be a full numeric-loopback Chat Completions URL")
        try:
            print(grade(args.run_dir, endpoint, args.model, args.allow_captured_answer))
        except (OSError, RuntimeError, ValueError, KeyError, subprocess.SubprocessError) as error:
            print(f"Pilot grading unavailable: {error}", file=sys.stderr)
            raise SystemExit(1) from error
    else:
        parser.error("run_dir, --endpoint and --model are required")


if __name__ == "__main__":
    main()
