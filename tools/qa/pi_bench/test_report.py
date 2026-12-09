import copy
import json
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.error import HTTPError
from urllib.request import Request, urlopen
from pathlib import Path
import tempfile
import unittest

from fixtures import HERE, SUITES
from report import gate, summarize, usage
from meter import meter
from token_budget import TokenBudget
from run import digest_tests, protected_files_changed
from terminal_report import compare


class AcceptanceTests(unittest.TestCase):
    def test_relay_counts_actual_receipt_and_preserves_original_cap(self):
        received = []
        class Provider(BaseHTTPRequestHandler):
            def do_POST(self):
                received.append(json.loads(self.rfile.read(int(self.headers['Content-Length']))))
                self.send_response(200)
                self.send_header('Content-Type', 'text/event-stream')
                self.end_headers()
                self.wfile.write(b'data: {"usage":{"prompt_tokens":11,"completion_tokens":3}}\n\ndata: [DONE]\n\n')

            def log_message(self, *args):
                pass

        with HTTPServer(('127.0.0.1', 0), Provider) as server:
            thread = threading.Thread(target=server.handle_request)
            thread.start()
            budget = TokenBudget(14)
            with meter(f'http://127.0.0.1:{server.server_port}/up', 'fixture', 'test', 32, budget) as (port, key, calls):
                req = Request(f'http://127.0.0.1:{port}/v1/chat/completions',
                              json.dumps(dict(model='fixture', stream=True, max_tokens=16)).encode(),
                              headers={'Authorization': 'Bearer ' + key})
                with urlopen(req, timeout=5) as result:
                    self.assertIn(b'[DONE]', result.read())
                for _ in range(2):
                    with self.assertRaises(HTTPError) as rejected:
                        urlopen(req, timeout=5)
                    self.assertEqual(rejected.exception.code, 403)
                self.assertEqual(len(calls), 1)
                self.assertTrue(budget.blocked)
                self.assertEqual(budget.evidence(), dict(reason='token_limit', known_tokens=14, limit=14))
            thread.join()
        self.assertEqual(received[0]['max_tokens'], 32)
        self.assertTrue(received[0]['stream_options']['include_usage'])
        self.assertEqual(calls[0]['requested_output_cap'], 16)
        self.assertEqual(usage(calls)['input'], 11)

    def test_missing_receipt_stops_only_when_another_request_is_attempted(self):
        budget = TokenBudget(20)
        budget.settle({'status': 429})
        self.assertTrue(budget.admit())
        budget.settle({'status': 200})
        self.assertFalse(budget.blocked)
        self.assertFalse(budget.admit())
        self.assertEqual(budget.reason, 'usage_unknown')

    def test_queue_accepts_new_tests_and_protects_originals(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            tests = work / 'tests'
            tests.mkdir()
            existing = tests / 'test_original.py'
            existing.write_text('original')
            original = digest_tests(work)
            (tests / 'test_new.py').write_text('added')
            self.assertFalse(protected_files_changed('durable-job-queue', original, work))
            self.assertTrue(protected_files_changed('p09-task-01', original, work))
            existing.write_text('changed')
            self.assertTrue(protected_files_changed('durable-job-queue', original, work))

    def test_rate_limit_retry_evidence(self):
        replies = iter((429, 200))

        class Provider(BaseHTTPRequestHandler):
            def do_POST(self):
                self.rfile.read(int(self.headers['Content-Length']))
                status = next(replies)
                self.send_response(status)
                self.send_header('Content-Type', 'text/event-stream' if status == 200 else 'application/json')
                if status == 429:
                    self.send_header('Retry-After', '2')
                self.end_headers()
                if status == 200:
                    self.wfile.write(b'data: {"error":{"message":"Rate limit exceeded. Please try again later."}}\n\n')

            def log_message(self, *args):
                pass

        with HTTPServer(('127.0.0.1', 0), Provider) as server:
            worker = threading.Thread(target=server.serve_forever)
            worker.start()
            try:
                with meter(f'http://127.0.0.1:{server.server_port}', 'fixture', 'test') as (port, key, calls):
                    req = Request(f'http://127.0.0.1:{port}/v1/chat/completions',
                                  b'{"model":"fixture","stream":true}',
                                  headers={'Authorization': 'Bearer ' + key})
                    with self.assertRaises(HTTPError) as error:
                        urlopen(req, timeout=5)
                    with error.exception as response:
                        self.assertEqual(response.headers['Retry-After'], '2')
                    with urlopen(req, timeout=5) as response:
                        response.read()
            finally:
                server.shutdown()
                worker.join()
        self.assertEqual([r['same_as_previous'] for r in calls], [False, True])
        self.assertEqual(calls[0]['status'], 429)
        self.assertEqual(calls[1]['stream_error'], 'rate_limit')

    def test_stream_errors_survive_relay_without_saving_provider_text(self):
        message = 'empty reply; whole output spent on reasoning; private provider detail'
        frames = [
            {'choices': [{'finish_reason': 'length'}]},
            {'error': {'message': message}},
        ]
        body = b''.join(b'data: ' + json.dumps(event).encode() + b'\n\n' for event in frames)

        class Provider(BaseHTTPRequestHandler):
            def do_POST(self):
                self.rfile.read(int(self.headers['Content-Length']))
                self.send_response(200)
                self.send_header('Content-Type', 'text/event-stream')
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        with HTTPServer(('127.0.0.1', 0), Provider) as server:
            worker = threading.Thread(target=server.handle_request)
            worker.start()
            with meter(f'http://127.0.0.1:{server.server_port}', 'fixture', 'test') as (port, key, calls):
                req = Request(f'http://127.0.0.1:{port}/v1/chat/completions',
                              b'{"model":"fixture","stream":true}',
                              headers={'Authorization': 'Bearer ' + key})
                with urlopen(req, timeout=5) as result:
                    self.assertEqual(result.read(), body)
            worker.join()
        self.assertTrue(calls[0]['finish_length'])
        self.assertEqual(calls[0]['stream_error'], 'reasoning_output_limit')
        self.assertIsNone(calls[0]['usage'])
        self.assertNotIn('private provider detail', json.dumps(calls))

    def test_public_baseline_denominators(self):
        totals = {key: (len(s['passes']), sum(s['passes'].values()), s['trials'])
                  for key, s in SUITES.items()}
        self.assertEqual(totals, {
            'terminal-bench-2.0': (89, 213, 5), 'frontier-v1': (30, 18, 1),
            'coding-short': (8, 8, 1), 'coding-medium': (2, 2, 1), 'harness-bench': (10, 18, 3)})
        for suite in SUITES.values():
            self.assertTrue(all(0 <= n <= suite['trials'] for n in suite['passes'].values()))
        lite = json.loads((HERE / 'swe-lite.json').read_text())
        self.assertEqual((len(set(lite['tasks'])), lite['passed']), (300, 274))

    def test_usage_missing_and_subsets(self):
        measured = {'usage': {'prompt_tokens': 17, 'completion_tokens': 5,
                              'prompt_tokens_details': {'cached_tokens': 8}}}
        self.assertEqual(usage([measured]), {'input': 17, 'output': 5, 'cached_input': 8, 'reasoning': None})
        self.assertIsNone(usage([measured, {'usage': None}])['input'])

    def test_gate_requires_both_arms_all_trials_and_receipts(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            meta = {'arms': ['pi', 'alva'], 'suite': 'terminal-regex', 'tasks': ['regex-log'], 'trials': 3}
            (root / 'manifest.json').write_text(json.dumps(meta))
            row = {'task': 'regex-log', 'status': 'pass', 'seconds': 1,
                   'calls': [{'usage': {'prompt_tokens': 1, 'completion_tokens': 2}}]}
            for arm in meta['arms']:
                for i in range(1, 4):
                    dest = root / 'regex-log' / str(i) / arm / 'result.json'
                    dest.parent.mkdir(parents=True)
                    dest.write_text(json.dumps(dict(row, trial=i, arm=arm)))
            self.assertEqual(gate(summarize(root), 0), 'pass')
            self.assertEqual(gate(summarize(root), 0, 1.0), 'pass')
            self.assertEqual(gate(summarize(root), 0, 0.9), 'over-token-budget')
            last = json.loads(dest.read_text())
            last['status'] = 'fail'
            dest.write_text(json.dumps(last))
            self.assertEqual(gate(summarize(root), 0), 'below-baseline')
            last['calls'] = [{'usage': None}]
            dest.write_text(json.dumps(last))
            self.assertEqual(gate(summarize(root), 100), 'inconclusive')
            dest.unlink()
            result = summarize(root)
            self.assertEqual(result['arms']['alva']['planned'], 3)
            self.assertEqual(result['matched_usage']['pairs'], 2)
            self.assertEqual(gate(result, 100), 'inconclusive')

    def test_harbor_overlapping_exceptions_and_duplicate_rewards(self):
        ids = [f'{t}__{i}' for t in SUITES['terminal-bench-2.0']['passes'] for i in range(5)]
        entry = {'reward_stats': {'reward': {'1.0': ids[:2], '0.0': ids[2:-1]}},
                 'exception_stats': {'timeout': ids[-2:]}}
        data = {'stats': {'evals': {'test': entry}}}
        report = compare(data, 'test')
        self.assertEqual((report['recorded'], report['graded'], report['passed']), (445, 444, 2))
        duplicate = copy.deepcopy(data)
        duplicate['stats']['evals']['test']['reward_stats']['reward']['0.0'].append(ids[0])
        with self.assertRaises(ValueError):
            compare(duplicate, 'test')


if __name__ == '__main__':
    unittest.main()
