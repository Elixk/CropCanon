"""Loopback-only, allowlisted OpenCode Go OpenAI-compatible relay.

Security boundaries:
- Listens strictly on 127.0.0.1 (intended for access only via a restricted SSH tunnel).
- Never follows redirects or accepts caller-supplied upstream URLs.
- Respects the host OS proxy configuration via urllib.request without hardcoding
  or modifying any proxy settings.
- Provider API key stays on disk (mode 0600) next to the relay and is never exposed
  to callers or logs.
- Enforces Bearer relay-token auth, strict model allowlist, payload size limit, and
  cached OpenCode Go /v1/usage allowance checks.
- Streams SSE responses chunk-by-chunk for real-time chat UIs and passes through
  non-streaming JSON for utility/VLM calls.
"""
from __future__ import annotations

import hmac
import json
import os
import ssl
import threading
import time
import urllib.error
import urllib.request
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Callable, Dict, Iterable, Optional, Tuple

UPSTREAM_BASE = "https://opencode.ai"
UPSTREAM_CHAT_PATH = "/inference/go/openai/v1/chat/completions"
UPSTREAM_USAGE_PATH = "/inference/go/v1/usage"
DEFAULT_USER_AGENT = "opencode/1.0"
MAX_BODY_BYTES = 24 * 1024 * 1024  # 24 MiB (supports high-DPI VLM page images)
UPSTREAM_TIMEOUT_SEC = 180
USAGE_TIMEOUT_SEC = 15
USAGE_CACHE_TTL_SEC = 300.0
USAGE_STALE_MAX_SEC = 900.0
USAGE_THRESHOLD_PERCENT = 99

DEFAULT_ALLOWED_MODELS = (
    "deepseek-v4.1-flash",
    "hy4-flash",
    "mimo-v2.6-flash",
)

# Per-model reasoning_effort normalization verified against live OpenCode Go:
# - deepseek-v4.1-flash accepts "none" (0 reasoning tokens), "low", "high", "max"
# - hy4-flash accepts "none", "high"
# - mimo-v2.6-flash advertises reasoning.supported=true without an effort enum
MODEL_EFFORT_MAP: Dict[str, Optional[Dict[str, Optional[str]]]] = {
    "deepseek-v4.1-flash": {
        "none": "none",
        "minimal": "low",
        "low": "low",
        "medium": "high",
        "high": "high",
        "xhigh": "max",
        "max": "max",
    },
    "hy4-flash": {
        "none": "none",
        "minimal": "none",
        "low": "none",
        "medium": "high",
        "high": "high",
        "xhigh": "high",
        "max": "high",
    },
    "mimo-v2.6-flash": None,
}


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args: Any, **kwargs: Any) -> Any:
        return None


def sanitize_reasoning_effort(model: str, body: Dict[str, Any]) -> Dict[str, Any]:
    """Normalize reasoning_effort to values supported by the target Go model."""
    if "reasoning_effort" not in body:
        return body
    raw = body.get("reasoning_effort")
    if not isinstance(raw, str) or not raw.strip():
        out = dict(body)
        out.pop("reasoning_effort", None)
        return out
    val = raw.strip().lower()
    mapping = MODEL_EFFORT_MAP.get(model)
    out = dict(body)
    if mapping is None:
        out.pop("reasoning_effort", None)
        return out
    mapped = mapping.get(val)
    if mapped is None:
        out.pop("reasoning_effort", None)
    else:
        out["reasoning_effort"] = mapped
    return out


def sanitize_user_agent(raw: Optional[str]) -> str:
    ua = (raw or "").strip()
    if not ua:
        return DEFAULT_USER_AGENT
    lower = ua.lower()
    if lower.startswith(("go-http-client", "python-urllib", "curl/", "wget/")):
        return DEFAULT_USER_AGENT
    return ua[:128]


def sanitize_session_id(raw: Optional[str]) -> str:
    sid = (raw or "").strip()
    if sid and all(32 < ord(c) < 127 for c in sid):
        return sid[:128]
    return "cropcanon-" + uuid.uuid4().hex[:16]


def usage_allows(payload: Dict[str, Any], threshold: int = USAGE_THRESHOLD_PERCENT) -> bool:
    meters = payload.get("usage")
    if not isinstance(meters, dict):
        return False
    for window in ("rolling", "weekly", "monthly"):
        entry = meters.get(window)
        if not isinstance(entry, dict):
            return False
        if entry.get("status") != "ok":
            return False
        pct = entry.get("percent")
        if not isinstance(pct, (int, float)) or pct >= threshold:
            return False
    return True


def _read_stream_chunk(resp: Any, size: int = 8192) -> bytes:
    if hasattr(resp, "read1"):
        return resp.read1(size)
    fp = getattr(resp, "fp", None)
    if fp is not None and hasattr(fp, "read1"):
        return fp.read1(size)
    return resp.read(1024)


