export interface CalculateOptions {
  major_price?: number;
  unit_price_cents?: number;
  tax_type: "A" | "B" | "C" | "D" | "E" | string;
  price_mode?: "inclusive" | "exclusive";
  quantity?: number;
}

export class KenyaTaxAPIError extends Error {
  constructor(
    public readonly status: number,
    public readonly data: Record<string, unknown>,
  ) {
    const message = typeof data.error === "string" ? data.error : "request failed";
    super(`HTTP ${status}: ${message}`);
    this.name = "KenyaTaxAPIError";
  }
}

const maxResponseBytes = 2 << 20;

function safeJSONNumber(_key: string, value: unknown): unknown {
  if (typeof value === "number" &&
      (!Number.isFinite(value) || (Number.isInteger(value) && !Number.isSafeInteger(value)))) {
    throw new RangeError("JSON number exceeds JavaScript's exact integer range");
  }
  return value;
}

async function responseJSON(response: Response): Promise<Record<string, unknown>> {
  if (!response.body) throw new KenyaTaxAPIError(response.status, {});
  const reader = response.body.getReader();
  const decoder = new TextDecoder("utf-8", { fatal: true });
  const chunks: string[] = [];
  let received = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      received += value.byteLength;
      if (received > maxResponseBytes) throw new RangeError("HTTP response body exceeds size limit");
      chunks.push(decoder.decode(value, { stream: true }));
    }
    chunks.push(decoder.decode());
  } catch (error) {
    await reader.cancel().catch(() => {});
    throw error;
  } finally {
    reader.releaseLock();
  }
  let decoded: unknown;
  try {
    decoded = JSON.parse(chunks.join(""), safeJSONNumber);
  } catch (error) {
    if (error instanceof SyntaxError) throw new KenyaTaxAPIError(response.status, { error: "invalid JSON response" });
    throw error;
  }
  if (decoded === null || typeof decoded !== "object" || Array.isArray(decoded)) {
    throw new KenyaTaxAPIError(response.status, { error: "expected a JSON object" });
  }
  return decoded as Record<string, unknown>;
}

export class KenyaTaxClient {
  private readonly baseUrl: string;
  private readonly authToken?: string;

  constructor(baseUrl: string, authToken?: string) {
    if (typeof baseUrl !== "string" || !baseUrl.trim()) {
      throw new Error("baseUrl is required (e.g. \"https://api.example.com\" or \"http://127.0.0.1:8094\")");
    }
    if (authToken !== undefined && typeof authToken !== "string") {
      throw new Error("authToken must be a string when provided");
    }
    const raw = baseUrl.trim();
    const u = new URL(raw);
    if (u.username || u.password || raw.includes("?") || raw.includes("#")) {
      throw new Error("base URL cannot contain credentials, a query, or a fragment");
    }
    const loopback = /^(localhost|\[::1\]|127\.\d+\.\d+\.\d+)$/.test(u.hostname);
    if (u.protocol !== "https:" && (u.protocol !== "http:" || !loopback)) {
      throw new Error("base URL requires HTTPS outside loopback");
    }
    this.baseUrl = u.toString().replace(/\/+$/, "");
    this.authToken = authToken;
  }

  private async request(method: string, path: string, body?: unknown): Promise<Record<string, unknown>> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    if (this.authToken) headers["Authorization"] = `Bearer ${this.authToken}`;
    const res = await fetch(this.baseUrl + path, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body, safeJSONNumber) : undefined,
      redirect: "error",
      signal: AbortSignal.timeout(15_000),
    });
    const data = await responseJSON(res);
    if (!res.ok) throw new KenyaTaxAPIError(res.status, data);
    return data;
  }

  calculate(opts: CalculateOptions) {
    if (opts === null || typeof opts !== "object") {
      throw new Error("calculate options are required (supply major_price or unit_price_cents, plus tax_type)");
    }
    const { major_price, unit_price_cents, quantity } = opts;
    if ((major_price === undefined) === (unit_price_cents === undefined)) {
      throw new Error("supply either major_price or unit_price_cents");
    }
    if (major_price !== undefined && (!Number.isFinite(major_price) || major_price < 0)) {
      throw new Error("major_price must be finite and non-negative");
    }
    if (unit_price_cents !== undefined && (!Number.isSafeInteger(unit_price_cents) || unit_price_cents < 0)) {
      throw new Error("unit_price_cents must be an exact non-negative integer");
    }
    if (quantity !== undefined && (!Number.isSafeInteger(quantity) || quantity <= 0)) {
      throw new Error("quantity must be an exact positive integer");
    }
    return this.request("POST", "/v1/tax/calculate", opts);
  }

  calculateStatutory(payload: Record<string, unknown>) {
    if (payload === null || typeof payload !== "object" || Array.isArray(payload)) {
      throw new Error("payload is required (an object such as { kind: \"paye\", ... })");
    }
    return this.request("POST", "/v1/tax/statutory", payload);
  }

  suggest(query: string) {
    if (typeof query !== "string" || !query.trim()) throw new Error("query is required");
    return this.request("GET", `/v1/tax/suggest?q=${encodeURIComponent(query)}`);
  }

  createInvoice(payload: Record<string, unknown>) {
    if (payload === null || typeof payload !== "object" || Array.isArray(payload)) {
      throw new Error("payload is required (an invoice object with lines)");
    }
    return this.request("POST", "/v1/invoices", payload);
  }
}
