import assert from "node:assert/strict";
import { KenyaTaxClient } from "./dist/index.js";

assert.throws(() => new KenyaTaxClient("ftp://bad"));
const client = new KenyaTaxClient("http://localhost:8094");
assert.throws(() => client.calculate({ major_price: -1, tax_type: "B" }));
console.log("TypeScript SDK validation checks passed");
