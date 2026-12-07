import ipaddress
import json
import math
import ssl
import urllib.parse
import urllib.request


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _loopback(host: str) -> bool:
    if host.lower() == "localhost":
        return True
    try:
        return ipaddress.ip_address(host).is_loopback
    except ValueError:
        return False


class KenyaTaxClient:
    """Zero-dependency Python 3 client for the Kenya Tax Compliance HTTP API."""

    def __init__(self, base_url: str, auth_token: str = "", timeout: float = 15.0):
        if not isinstance(base_url, str) or not base_url.strip():
            raise ValueError('base_url is required (e.g. "https://api.example.com" or "http://127.0.0.1:8094")')
        if not isinstance(auth_token, str):
            raise ValueError("auth_token must be a string")
        raw = base_url.strip()
        parsed = urllib.parse.urlsplit(raw)
        if not parsed.hostname or parsed.username is not None or "?" in raw or "#" in raw:
            raise ValueError("base_url must be an absolute URL without credentials, query, or fragment")
        if parsed.scheme != "https" and (parsed.scheme != "http" or not _loopback(parsed.hostname)):
            raise ValueError("base_url requires HTTPS outside loopback")
        if not math.isfinite(timeout) or timeout <= 0:
            raise ValueError("timeout must be positive and finite")
        self.base_url = parsed.geturl().rstrip("/")
        self.auth_token = auth_token
        self.timeout = timeout
        context = ssl.create_default_context()
        context.minimum_version = ssl.TLSVersion.TLSv1_2
        self._opener = urllib.request.build_opener(
            _NoRedirect(), urllib.request.HTTPSHandler(context=context)
        )

    def _request(self, method: str, path: str, payload=None):
        data = None
        headers = {"Accept": "application/json"}
        if payload is not None:
            data = json.dumps(payload, allow_nan=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
        if self.auth_token:
            headers["Authorization"] = f"Bearer {self.auth_token}"
        req = urllib.request.Request(self.base_url + path, data=data, headers=headers, method=method)
        with self._opener.open(req, timeout=self.timeout) as resp:
            limit = 2 << 20
            body = resp.read(limit + 1)
            if len(body) > limit:
                raise ValueError("HTTP response body exceeds size limit")
            return json.loads(body.decode("utf-8"))

    def calculate(self, price: float, tax_type: str = "B", price_mode: str = "inclusive", quantity: int = 1):
        if isinstance(price, bool) or not isinstance(price, (int, float)) or not math.isfinite(price) or price < 0:
            raise ValueError("price must be a finite number >= 0")
        if isinstance(quantity, bool) or not isinstance(quantity, int) or quantity <= 0:
            raise ValueError("quantity must be a positive integer")
        return self._request("POST", "/v1/tax/calculate", {
            "major_price": price,
            "tax_type": tax_type,
            "price_mode": price_mode,
            "quantity": quantity,
        })

    def calculate_statutory(self, payload: dict):
        """Apply a statutory tax calculation using the API's kind and period fields."""
        if not isinstance(payload, dict) or not payload:
            raise ValueError('statutory payload must be a non-empty dict such as {"kind": "paye", ...}')
        return self._request("POST", "/v1/tax/statutory", payload)

    def suggest(self, query: str):
        if not isinstance(query, str) or not query.strip():
            raise ValueError("query is required")
        return self._request("GET", "/v1/tax/suggest?q=" + urllib.parse.quote(query))

    def create_invoice(self, payload: dict):
        if not isinstance(payload, dict) or not payload.get("lines"):
            raise ValueError("invoice payload must include non-empty lines")
        return self._request("POST", "/v1/invoices", payload)
