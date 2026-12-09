"""Summarize a predeclared paired matrix, retaining missing and failed attempts."""
import argparse
from collections import Counter
import json
from pathlib import Path
import re
from statistics import median

from fixtures import SUITES, TERMINAL_TASKS


def usage(calls):
    fields = {'input': [], 'output': [], 'cached_input': [], 'reasoning': []}
    for call in calls:
        data = call.get('usage') or {}
        fields['input'].append(data.get('prompt_tokens'))
        fields['output'].append(data.get('completion_tokens'))
        fields['cached_input'].append((data.get('prompt_tokens_details') or {}).get('cached_tokens'))
        fields['reasoning'].append((data.get('completion_tokens_details') or {}).get('reasoning_tokens'))
    return {k: sum(v) if v and all(type(x) is int and x >= 0 for x in v) else None
            for k, v in fields.items()}


def node_checks(log):
    if not log.is_file():
        return None
    totals = dict(re.findall(r'^# (pass|tests) (\d+)$', log.read_text(errors='replace'), re.MULTILINE))
    if set(totals) == {'pass', 'tests'}:
        return {'passed': int(totals['pass']), 'total': int(totals['tests'])}
    return None


def summarize(folder):
    meta = json.loads((folder / 'manifest.json').read_text())
    if meta['arms'] != ['pi', 'alva']:
        raise ValueError('paired live run required')
    suite = meta['suite']
    baseline = SUITES['terminal-bench-2.0' if suite in TERMINAL_TASKS else suite]
    tasks = meta['tasks']
    if not tasks or len(tasks) != len(set(tasks)) or set(tasks) - baseline['passes'].keys():
        raise ValueError('invalid tasks in manifest')
    n = meta['trials']
    if type(n) is not int or n < 1:
        raise ValueError('invalid trial count')
    summary = {'manifest': meta, 'arms': {}, 'by_task': {}, 'historical_model': baseline['model']}
    paired = Counter()
    rows = {}
    for arm in meta['arms']:
        counts = Counter()
        times = []
        receipts = []
        known_input = known_output = calls_with_usage = 0
        total_cells_with_usage = 0
        calls = 0
        for task in tasks:
            task_summary = summary['by_task'].setdefault(task, {
                'historical_pi': [baseline['passes'][task], baseline['trials']]})
            attempts = []
            for trial in range(1, n + 1):
                path = folder / task / str(trial) / arm / 'result.json'
                if path.exists():
                    r = json.loads(path.read_text())
                    if (r['task'], r['trial'], r['arm']) != (task, trial, arm):
                        raise ValueError(f'record identity mismatch: {path}')
                    status = r['status']
                    if status not in ('pass', 'fail', 'modified-protected-files', 'timeout', 'error', 'budget_stopped'):
                        raise ValueError(f'unknown status: {status}')
                    measurement = usage(r['calls'])
                    calls += len(r['calls'])
                    receipts.append(measurement)
                    for call in r['calls']:
                        counted = usage([call])
                        if counted['input'] is not None and counted['output'] is not None:
                            calls_with_usage += 1
                            known_input += counted['input']
                            known_output += counted['output']
                    if all(measurement[k] is not None for k in ('input', 'output')):
                        total_cells_with_usage += 1
                    if r['seconds'] is not None:
                        times.append(r['seconds'])
                else:
                    status = 'missing'
                    measurement = None
                attempt = {'trial': trial, 'status': status, 'tokens': measurement}
                if status == 'budget_stopped':
                    attempt['budget_stop'] = r['budget_stop']
                    attempt['artifact_status'] = r.get('artifact_status')
                if suite == 'harness-bench' and status in ('pass', 'fail'):
                    attempt['checks'] = node_checks(path.with_name('grader.log'))
                attempts.append(attempt)
                rows[(task, trial, arm)] = status
                counts[status] += 1
            task_summary[arm] = attempts
        planned = len(tasks) * n
        passed = counts['pass']
        tokens = {k: sum(r[k] for r in receipts)
                  if len(receipts) == planned and all(r[k] is not None for r in receipts) else None
                  for k in ('input', 'output', 'cached_input', 'reasoning')}
        total = tokens['input'] + tokens['output'] if total_cells_with_usage == planned else None
        summary['arms'][arm] = {
            'planned': planned, 'recorded': planned - counts['missing'], 'passed': passed,
            'graded': passed + counts['fail'] + counts['modified-protected-files'],
            'pass_pct_of_planned': round(100 * passed / planned, 2), 'statuses': dict(counts),
            'provider_calls': calls, 'calls_with_usage': calls_with_usage,
            'known_input_tokens': known_input, 'known_output_tokens': known_output,
            'trials_with_complete_usage': total_cells_with_usage,
            'tokens': tokens, 'total_tokens': total,
            'tokens_per_pass': round(total / passed, 1) if total is not None and passed else None,
            'median_agent_seconds': median(times) if times else None}
    for task in tasks:
        for trial in range(1, n + 1):
            pi, alva = (rows[task, trial, arm] for arm in ('pi', 'alva'))
            if pi in ('missing', 'error') or alva in ('missing', 'error'):
                paired['incomplete_or_error'] += 1
            elif pi == 'pass' and alva == 'pass':
                paired['both_pass'] += 1
            elif alva == 'pass':
                paired['alva_only'] += 1
            elif pi == 'pass':
                paired['pi_only'] += 1
            else:
                paired['neither_pass'] += 1
    matched_tokens = {'pi': 0, 'alva': 0}
    matched_trials = 0
    for task in tasks:
        entries = summary['by_task'][task]
        for pi, alva in zip(entries['pi'], entries['alva'], strict=True):
            pair = [pi['tokens'], alva['tokens']]
            if all(t and t['input'] is not None and t['output'] is not None for t in pair):
                matched_trials += 1
                for arm, t in zip(('pi', 'alva'), pair, strict=True):
                    matched_tokens[arm] += t['input'] + t['output']
    summary['matched_usage'] = {'pairs': matched_trials, 'total_tokens': matched_tokens if matched_trials else None}
    summary['paired'] = dict(paired)
    return summary


