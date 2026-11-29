# Architecture & Persistence

- **Stateless Core**: `money/`, `tax/`, `receipt/` have zero persistence dependencies.
- **OSCU Transport**: `oscu.Transport` abstracts `HTTPClient` (Sandbox/Production/Disabled) and `Simulator` (Local).
- **Lifecycle Engine**: `engine/` enforces atomic monotonic invoice numbering, immutable frozen request snapshots (no `cmcKey`), definite rejection retries (`REJECTED`), and explicit reconciliation (`RECONCILIATION_REQUIRED`) for uncertain transport outcomes.
- **Persistence**: `store.MemoryStore`, `store/sql.Store` (`ktc_` prefix, SQLite/Postgres/MySQL), `store.SplitStore` (separate audit DB), and `store/nosql.Store`.
