# Production & Security

## Deploying against KRA

1. Complete device registration and KRA sandbox testing for your taxpayer or integration. Use separate database namespaces and credentials for `LOCAL`, `SANDBOX`, and `PRODUCTION`. [KRA system-to-system integration](https://www.kra.go.ke/business/etims-electronic-tax-invoice-management-system/learn-about-etims/etims-system-to-system-integration)
2. Configure a persistent SQL database for `EnvProduction`, run migrations, and configure the seller's PIN, branch, and approved device serial. Replicas serving the same device should share the tenant and database. Use one tenant per OSCU device.
3. Provision the device with `InitializeDevice` and store its returned communication key in the host's secret manager. Supply the key through `Config.CmcKey` when starting the application. Device initialization metadata is stored with the seller. Go callers can read the initialization response to provision the key. The HTTP endpoint masks it.
4. Supply the confirmed VAT category, product classification, and stable idempotency key from your order system. For payroll, corporation tax, and deposit excise, pass the period or transaction date to the dated calculator. [Tax guide](kenya-tax-guide.md#dated-statutory-calculations)

The OSCU client uses HTTPS in production, refuses redirects, and checks the complete response against a size limit before decoding. It sends `cmcKey` in a header and can include it in authenticated POST bodies with `SendCmcKeyInBody`. The engine freezes the sale payload before transport injection. Treat custom transports and configured destinations as trusted components.

## HTTP and webhooks

- Protect fiscal reads, receipts, mutations, readiness, and audit with Bearer authorization or authenticated host middleware. For host authorization, pass your middleware and explicitly set `TrustHostAuthorization`. Set `ResolveTenant` if users have tenant-specific permissions. A standalone Bearer token represents an installation administrator.
- Terminate TLS at the host application's server or at its reverse proxy. Mount the handler on a server with header, body, and connection timeouts. Keep the CLI's unauthenticated simulator on a numeric loopback address.
- Configure `WebhookConfig.InboundSecret` for callback ingestion. The endpoint verifies the HMAC over the received body and binds the request to the hub's default tenant. Configure both `OutboundURL` and `OutboundSecret` to send signed acceptance notifications. Delivery is synchronous and best effort. Failed attempts are recorded in the audit log. Applications that require delivery retries can use the acceptance hooks and persist notifications in their own outbox.
- Treat receipt and invoice snapshots as financial data. Limit database access and retention according to your deployment requirements. Store external copies of audit chain heads if you need to detect deleted tails or a full rewrite by someone with database access.

## Reconciliation and recovery

Persist the returned fiscal document ID in the host application. An error may accompany a durable document. Look up its status or re-send the same idempotent request to retrieve it. Duplicate provider responses, malformed responses, incomplete evidence, and uncertain transport outcomes require reconciliation. Use `RetryDocument` only after a definite rejection or a verified operator decision. For an abandoned `SUBMITTING` or legacy `PREPARED` document, confirm the original writer has stopped and check provider records before reconciling it. The engine requires at least two minutes of age for those states.

The embedded verification runner uses local fixtures. Schedule live acceptance tests through your approved KRA sandbox workflow.
