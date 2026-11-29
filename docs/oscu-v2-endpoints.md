# KRA eTIMS OSCU v2.0 Endpoints

All 21 published KRA OSCU v2.0 endpoints are implemented in `oscu/`:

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
16. `POST /selectTrnsSalesList` — Query submitted sales (plus gated `GET /selectTrnsSalesOsdc`)
17. `POST /selectTrnsPurchaseSalesList` — Fetch supplier invoices filed against your PIN
18. `POST /insertTrnsPurchase` — Record inbound B2B purchase
19. `POST /selectStockMoveList` — Query stock movement history
20. `POST /insertStockIO` — Submit stock in/out/adjustment movements
21. `POST /saveStockMaster` — Sync current stock master levels
