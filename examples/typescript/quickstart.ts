import { KenyaTaxClient } from "../../sdk/typescript/index.ts";

const client = new KenyaTaxClient("http://127.0.0.1:8094");
console.log(await client.suggest("unprocessed maize"));
console.log(await client.calculate({ major_price: 522.0, tax_type: "B", price_mode: "inclusive" }));
