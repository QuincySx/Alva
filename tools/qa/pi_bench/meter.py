"""Per-trial OpenAI Chat relay with usage and retry evidence."""
import contextlib
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import secrets
import threading
from urllib.error import HTTPError
from urllib.request import Request, build_opener, HTTPRedirectHandler, ProxyHandler


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def stream_error_category(error):
    if not isinstance(error, dict):
        return 'other'
    message = str(error.get('message', '')).lower()
    if 'empty reply' in message and 'whole output spent on reasoning' in message:
        return 'reasoning_output_limit'
    labels = (error.get('code'), error.get('type'))
    if ('insufficient_quota' in labels or
            any(term in message for term in ('quota', 'billing', 'credit balance'))):
        return 'other'
    if ('rate_limit_exceeded' in labels or 'rate_limit_error' in labels or
            'rate limit exceeded' in message and 'try again later' in message):
        return 'rate_limit'
    return 'other'


@contextlib.contextmanager
def meter(endpoint, model, key, output_cap=None, budget=None):
    token = secrets.token_hex(24)
    trial_session = 'pi-bench-' + secrets.token_hex(12)
    calls = []
    previous_digest = None
    order_lock = threading.Lock()

    admission_lock = threading.Lock()

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            if (self.path != '/v1/chat/completions' or not hmac.compare_digest(
                    self.headers.get('Authorization', ''), 'Bearer ' + token)):
                self.send_error(403)
                return
            body = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
            if body.get('model') != model:
                self.send_error(400, 'model mismatch')
                return
            if budget is None:
                return self.forward(body)
            with admission_lock:
                if not budget.admit():
                    self.send_error(403, 'Benchmark stopped: ' + budget.reason)
                    return
                prior = len(calls)
                try:
                    self.forward(body)
                finally:
                    if len(calls) > prior:
                        budget.settle(calls[-1])

        def forward(self, body):
            nonlocal previous_digest
            if body.get('stream'):
                body.setdefault('stream_options', {})['include_usage'] = True
            requested_cap = body.get('max_completion_tokens', body.get('max_tokens'))
            if output_cap is not None:
                cap_key = 'max_completion_tokens' if 'max_completion_tokens' in body else 'max_tokens'
                body[cap_key] = output_cap
            settings = {k: body[k] for k in ('max_tokens', 'max_completion_tokens',
                                               'temperature', 'reasoning_effort') if k in body}
            call = {'status': None, 'usage': None, 'settings': settings,
                    'requested_output_cap': requested_cap, 'tool_count': len(body.get('tools', []))}
            encoded = json.dumps(body).encode()
            digest = hashlib.sha256(encoded).digest()
            with order_lock:
                call['same_as_previous'] = digest == previous_digest
                previous_digest = digest
                calls.append(call)
            upstream_headers = {
                'Content-Type': 'application/json',
                'X-Session-ID': self.headers.get('X-Session-ID') or trial_session,
            }
            if key:
                upstream_headers['Authorization'] = 'Bearer ' + key
            if self.headers.get('User-Agent'):
                upstream_headers['User-Agent'] = self.headers.get('User-Agent')
            req = Request(endpoint, encoded, headers=upstream_headers)
            try:
                upstream = build_opener(ProxyHandler({}), NoRedirect()).open(req, timeout=150)
            except HTTPError as err:
                upstream = err
            except OSError:
                self.send_error(502)
                return
            with upstream:
                call['status'] = upstream.status
                self.send_response(upstream.status)
                media = upstream.headers.get('Content-Type', 'application/json')
                self.send_header('Content-Type', media)
                if upstream.status == 429 and upstream.headers.get('Retry-After'):
                    self.send_header('Retry-After', upstream.headers['Retry-After'])
                self.end_headers()
                stream = 'text/event-stream' in media
                for chunk in upstream if stream else [upstream.read()]:
                    payload = chunk[5:].strip() if stream and chunk.startswith(b'data:') else chunk
                    try:
                        event = json.loads(payload)
                        if stream and event.get('error'):
                            # Keep a classification, never the provider's free-form text.
                            call['stream_error'] = stream_error_category(event['error'])
                        choices = event.get('choices')
                        if stream and isinstance(choices, list) and any(
                                isinstance(c, dict) and c.get('finish_reason') == 'length' for c in choices):
                            call['finish_length'] = True
                        usage = event.get('usage')
                        if usage:
                            call['usage'] = {k: usage[k] for k in (
                                'prompt_tokens', 'completion_tokens', 'prompt_tokens_details',
                                'completion_tokens_details') if k in usage}
                    except (ValueError, AttributeError):
                        pass
                    try:
                        self.wfile.write(chunk)
                        self.wfile.flush()
                    except (BrokenPipeError, ConnectionResetError):
                        break

    server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
    server.daemon_threads = False
    worker = threading.Thread(target=server.serve_forever)
    worker.start()
    try:
        yield server.server_port, token, calls
    finally:
        server.shutdown()
        worker.join()
        server.server_close()
