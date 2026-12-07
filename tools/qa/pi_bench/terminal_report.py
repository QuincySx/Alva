"""Compare a Harbor Terminal-Bench 2.0 result.json to Pi's published first run."""
import argparse
from collections import Counter
import json
from pathlib import Path

from fixtures import SUITES


def compare(data, evaluation):
    baseline = SUITES['terminal-bench-2.0']
    tasks = baseline['passes']
    entry = data['stats']['evals'][evaluation]
    rewards = entry['reward_stats']['reward']
    if set(rewards) - {'0.0', '1.0'}:
        raise ValueError('expected binary reward')
    wins, losses = [rewards.get(k, []) for k in ('1.0', '0.0')]
    graded = set(wins + losses)
    if len(graded) != len(wins) + len(losses):
        raise ValueError('duplicate trial reward')
    exceptions = set().union(*entry.get('exception_stats', {}).values())
    all_ids = graded | exceptions
    counts = Counter(x.rsplit('__', 1)[0] for x in all_ids)
    if set(counts) - tasks.keys() or max(counts.values(), default=0) > baseline['trials']:
        raise ValueError('unexpected task or repeat count')
    per_task = Counter(x.rsplit('__', 1)[0] for x in wins)
    planned = len(tasks) * baseline['trials']
    return {'evaluation': evaluation, 'suite': 'terminal-bench-2.0', 'planned': planned,
            'recorded': len(all_ids), 'graded': len(graded), 'exception_trials': len(exceptions),
            'passed': len(wins), 'full_coverage': len(all_ids) == planned,
            'pass_pct_of_planned': 100 * len(wins) / planned,
            'tokens': None, 'historical_pi_passed': sum(tasks.values()),
            'tasks': {k: {'recorded': counts[k], 'passes': per_task[k], 'pi_passes': v}
                      for k, v in tasks.items()}}


if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('result', type=Path)
    p.add_argument('--evaluation', required=True, help='exact Harbor evaluation key')
    args = p.parse_args()
    report = compare(json.loads(args.result.read_text()), args.evaluation)
    print(json.dumps(report, indent=2))
    raise SystemExit(int(not report['full_coverage']))
