import json
import urllib.parse
import urllib.request


class KenyaTaxClient:
    """Zero-dependency Python 3 client for the Kenya Tax Compliance HTTP API."""

    def __init__(self, base_url: str, auth_token: str = "", timeout: float = 15.0):
        parsed = urllib.parse.urlparse(base_url.strip())
        if parsed.scheme not in ("http", "https") or not parsed.netloc:
            raise ValueError(f"invalid base_url: {base_url!r}")
        self.base_url = base_url.rstrip("/")
        self.auth_token = auth_token
        self.timeout = timeout

    def _request(self, method: str, path: str, payload=None):
        data = None
        headers = {"Accept": "application/json"}
        if payload is not None:
            data = json.dumps(payload).encode("utf-8")
            headers["Content-Type"] = "application/json"
        if self.auth_token:
            headers["Authorization"] = f"Bearer {self.auth_token}"
        req = urllib.request.Request(self.base_url + path, data=data, headers=headers, method=method)
        with urllib.request.urlopen(req, timeout=self.timeout) as resp:
            return json.loads(resp.read().decode("utf-8"))

    def calculate(self, price: float, tax_type: str = "B", price_mode: str = "inclusive", quantity: int = 1):
        if price < 0 or quantity <= 0:
            raise ValueError("price must be >= 0 and quantity > 0")
        return self._request("POST", "/v1/tax/calculate", {
            "major_price": price,
            "tax_type": tax_type,
            "price_mode": price_mode,
            "quantity": quantity,
        })

    def suggest(self, query: str):
        if not query or not query.strip():
            raise ValueError("query is required")
        return self._request("GET", "/v1/tax/suggest?q=" + urllib.parse.quote(query))

    def create_invoice(self, payload: dict):
        if not isinstance(payload, dict) or not payload.get("lines"):
            raise ValueError("invoice payload must include non-empty lines")
        return self._request("POST", "/v1/invoices", payload)
