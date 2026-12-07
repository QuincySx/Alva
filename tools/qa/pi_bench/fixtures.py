"""Prepare versioned public fixtures for paired CLI evaluation."""
import concurrent.futures
import hashlib
import json
from pathlib import Path
import subprocess

HERE = Path(__file__).resolve().parent
SUITES = json.loads((HERE / 'baselines.json').read_text())
TASKS = SUITES['harness-bench']['passes']
REV = '5e5e272590eabc902fd5a39d16580ce56b613093'
REPO = 'NaC-L/harness-bench'


def fetch(url):
    return subprocess.check_output(['curl', '--fail', '--silent', '--show-error',
                                    '--retry', '2', '--max-time', '60', url])


def acquire(root, repo, revision, include):
    tree = json.loads(fetch(f'https://api.github.com/repos/{repo}/git/trees/{revision}?recursive=1'))
    if tree['truncated']:
        raise ValueError('incomplete fixture inventory')
    files = []
    for entry in tree['tree']:
        parts = Path(entry['path']).parts
        if (len(parts) >= 3 and include(parts)
                and entry['mode'] in ('100644', '100755') and '..' not in parts):
            files.append(entry)

    def copy(entry):
        name = entry['path']
        path = root / name
        def matches(data):
            return hashlib.sha1(f'blob {len(data)}\0'.encode() + data).hexdigest() == entry['sha']
        if path.exists() and matches(path.read_bytes()):
            return
        data = fetch(f'https://raw.githubusercontent.com/{repo}/{revision}/{name}')
        if not matches(data):
            raise ValueError(f'fixture digest mismatch: {name}')
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)

    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        list(pool.map(copy, files))

def prepare(root):
    acquire(root, REPO, REV, lambda parts: parts[0] == 'tasks' and parts[1] in TASKS)
    for name in TASKS:
        for part in ('prompt.md', 'task.toml', 'repo', 'hidden_tests', 'solution'):
            if not (root / 'tasks' / name / part).exists():
                raise ValueError(f'incomplete fixture: {name}/{part}')

CODING_REV = 'bb237ca33bdab2903d3d4dcdb83820db16974169'


def prepare_coding(root, suite):
    import ast
    import shutil

    repo = 'elvinagam/coding-harness-benchmark'
    short = suite == 'coding-short'
    folders = {'short-suite', 'rate-limiter'} if short else {'durable-job-queue', 'spread-plate'}
    acquire(root, repo, CODING_REV, lambda parts: parts[0] == 'benchmark' and parts[1] in folders)
    runner = ast.parse(fetch(f'https://raw.githubusercontent.com/{repo}/{CODING_REV}/runner/run_suite.py'))
    # Read the original prompt additions as literals without executing the runner.
    funcs = {n.name: n for n in runner.body if isinstance(n, ast.FunctionDef)}
    extra = next(n.value.value for n in ast.walk(funcs['load_p09_prompts']) if isinstance(n, ast.AugAssign))
    suffix = next(n.value.values[-1].value for n in funcs['task_prompt'].body if isinstance(n, ast.Return))
    folder = root / 'benchmark' / 'short-suite'
    prompts = {}
    if short:
        prompts = {t['id']: t['prompt'] for t in json.loads((folder / 'tasks.json').read_text())}
        prompts['p09-task-07'] += extra
    limiter = root / 'benchmark' / 'rate-limiter'
    for task in SUITES[suite]['passes']:
        target = root / 'tasks' / task
        target.mkdir(parents=True, exist_ok=True)
        if task in prompts:
            shutil.copytree(folder / 'toy-repo', target / 'repo', dirs_exist_ok=True)
            checker = folder / 'check_task.py'
            prompt = prompts[task]
        elif not short:
            project = root / 'benchmark' / task
            if (project / 'starter').is_dir():
                shutil.copytree(project / 'starter', target / 'repo', dirs_exist_ok=True)
            else:
                (target / 'repo').mkdir(exist_ok=True)
            checker = next(project.glob('verify_*.py'))
            prompt = (project / 'task.md').read_text()
        else:
            (target / 'repo').mkdir(exist_ok=True)
            checker = limiter / 'verify_task08.py'
            prompt = (limiter / 'task.md').read_text()
        (target / 'prompt.md').write_text(prompt + suffix)
        shutil.copyfile(checker, target / 'checker.py')

TERMINAL_REV = '69671fbaac6d67a7ef0dfec016cc38a64ef7a77c'


TERMINAL_TASKS = {'terminal-regex': 'regex-log', 'terminal-cancel': 'cancel-async-tasks'}


def prepare_terminal(root, task):
    base = f'https://raw.githubusercontent.com/laude-institute/terminal-bench-2/{TERMINAL_REV}/{task}'
    target = root / 'tasks' / task
    (target / 'repo').mkdir(parents=True, exist_ok=True)
    for src, dst in [('instruction.md', 'prompt.md'), ('tests/test_outputs.py', 'test_outputs.py'),
                     ('task.toml', 'task.toml')]:
        (target / dst).write_bytes(fetch(f'{base}/{src}'))
    if task == 'cancel-async-tasks':
        (target / 'test.py').write_bytes(fetch(f'{base}/tests/test.py'))


def fingerprint(directory):
    digest = hashlib.sha256()
    for path in sorted(directory.rglob('*')):
        if path.is_symlink():
            raise ValueError(f'fixture contains a symlink: {path}')
        if path.is_file():
            digest.update(path.relative_to(directory).as_posix().encode() + b'\0')
            digest.update(hashlib.sha256(path.read_bytes()).digest())
    return digest.hexdigest()
