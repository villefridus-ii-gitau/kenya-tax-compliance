# KRA eTIMS OSCU v2.0 Endpoints

The `oscu` transport implements these published OSCU operations. Validate requests, tenant configuration, and real response shapes during onboarding. [KRA OSCU v2.0 specification](https://www.kra.go.ke/images/publications/OSCU_Specification_Document_v2.0.pdf)

1. `POST /selectInitOsdcInfo` — Device initialization (returns `cmcKey`, `sdcId`, `mrcNo`, `dvcId`)
2. `POST /selectCodeList` — System code classes (`04`, `07`, `10`, `11`, `12`, `14`, `17`, `24`, `32`, `37`)
3. `POST /selectItemClsList` — UNSPSC item classification codes
4. `POST /selectBhfList` — Registered taxpayer branches
5. `POST /selectNoticeList` — KRA taxpayer notices
6. `POST /selectCustomer` — Customer KRA PIN verification
7. `POST /saveBhfCustomer` — Register branch customer
8. `POST /saveBhfUser` — Register branch cashier/user
9. `POST /saveBhfInsurance` — Register branch insurance
10. `POST /saveItem` — Register item in eTIMS catalog
11. `POST /selectItemList` — List registered items
12. `POST /saveItemComposition` — Register BOM / composite items
13. `POST /selectImportItemList` — List customs-cleared import items
14. `POST /updateImportItem` — Map/update import item status
15. `POST /saveTrnsSalesOsdc` — Submit & sign sales invoice or credit note (`S` / `R`)
16. `POST /selectTrnsPurchaseSalesList` — Fetch supplier invoices filed against your PIN
17. `POST /insertTrnsPurchase` — Record inbound B2B purchase
18. `POST /selectStockMoveList` — Query stock movement history
19. `POST /insertStockIO` — Submit stock in/out/adjustment movements
20. `POST /saveStockMaster` — Sync current stock master levels

The simulator also implements `POST /selectTrnsSalesList` and the gated `GET /selectTrnsSalesOsdc` recovery lookup. Enable `RecoveryQueryEnabled` only when the deployment's provider exposes that interface. The KRA specification describes sales submission as a send operation.

Persist the timestamp of the last successful sync per endpoint and supply it as `LastReqDt`, or as `last_req_dt` on the HTTP API. Use East Africa Time in `YYYYMMDDHHMMSS` format. The library uses `20000101000000` for an initial sync.