class RelayState:
    """Thread-safe configuration, quota cache, and proxy-aware upstream opener."""

    def __init__(
        self,
        root: Path,
        allowed_models: Iterable[str] = DEFAULT_ALLOWED_MODELS,
        upstream_base: str = UPSTREAM_BASE,
        opener_factory: Optional[Callable[[], urllib.request.OpenerDirector]] = None,
        usage_cache_ttl: float = USAGE_CACHE_TTL_SEC,
    ) -> None:
        self.root = root
        self.allowed_models = tuple(sorted(set(allowed_models)))
        self._allowed_set = set(self.allowed_models)
        self._upstream_base = upstream_base.rstrip("/")
        self._ssl_ctx = ssl.create_default_context()
        self._opener_factory = opener_factory or self._default_opener
        self._usage_cache_ttl = usage_cache_ttl
        self._usage_lock = threading.Lock()
        self._usage_cached_at = 0.0
        self._usage_payload: Optional[Dict[str, Any]] = None

    def _default_opener(self) -> urllib.request.OpenerDirector:
        return urllib.request.build_opener(
            _NoRedirect(),
            urllib.request.HTTPSHandler(context=self._ssl_ctx),
        )

    def open_upstream(
        self,
        method: str,
        path: str,
        headers: Dict[str, str],
        data: Optional[bytes] = None,
        timeout: int = UPSTREAM_TIMEOUT_SEC,
    ) -> Tuple[int, Any, Any]:
        """Open fixed-origin upstream request; returns (status, headers, response_obj)."""
        req = urllib.request.Request(
            self._upstream_base + path,
            data=data,
            headers=headers,
            method=method,
        )
        opener = self._opener_factory()
        try:
            resp = opener.open(req, timeout=timeout)
            return resp.status, resp.headers, resp
        except urllib.error.HTTPError as err:
            return err.code, err.headers, err

    def read_relay_token(self) -> bytes:
        return (self.root / "token").read_bytes().strip()

    def read_provider_key(self) -> str:
        return (self.root / "provider.key").read_text(encoding="utf-8").strip()

    def is_model_allowed(self, model: str) -> bool:
        return model in self._allowed_set

    def fetch_usage(self, force: bool = False) -> Tuple[int, Dict[str, Any]]:
        now = time.monotonic()
        with self._usage_lock:
            if (
                not force
                and self._usage_payload is not None
                and (now - self._usage_cached_at) < self._usage_cache_ttl
            ):
                return 200, self._usage_payload

        headers = {
            "Authorization": "Bearer " + self.read_provider_key(),
            "User-Agent": DEFAULT_USER_AGENT,
            "x-opencode-session": "cropcanon-usage-probe",
            "Accept": "application/json",
        }
        last_exc: Optional[Exception] = None
        for _ in range(2):
            try:
                status, _, resp = self.open_upstream(
                    "GET", UPSTREAM_USAGE_PATH, headers=headers, timeout=USAGE_TIMEOUT_SEC
                )
                try:
                    raw = resp.read(262144)
                finally:
                    resp.close()
                if status != 200:
                    return status, {"error": f"upstream usage HTTP {status}"}
                payload = json.loads(raw.decode("utf-8"))
                with self._usage_lock:
                    self._usage_payload = payload
                    self._usage_cached_at = time.monotonic()
                return 200, payload
            except Exception as exc:
                last_exc = exc

        with self._usage_lock:
            if (
                not force
                and self._usage_payload is not None
                and (time.monotonic() - self._usage_cached_at) < USAGE_STALE_MAX_SEC
                and usage_allows(self._usage_payload, threshold=95)
            ):
                return 200, self._usage_payload
        raise last_exc if last_exc is not None else RuntimeError("usage check failed")

    def check_allowance(self) -> Tuple[bool, int]:
        try:
            status, payload = self.fetch_usage(force=False)
        except Exception:
            return False, 503
        if status != 200:
            return False, 503 if status >= 500 else status
        if not usage_allows(payload):
            return False, 429
        return True, 200


