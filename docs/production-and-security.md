# Production & Security

- **Never persist `cmcKey`**: Injected into HTTP headers at transport send time only; redacted in `redaction/` and `audit/`.
- **Fail-closed API & Webhooks**: Mutating HTTP routes require `APIAuthToken` (Bearer) or host middleware; inbound webhooks require `InboundSecret` (HMAC-SHA256).
- **Transport Hardening**: TLS 1.2+ minimum, HTTP redirects refused, bounded request/response bodies, and zero blind retries on unknown outcomes.
- **No CGO**: `CGO_ENABLED=0` cross-compilation supported for Linux, macOS, and Windows.
