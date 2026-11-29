# Architecture & Persistence

`money`, `tax`, and `receipt` can be used without a database. `taxhub` wires a store and `oscu.Transport` into the fiscal engine. The root package exposes the same operations through one Go client.

## Storage

| Store | Integration |
| --- | --- |
| Memory | Development, tests, and simulator examples |
| SQLite | Bundled pure-Go driver. Dedicated stores serialize local writers and wait for file locks. Configure a busy timeout on every connection when sharing a host-owned pool. |
| PostgreSQL | Bundled driver with optional `SchemaName`. The migration role creates the schema and managed tables. |
| MySQL | Bundled driver. Managed tables use InnoDB and binary UTF-8 collation. Migrations can upgrade older table collations and widen JSON payload columns. |
| NoSQL adapter | A basic collection wrapper for single-writer integrations. Backends must return `store.ErrNotFound` for absent records. |

The supported SQL dialects are `sqlite`, `postgres`, and `mysql`. Choose `SharedSQLDB` to reuse a host pool or `DSN` for a pool owned by this library. Managed tables default to the `ktc_` prefix. `AutoMigrate` is explicit. For upgrades, run `Store.Migrate` or start once with `AutoMigrate: true` using a migration account before deploying workers. Back up persistent data ahead of schema changes.

Set `AuditDBDSN` to use a separate audit database. On built-in stores, a verified webhook and its audit entry commit together in the audit backend. New audit entries use a structured hash representation, and verification accepts the legacy representation as well.

## Fiscal state

Memory and SQL stores serialize document claims, retries, and credit reservations. The engine commits `SUBMITTING` before sending the frozen payload. A successful provider response with complete control-unit evidence moves the document to `ACCEPTED`. Known pre-submission rejections move it to `REJECTED`. Other outcomes require operator reconciliation. In-flight and unresolved credit notes reserve the corresponding balance.

An idempotency key is scoped to the tenant and bound to the input of new documents. Reusing it with a changed payload produces a conflict. Key-only lookups and older stored documents remain supported, with payload comparison available for records created with a fingerprint. Custom stores should implement `store.FiscalTransactor`, `store.SeededInvoiceCounter`, and the atomic audit interfaces before running multiple writers.
