export interface CalculateOptions {
  major_price: number;
  tax_type: "A" | "B" | "C" | "D" | "E" | string;
  price_mode?: "inclusive" | "exclusive";
  quantity?: number;
}

export class KenyaTaxClient {
  private readonly baseUrl: string;
  private readonly authToken?: string;

  constructor(baseUrl: string, authToken?: string) {
    const u = new URL(baseUrl);
    if (u.protocol !== "http:" && u.protocol !== "https:") {
      throw new Error(`Invalid protocol: ${u.protocol}`);
    }
    this.baseUrl = baseUrl.replace(/\/+$/, "");
    this.authToken = authToken;
  }

  private async request(method: string, path: string, body?: unknown): Promise<any> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    if (this.authToken) headers["Authorization"] = `Bearer ${this.authToken}`;
    const res = await fetch(this.baseUrl + path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const data = await res.json();
    if (!res.ok) throw new Error(`HTTP ${res.status}: ${data?.error ?? "request failed"}`);
    return data;
  }

  calculate(opts: CalculateOptions) {
    if (opts.major_price < 0) throw new Error("major_price cannot be negative");
    return this.request("POST", "/v1/tax/calculate", opts);
  }

  suggest(query: string) {
    if (!query.trim()) throw new Error("query is required");
    return this.request("GET", `/v1/tax/suggest?q=${encodeURIComponent(query)}`);
  }

  createInvoice(payload: Record<string, unknown>) {
    return this.request("POST", "/v1/invoices", payload);
  }
}