def make_handler(state: RelayState):
    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.0"

        def log_message(self, format: str, *args: Any) -> None:
            return

        def setup(self) -> None:
            super().setup()
            self.connection.settimeout(UPSTREAM_TIMEOUT_SEC + 15)

        def _authorized(self) -> bool:
            try:
                expected = b"Bearer " + state.read_relay_token()
            except Exception:
                return False
            actual = self.headers.get("Authorization", "").encode("utf-8", errors="ignore")
            return hmac.compare_digest(actual, expected)

        def _send_json(self, status: int, payload: Dict[str, Any]) -> None:
            data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Cache-Control", "no-store")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            self.wfile.flush()

        def do_GET(self) -> None:
            if not self._authorized():
                self._send_json(401, {"error": {"message": "unauthorized", "type": "auth_error"}})
                return
            path = self.path.split("?", 1)[0]
            if path in ("/health", "/v1/health"):
                self._send_json(200, {"ok": True, "models": list(state.allowed_models)})
                return
            if path == "/v1/models":
                self._send_json(
                    200,
                    {
                        "object": "list",
                        "data": [
                            {"id": mid, "object": "model", "owned_by": "opencode-go"}
                            for mid in state.allowed_models
                        ],
                    },
                )
                return
            if path == "/v1/usage":
                try:
                    status, payload = state.fetch_usage(force=True)
                except Exception:
                    self._send_json(503, {"error": {"message": "usage check failed", "type": "upstream_error"}})
                    return
                self._send_json(status, payload)
                return
            self._send_json(404, {"error": {"message": "not found", "type": "not_found"}})

        def do_POST(self) -> None:
            if not self._authorized():
                self._send_json(401, {"error": {"message": "unauthorized", "type": "auth_error"}})
                return
            path = self.path.split("?", 1)[0]
            if path != "/v1/chat/completions":
                self._send_json(404, {"error": {"message": "not found", "type": "not_found"}})
                return

            length_raw = self.headers.get("Content-Length", "").strip()
            if not length_raw.isdecimal() or len(length_raw) > 9:
                self._send_json(411, {"error": {"message": "invalid content-length", "type": "invalid_request_error"}})
                return
            length = int(length_raw)
            if length <= 0 or length > MAX_BODY_BYTES:
                self._send_json(413, {"error": {"message": "payload too large", "type": "invalid_request_error"}})
                return

            raw_body = self.rfile.read(length)
            if len(raw_body) != length:
                self._send_json(400, {"error": {"message": "incomplete body", "type": "invalid_request_error"}})
                return
            try:
                body = json.loads(raw_body.decode("utf-8"))
            except Exception:
                self._send_json(400, {"error": {"message": "invalid json", "type": "invalid_request_error"}})
                return
            if not isinstance(body, dict):
                self._send_json(400, {"error": {"message": "json object required", "type": "invalid_request_error"}})
                return

            model = body.get("model")
            if not isinstance(model, str) or not state.is_model_allowed(model):
                self._send_json(
                    403,
                    {"error": {"message": "model not allowlisted on relay", "type": "permission_error"}},
                )
                return

            ok, gate_status = state.check_allowance()
            if not ok:
                msg = "opencode-go allowance limit reached" if gate_status == 429 else "upstream allowance check unavailable"
                self._send_json(gate_status, {"error": {"message": msg, "type": "rate_limit_error"}})
                return

            normalized = sanitize_reasoning_effort(model, body)
            wire_body = json.dumps(normalized, ensure_ascii=False).encode("utf-8")
            stream = bool(normalized.get("stream"))
            headers = {
                "Authorization": "Bearer " + state.read_provider_key(),
                "Content-Type": "application/json",
                "User-Agent": sanitize_user_agent(self.headers.get("User-Agent")),
                "x-opencode-session": sanitize_session_id(self.headers.get("x-opencode-session")),
                "Accept": "text/event-stream" if stream else "application/json",
            }

            try:
                status, resp_headers, resp = state.open_upstream(
                    "POST",
                    UPSTREAM_CHAT_PATH,
                    headers=headers,
                    data=wire_body,
                    timeout=UPSTREAM_TIMEOUT_SEC,
                )
            except Exception:
                self._send_json(502, {"error": {"message": "upstream request failed", "type": "upstream_error"}})
                return

            try:
                if 300 <= status < 400:
                    self._send_json(502, {"error": {"message": "unexpected upstream redirect", "type": "upstream_error"}})
                    return
                ctype = (resp_headers.get("Content-Type") if resp_headers else None) or (
                    "text/event-stream; charset=utf-8" if stream and status == 200 else "application/json; charset=utf-8"
                )
                self.send_response(status)
                self.send_header("Content-Type", ctype)
                self.send_header("Cache-Control", "no-store")
                if not stream or status != 200:
                    payload_bytes = resp.read(MAX_BODY_BYTES)
                    self.send_header("Content-Length", str(len(payload_bytes)))
                    self.end_headers()
                    self.wfile.write(payload_bytes)
                    self.wfile.flush()
                else:
                    self.end_headers()
                    while True:
                        chunk = _read_stream_chunk(resp, 8192)
                        if not chunk:
                            break
                        self.wfile.write(chunk)
                        self.wfile.flush()
            except BrokenPipeError:
                return
            except Exception:
                return
            finally:
                resp.close()

    return Handler


def load_allowed_models(root: Path) -> Tuple[str, ...]:
    override = root / "allowed_models.json"
    if override.is_file():
        data = json.loads(override.read_text(encoding="utf-8"))
        if isinstance(data, list) and all(isinstance(x, str) and x.strip() for x in data):
            return tuple(sorted(set(x.strip() for x in data)))
    return DEFAULT_ALLOWED_MODELS


def main() -> None:
    os.umask(0o077)
    root = Path(os.environ.get("OPENCODE_RELAY_ROOT", str(Path(__file__).resolve().parent)))
    port = int(os.environ.get("OPENCODE_RELAY_PORT", "29625"))
    state = RelayState(root=root, allowed_models=load_allowed_models(root))
    ThreadingHTTPServer.allow_reuse_address = True
    server = ThreadingHTTPServer(("127.0.0.1", port), make_handler(state))
    server.daemon_threads = True
    server.serve_forever()


if __name__ == "__main__":
    main()
