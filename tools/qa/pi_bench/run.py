"""Run paired engineering tasks against an explicit OpenAI-compatible route."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import tomllib
import uuid

from fixtures import (CODING_REV, HERE, REV, SUITES, TERMINAL_REV, TERMINAL_TASKS, fingerprint,
                      prepare, prepare_terminal, prepare_coding)
from meter import meter
from token_budget import TokenBudget

IMAGE = 'node@sha256:4e5e4d771c83a7427bf92fa7706b43a3bb0e0374ff2583319a4af2e46e05e694'


def docker(options, command, timeout, output, image=IMAGE):
    name = 'alva-bench-' + uuid.uuid4().hex
    args = ['docker', 'run', '--rm', '--name', name, '--cap-drop=ALL',
            '--security-opt=no-new-privileges', '--pids-limit=128', '--memory=1g',
            '--cpus=2', '--read-only', '--tmpfs', '/tmp:rw,nosuid,size=128m',
            '-w', '/work', *options, image, *command]
    try:
        with output.open('wb') as log:
            return subprocess.run(args, stdout=log, stderr=subprocess.STDOUT, timeout=timeout).returncode
    finally:
        subprocess.run(['docker', 'rm', '-f', name], capture_output=True)


def digest_tests(root):
    paths = [root / 'package.json', *(root / 'test').rglob('*'), *(root / 'tests').rglob('*')]
    return {p.relative_to(root): hashlib.sha256(p.read_bytes()).hexdigest()
            for p in paths if p.is_file() and not p.is_symlink()}


def protected_files_changed(task, original, work):
    current = digest_tests(work)
    if task == 'durable-job-queue':
        # The upstream prompt explicitly requests new tests alongside the original suite.
        return any(current.get(path) != digest for path, digest in original.items())
    return current != original


def run_trial(args, task, arm, trial):
    source = args.fixtures / 'tasks' / task
    coding = args.suite in ('coding-short', 'coding-medium')
    terminal = args.suite in TERMINAL_TASKS
    workspace = '/app' if terminal else '/work'
    spec = {'timeout_sec': 1800 if args.suite == 'coding-medium' else 900} if coding else tomllib.loads((source / 'task.toml').read_text())
    if terminal:
        spec = {'timeout_sec': spec['agent']['timeout_sec'], 'check_timeout_sec': spec['verifier']['timeout_sec']}
    out = args.out / task / str(trial) / arm
    out.mkdir(parents=True)
    record = dict(task=task, trial=trial, arm=arm, status='error', calls=[], seconds=None)
    try:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            work = root / 'repo'
            shutil.copytree(source / 'repo', work)
            options = ['-w', workspace, '-v', f'{work}:{workspace}']
            original = digest_tests(work)
            if arm == 'reference':
                shutil.copytree(source / 'solution', work, dirs_exist_ok=True)
            elif arm != 'starter':
                budget = TokenBudget(args.trial_token_limit) if args.trial_token_limit else None
                with meter(args.endpoint, args.model, args.key, args.output_cap, budget) as (port, token, calls):
                    base = f'http://host.docker.internal:{port}/v1'
                    prompt = (source / 'prompt.md').read_text()
                    config = root / 'config'
                    config.mkdir()
                    options.extend(['-v', f'{config}:/config:ro', '-e', 'HOME=/tmp'])
                    if arm == 'alva':
                        (config / 'key').write_text(token)
                        (config / 'key').chmod(0o600)
                        options.extend(['-v', f'{args.alva}:/alva:ro'])
                        command = ['/alva', '--live', '--endpoint', base + '/chat/completions',
                                   '--model', args.model, '--api-key-file', '/config/key',
                                   '--run-timeout', f"{spec['timeout_sec']}s",
                                   '--workspace', workspace, '--permission-mode', 'accept_edits',
                                   '--prompt', prompt]
                    else:
                        (config / 'models.json').write_text(json.dumps({'providers': {'bench': {
                            'baseUrl': base, 'api': 'openai-completions', 'apiKey': token,
                            'models': [{'id': args.model, 'name': args.model}]}}}))
                        options.extend(['-v', f'{args.pi_modules}:/opt/pi/node_modules:ro',
                                        '-e', 'PI_CODING_AGENT_DIR=/tmp/pi', '-e', 'PI_OFFLINE=1'])
                        command = ['sh', '-ec', 'mkdir -p /tmp/pi; cp /config/models.json /tmp/pi/; exec node /opt/pi/node_modules/@earendil-works/pi-coding-agent/dist/cli.js "$@"',
                                   'pi', '--provider', 'bench', '--model', args.model, '--print',
                                   '--no-session', '--no-context-files', '--no-mcp', '--no-skills',
                                   '--no-extensions', '--no-prompt-templates', '--tools', 'read,edit,write', prompt]
                    record['calls'] = calls
                    started = time.monotonic()
                    try:
                        code = docker(options, command, spec['timeout_sec'], out / 'agent.log')
                    finally:
                        record['seconds'] = round(time.monotonic() - started, 3)
                        if budget and budget.blocked:
                            record['budget_stop'] = budget.evidence()
                    record['agent_exit'] = code
                    if code and 'budget_stop' not in record:
                        raise RuntimeError(f'agent exit {code}')
            if any(p.is_symlink() for p in work.rglob('*')) or protected_files_changed(task, original, work):
                record['status'] = 'modified-protected-files'
            else:
                mounts = ['--network', 'none', '-w', workspace, '-v', f'{work}:{workspace}:ro']
                if terminal:
                    if task == 'cancel-async-tasks':
                        shutil.copyfile(source / 'test.py', work / 'test.py')
                    checker = (source / 'test_outputs.py').resolve()
                    mounts.extend(['-v', f'{checker}:/tests/test_outputs.py:ro'])
                    command = ['python', '-m', 'pytest', '-p', 'no:cacheprovider', '-q', '/tests/test_outputs.py']
                    image = args.grader_image
                elif coding:
                    checker = (source / 'checker.py').resolve()
                    mounts.extend(['-v', f'{checker}:/checker.py:ro', '-e', 'PYTHONDONTWRITEBYTECODE=1'])
                    command = ['python', '/checker.py']
                    command += ['--task', task, '--repo', '/work'] if task.startswith('p09-') else ['/work']
                    image = args.browser_image if task == 'spread-plate' else args.grader_image
                else:
                    shutil.copytree(source / 'hidden_tests', work / 'test', dirs_exist_ok=True)
                    command = spec['check']
                    if command != ['node', '--test']:
                        raise ValueError('unsupported verifier')
                    image = IMAGE
                code = docker(mounts, command, spec.get('check_timeout_sec', 120), out / 'grader.log', image)
                if code not in (0, 1):
                    raise RuntimeError(f'verifier exit {code}')
                record['status'] = 'pass' if code == 0 else 'fail'
    except subprocess.TimeoutExpired:
        record['status'] = 'timeout'
    except (OSError, RuntimeError, ValueError) as err:
        record['error'] = str(err)
    if 'budget_stop' in record:
        record['artifact_status'] = record['status']
        record['status'] = 'budget_stopped'
    pending = out / 'result.tmp'
    pending.write_text(json.dumps(record, indent=2) + '\n')
    pending.replace(out / 'result.json')
    print(task, trial, arm, record['status'], flush=True)
    return record


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('mode', choices=['list', 'prepare', 'verify', 'run'])
    p.add_argument('--fixtures', type=Path, default=Path('build/qa/pi-bench/fixtures'))
    p.add_argument('--out', type=Path)
    p.add_argument('--suite', choices=['harness-bench', 'coding-short', 'coding-medium', *TERMINAL_TASKS], default='harness-bench')
    p.add_argument('--task', nargs='+')
    p.add_argument('--trials', type=int, default=3)
    p.add_argument('--jobs', type=int, default=2)
    p.add_argument('--endpoint')
    p.add_argument('--model')
    p.add_argument('--trial-token-limit', type=int, help='stop a trial before its next request after cumulative input + output reaches this limit')
    p.add_argument('--output-cap', type=int, help='fixed provider output limit for both agents')
    p.add_argument('--key-file', type=Path)
    p.add_argument('--alva', type=Path)
    p.add_argument('--pi-modules', type=Path)
    args = p.parse_args()
    if args.trial_token_limit is not None and args.trial_token_limit < 1:
        p.error('trial token limit must be positive')
    if args.output_cap is not None and args.output_cap < 1:
        p.error('output cap must be positive')
    if args.mode == 'run' and args.trial_token_limit is None:
        p.error('live comparison requires a predeclared --trial-token-limit')
    if args.mode == 'list':
        for name, suite in SUITES.items():
            print(name, len(suite['passes']), 'tasks;', sum(suite['passes'].values()),
                  '/', len(suite['passes']) * suite['trials'], 'historical Pi passes')
        lite = json.loads((HERE / 'swe-lite.json').read_text())
        print('swe-bench-lite', len(lite['tasks']), 'tasks;', lite['passed'], '/ 300 historical Pi passes')
        return 0
    if args.mode == 'prepare':
        if args.suite in TERMINAL_TASKS:
            prepare_terminal(args.fixtures, TERMINAL_TASKS[args.suite])
        elif args.suite.startswith('coding-'):
            prepare_coding(args.fixtures, args.suite)
        else:
            prepare(args.fixtures)
        return 0
    if not args.out or args.out.exists() or min(args.jobs, args.trials) < 1:
        p.error('supply a new --out directory and positive jobs/trials')
    known = {TERMINAL_TASKS[args.suite]: 1} if args.suite in TERMINAL_TASKS else SUITES[args.suite]['passes']
    tasks = args.task or list(known)
    if set(tasks) - known.keys():
        p.error('unknown task for this suite')
    locks = json.loads((HERE / 'tasks.lock.json').read_text())
    for task in tasks:
        if fingerprint(args.fixtures / 'tasks' / task) != locks[task]:
            p.error(f'fixture fingerprint mismatch: {task}; use a fresh prepared directory')
    if args.suite != 'harness-bench':
        if args.mode == 'verify':
            p.error('reference solutions available for harness-bench only')
        args.grader_image = subprocess.check_output(['docker', 'image', 'inspect', 'alva-pi-bench-pytest:8.4.2', '--format', '{{.Id}}'], text=True).strip()
    if 'spread-plate' in tasks:
        args.browser_image = subprocess.check_output(['docker', 'image', 'inspect', 'alva-pi-bench-browser:1.56.0', '--format', '{{.Id}}'], text=True).strip()
    if len(tasks) != len(set(tasks)):
        p.error('duplicate task')
    if args.mode == 'run':
        if not all((args.endpoint, args.model, args.key_file, args.alva, args.pi_modules)):
            p.error('run requires --endpoint --model --key-file --alva --pi-modules')
        args.key = args.key_file.read_text().strip()
        args.alva = args.alva.resolve(strict=True)
        args.pi_modules = args.pi_modules.resolve(strict=True)
    os.umask(0o077)
    args.out.mkdir(parents=True)
    trials = args.trials if args.mode == 'run' else 1
    arms = ['pi', 'alva'] if args.mode == 'run' else ['starter', 'reference']
    manifest = dict(suite=args.suite, revision={'coding-short': CODING_REV, 'coding-medium': CODING_REV, 'harness-bench': REV}.get(args.suite, TERMINAL_REV), model=args.model, tasks=tasks,
                    arms=arms, trials=trials, image=IMAGE, jobs=args.jobs)
    manifest['trial_token_limit'] = args.trial_token_limit
    manifest['fixed_output_cap'] = args.output_cap
    manifest['fixture_hashes'] = {task: locks[task] for task in tasks}
    if args.mode == 'run':
        if 'spread-plate' in tasks:
            manifest['browser_image'] = args.browser_image
        manifest['grader_image'] = getattr(args, 'grader_image', IMAGE)
        manifest['alva_iteration_budget'] = 'task timeout'
        manifest['alva_sha256'] = hashlib.sha256(args.alva.read_bytes()).hexdigest()
        manifest['pi_version'] = json.loads((args.pi_modules / '@earendil-works/pi-coding-agent/package.json').read_text())['version']
    (args.out / 'manifest.json').write_text(json.dumps(manifest, indent=2) + '\n')
    cases = []
    for trial in range(1, trials + 1):
        for index, task in enumerate(tasks):
            order = arms if (index + trial) % 2 else reversed(arms)
            cases.extend((task, arm, trial) for arm in order)
    with ThreadPoolExecutor(args.jobs) as pool:
        records = list(pool.map(lambda case: run_trial(args, *case), cases))
    if args.mode == 'verify':
        expected = {'reference': 'pass', 'starter': 'fail'}
        return int(any(r['status'] != expected[r['arm']] for r in records))
    return int(any(r['status'] in ('error', 'budget_stopped') for r in records))


if __name__ == '__main__':
    raise SystemExit(main())
