// Thin typed client for the gateway's REST API. Amounts are integer cents.

export interface Product {
  id: string;
  sku: string;
  name: string;
  price_cents: number;
  tax_bps: number;
  stock: number;
}

export interface OrderLine {
  product_id: string;
  name: string;
  quantity: number;
  unit_price_cents: number;
  net_cents: number;
  tax_cents: number;
}

export interface Order {
  id: string;
  store_id: string;
  status: "open" | "paid" | "cancelled";
  lines: OrderLine[];
  subtotal_cents: number;
  tax_cents: number;
  total_cents: number;
}

export interface Receipt {
  order_id: string;
  text: string;
  escpos_base64: string;
}

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init);
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, body.error ?? res.statusText);
  return body as T;
}

export const api = {
  products: (storeId: string) => request<Product[]>(`/api/products?store_id=${encodeURIComponent(storeId)}`),

  /** The Idempotency-Key makes retries safe: the same key never creates a second order. */
  createOrder: (storeId: string, lines: { product_id: string; quantity: number }[], idempotencyKey: string) =>
    request<Order>("/api/orders", {
      method: "POST",
      headers: { "Content-Type": "application/json", "Idempotency-Key": idempotencyKey },
      body: JSON.stringify({ store_id: storeId, lines }),
    }),

  pay: (orderId: string) => request<Order>(`/api/orders/${orderId}/pay`, { method: "POST" }),

  /** Resolves null while the receipts service has not rendered the receipt yet (404). */
  receipt: async (orderId: string): Promise<Receipt | null> => {
    try {
      return await request<Receipt>(`/api/orders/${orderId}/receipt`);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) return null;
      throw e;
    }
  },
};
