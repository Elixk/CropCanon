"""Unit tests for the allowlisted OpenCode Go loopback relay."""
from __future__ import annotations

import http.client
import json
import tempfile
import threading
import unittest
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

from opencode_relay import (
    DEFAULT_ALLOWED_MODELS,
    RelayState,
    _NoRedirect,
    make_handler,
    sanitize_reasoning_effort,
    sanitize_user_agent,
    usage_allows,
)


class _StubUpstreamHandler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"
    usage_status = 200
    usage_body = {
        "usage": {
            "rolling": {"status": "ok", "percent": 5},
            "weekly": {"status": "ok", "percent": 10},
            "monthly": {"status": "ok", "percent": 2},
        }
    }
    captured = []

    def log_message(self, format, *args):
        return

    def do_GET(self):
        if self.path == "/inference/go/v1/usage":
            data = json.dumps(self.usage_body).encode("utf-8")
            self.send_response(self.usage_status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return
        self.send_response(404)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        raw = self.rfile.read(length)
        body = json.loads(raw.decode("utf-8"))
        self.__class__.captured.append(
            {
                "path": self.path,
                "auth": self.headers.get("Authorization"),
                "ua": self.headers.get("User-Agent"),
                "session": self.headers.get("x-opencode-session"),
                "body": body,
            }
        )
        if body.get("stream"):
            chunks = [
                b'data: {"id":"cmpl-1","choices":[{"index":0,"delta":{"content":"Hello "}}]}\n\n',
                b'data: {"id":"cmpl-1","choices":[{"index":0,"delta":{"content":"CropCanon"},"finish_reason":"stop"}]}\n\n',
                b"data: [DONE]\n\n",
            ]
            payload = b"".join(chunks)
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            for chunk in chunks:
                self.wfile.write(chunk)
                self.wfile.flush()
            return
        resp = {
            "id": "cmpl-2",
            "choices": [
                {
                    "index": 0,
                    "message": {"role": "assistant", "content": "OK"},
                    "finish_reason": "stop",
                }
            ],
        }
        data = json.dumps(resp).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


class OpenCodeRelayTest(unittest.TestCase):
    def setUp(self):
        self.tmpdir = tempfile.TemporaryDirectory()
        self.root = Path(self.tmpdir.name)
        (self.root / "token").write_text("relay-secret-token-64", encoding="utf-8")
        (self.root / "provider.key").write_text("sk-upstream-provider-secret", encoding="utf-8")

        _StubUpstreamHandler.captured = []
        _StubUpstreamHandler.usage_status = 200
        _StubUpstreamHandler.usage_body = {
            "usage": {
                "rolling": {"status": "ok", "percent": 5},
                "weekly": {"status": "ok", "percent": 10},
                "monthly": {"status": "ok", "percent": 2},
            }
        }
        self.upstream = ThreadingHTTPServer(("127.0.0.1", 0), _StubUpstreamHandler)
        self.upstream_port = self.upstream.server_address[1]
        self.upstream_thread = threading.Thread(target=self.upstream.serve_forever, daemon=True)
        self.upstream_thread.start()

        self.state = RelayState(
            root=self.root,
            allowed_models=DEFAULT_ALLOWED_MODELS,
            upstream_base=f"http://127.0.0.1:{self.upstream_port}",
            opener_factory=lambda: urllib.request.build_opener(
                urllib.request.ProxyHandler({}),
                _NoRedirect(),
            ),
            usage_cache_ttl=0.0,
        )
        self.relay = ThreadingHTTPServer(("127.0.0.1", 0), make_handler(self.state))
        self.relay_port = self.relay.server_address[1]
        self.relay_thread = threading.Thread(target=self.relay.serve_forever, daemon=True)
        self.relay_thread.start()

    def tearDown(self):
        self.relay.shutdown()
        self.relay.server_close()
        self.upstream.shutdown()
        self.upstream.server_close()
        self.tmpdir.cleanup()

    def _req(self, method: str, path: str, body=None, headers=None):
        conn = http.client.HTTPConnection("127.0.0.1", self.relay_port, timeout=10)
        hdrs = {"Authorization": "Bearer relay-secret-token-64"}
        if headers:
            hdrs.update(headers)
        data = None
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            hdrs["Content-Type"] = "application/json"
        conn.request(method, path, body=data, headers=hdrs)
        resp = conn.getresponse()
        raw = resp.read()
        conn.close()
        return resp.status, dict(resp.getheaders()), raw

    def test_rejects_missing_or_wrong_token(self):
        status, _, _ = self._req("GET", "/health", headers={"Authorization": "Bearer wrong"})
        self.assertEqual(status, 401)

    def test_health_and_models_allowlist(self):
        status, _, raw = self._req("GET", "/v1/models")
        self.assertEqual(status, 200)
        ids = [m["id"] for m in json.loads(raw)["data"]]
        self.assertEqual(ids, sorted(DEFAULT_ALLOWED_MODELS))

    def test_blocks_non_allowlisted_model(self):
        status, _, _ = self._req(
            "POST",
            "/v1/chat/completions",
            body={"model": "muse-spark-1.3-contributor", "messages": [{"role": "user", "content": "hi"}]},
        )
        self.assertEqual(status, 403)
        self.assertEqual(len(_StubUpstreamHandler.captured), 0)

    def test_non_stream_and_effort_normalization(self):
        status, _, raw = self._req(
            "POST",
            "/v1/chat/completions",
            body={
                "model": "deepseek-v4.1-flash",
                "reasoning_effort": "none",
                "messages": [{"role": "user", "content": "test"}],
            },
            headers={"User-Agent": "Go-http-client/1.1", "x-opencode-session": "sess-123"},
        )
        self.assertEqual(status, 200)
        self.assertEqual(json.loads(raw)["choices"][0]["message"]["content"], "OK")
        cap = _StubUpstreamHandler.captured[-1]
        self.assertEqual(cap["auth"], "Bearer sk-upstream-provider-secret")
        self.assertEqual(cap["ua"], "opencode/1.0")
        self.assertEqual(cap["session"], "sess-123")
        self.assertEqual(cap["body"]["reasoning_effort"], "none")
        self.assertEqual(
            sanitize_reasoning_effort("deepseek-v4.1-flash", {"reasoning_effort": "medium"})["reasoning_effort"],
            "high",
        )

    def test_streaming_sse_passthrough(self):
        status, headers, raw = self._req(
            "POST",
            "/v1/chat/completions",
            body={
                "model": "hy4-flash",
                "stream": True,
                "reasoning_effort": "low",
                "messages": [{"role": "user", "content": "stream"}],
            },
        )
        self.assertEqual(status, 200)
        self.assertIn("text/event-stream", headers.get("Content-Type", ""))
        text = raw.decode("utf-8")
        self.assertIn("Hello ", text)
        self.assertIn("CropCanon", text)
        self.assertIn("[DONE]", text)
        self.assertEqual(_StubUpstreamHandler.captured[-1]["body"]["reasoning_effort"], "none")

    def test_usage_gate_blocks_when_quota_exhausted(self):
        _StubUpstreamHandler.usage_body = {
            "usage": {
                "rolling": {"status": "rate-limited", "percent": 100},
                "weekly": {"status": "ok", "percent": 20},
                "monthly": {"status": "ok", "percent": 10},
            }
        }
        status, _, _ = self._req(
            "POST",
            "/v1/chat/completions",
            body={"model": "hy4-flash", "messages": [{"role": "user", "content": "hi"}]},
        )
        self.assertEqual(status, 429)
        self.assertEqual(len(_StubUpstreamHandler.captured), 0)

    def test_helpers(self):
        self.assertEqual(sanitize_reasoning_effort("mimo-v2.6-flash", {"reasoning_effort": "low"}), {})
        self.assertEqual(sanitize_user_agent("curl/8.4.0"), "opencode/1.0")
        self.assertEqual(sanitize_user_agent("opencode/1.2"), "opencode/1.2")
        self.assertFalse(usage_allows({"usage": {"rolling": {"status": "ok", "percent": 99}}}))


if __name__ == "__main__":
    unittest.main()