def gate(summary, margin, max_token_ratio=None):
    meta = summary['manifest']
    if any(a['statuses'].get('budget_stopped') for a in summary['arms'].values()):
        return 'inconclusive'
    expected = {TERMINAL_TASKS[meta['suite']]} if meta['suite'] in TERMINAL_TASKS else set(SUITES[meta['suite']]['passes'])
    if set(meta['tasks']) != expected or meta['trials'] < 3:
        return 'inconclusive'
    for arm in summary['arms'].values():
        if arm['trials_with_complete_usage'] != arm['planned'] or arm['statuses'].get('error'):
            return 'inconclusive'
    pi, alva = (summary['arms'][k] for k in ('pi', 'alva'))
    delta = 100 * (pi['passed'] - alva['passed']) / pi['planned']
    if delta > margin:
        return 'below-baseline'
    if max_token_ratio is not None:
        if not pi['passed'] or not alva['passed'] or not pi['total_tokens']:
            return 'inconclusive'
        ratio = (alva['total_tokens'] * pi['passed']) / (pi['total_tokens'] * alva['passed'])
        if ratio > max_token_ratio:
            return 'over-token-budget'
    return 'pass'


if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('directory', type=Path)
    p.add_argument('--gate', action='store_true')
    p.add_argument('--margin-pp', type=float, default=0)
    p.add_argument('--max-token-ratio', type=float, help='maximum allowed Alva/Pi tokens per pass')
    a = p.parse_args()
    if a.max_token_ratio is not None and not 0 < a.max_token_ratio < float('inf'):
        p.error('token ratio must be positive and finite')
    if not 0 <= a.margin_pp <= 100:
        p.error('margin must be 0..100 percentage points')
    summary = summarize(a.directory)
    summary['gate'] = gate(summary, a.margin_pp, a.max_token_ratio)
    summary['margin_pp'] = a.margin_pp
    summary['max_token_ratio'] = a.max_token_ratio
    print(json.dumps(summary, indent=2))
    raise SystemExit(int(a.gate and summary['gate'] != 'pass'))
