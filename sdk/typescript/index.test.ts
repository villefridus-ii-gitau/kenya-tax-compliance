import assert from "node:assert/strict";
import { KenyaTaxClient } from "./dist/index.js";

assert.throws(() => new KenyaTaxClient("ftp://bad"));
assert.throws(() => new KenyaTaxClient(""), /baseUrl is required/);
assert.throws(() => new KenyaTaxClient(undefined), /baseUrl is required/);
const client = new KenyaTaxClient("http://localhost:8094");
assert.throws(() => client.calculate({ major_price: -1, tax_type: "B" }));
assert.throws(() => client.calculate(null), /options are required/);
assert.throws(() => client.calculateStatutory(null), /payload is required/);
assert.throws(() => client.createInvoice(undefined), /payload is required/);
assert.throws(() => client.suggest("   "), /query is required/);
assert.throws(() => client.suggest(42), /query is required/);
console.log("TypeScript SDK validation checks passed");
