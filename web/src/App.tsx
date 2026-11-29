import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, ApiError, type Order, type Product, type Receipt } from "./api";
import { lineTax, money } from "./money";

const STORES = ["store-1", "store-2"];

type Cart = Record<string, number>; // product id -> quantity

export default function App() {
  const [storeId, setStoreId] = useState(STORES[0]);
  const [products, setProducts] = useState<Product[]>([]);
  const [cart, setCart] = useState<Cart>({});
  const [error, setError] = useState<string | null>(null);
  const [paying, setPaying] = useState(false);
  const [paid, setPaid] = useState<{ order: Order; receipt: Receipt | null } | null>(null);

  // One idempotency key per cart content. If a request fails halfway and the
  // cashier presses Pay again, the same key is sent, so no duplicate order.
  const idempotencyKey = useRef(crypto.randomUUID());
  const changeCart = (next: Cart) => {
    idempotencyKey.current = crypto.randomUUID();
    setCart(next);
  };

  const loadProducts = useCallback(() => {
    api.products(storeId).then(setProducts).catch((e: Error) => setError(e.message));
  }, [storeId]);
  useEffect(loadProducts, [loadProducts]);

  const byId = useMemo(() => new Map(products.map((p) => [p.id, p])), [products]);
  const cartLines = Object.entries(cart)
    .map(([id, qty]) => ({ product: byId.get(id), qty }))
    .filter((l): l is { product: Product; qty: number } => l.product !== undefined);

  // Display-only estimate; the order service is the source of truth for totals.
  const estimate = cartLines.reduce(
    (acc, { product, qty }) => {
      const net = product.price_cents * qty;
      return { net: acc.net + net, tax: acc.tax + lineTax(net, product.tax_bps) };
    },
    { net: 0, tax: 0 },
  );

  const add = (p: Product) => {
    const inCart = cart[p.id] ?? 0;
    if (inCart >= p.stock) return;
    changeCart({ ...cart, [p.id]: inCart + 1 });
  };
  const remove = (p: Product) => {
    const next = { ...cart, [p.id]: (cart[p.id] ?? 0) - 1 };
    if (next[p.id] <= 0) delete next[p.id];
    changeCart(next);
  };
  const switchStore = (id: string) => {
    setStoreId(id);
    changeCart({});
  };

  async function pay() {
    setPaying(true);
    setError(null);
    try {
      const lines = cartLines.map((l) => ({ product_id: l.product.id, quantity: l.qty }));
      const created = await api.createOrder(storeId, lines, idempotencyKey.current);
      const order = await api.pay(created.id);
      setPaid({ order, receipt: null });
      setCart({});
      loadProducts(); // stock changed
      // The receipt is rendered asynchronously from the outbox: poll briefly.
      for (let i = 0; i < 20; i++) {
        const receipt = await api.receipt(order.id);
        if (receipt) {
          setPaid({ order, receipt });
          break;
        }
        await new Promise((r) => setTimeout(r, 500));
      }
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Network error, press Pay to retry safely.");
    } finally {
      setPaying(false);
    }
  }

  return (
    <div className="app">
      <header>
        <h1>Retail POS</h1>
        <div className="stores" role="tablist">
          {STORES.map((s) => (
            <button key={s} className={s === storeId ? "active" : ""} onClick={() => switchStore(s)}>
              {s}
            </button>
          ))}
        </div>
      </header>

      {error && <div className="error" role="alert">{error}</div>}

      <main>
        <section className="grid" aria-label="Products">
          {products.map((p) => (
            <button key={p.id} className="tile" disabled={p.stock - (cart[p.id] ?? 0) <= 0} onClick={() => add(p)}>
              <span className="name">{p.name}</span>
              <span className="price">{money(p.price_cents)}</span>
              <span className="stock">{p.stock - (cart[p.id] ?? 0)} left</span>
            </button>
          ))}
        </section>

        <aside className="side">
          {paid ? (
            <ReceiptView paid={paid} onNewSale={() => setPaid(null)} />
          ) : (
            <section className="cart" aria-label="Cart">
              <h2>Cart</h2>
              {cartLines.length === 0 && <p className="muted">Tap a product to add it.</p>}
              <ul>
                {cartLines.map(({ product, qty }) => (
                  <li key={product.id}>
                    <span className="grow">{product.name}</span>
                    <button className="round" aria-label={`Remove one ${product.name}`} onClick={() => remove(product)}>−</button>
                    <span className="qty">{qty}</span>
                    <button className="round" aria-label={`Add one ${product.name}`} onClick={() => add(product)}>+</button>
                    <span className="amount">{money(product.price_cents * qty)}</span>
                  </li>
                ))}
              </ul>
              <dl>
                <dt>Subtotal</dt><dd>{money(estimate.net)}</dd>
                <dt>Tax (est.)</dt><dd>{money(estimate.tax)}</dd>
                <dt className="total">Total</dt><dd className="total">{money(estimate.net + estimate.tax)}</dd>
              </dl>
              <button className="pay" disabled={cartLines.length === 0 || paying} onClick={pay}>
                {paying ? "Processing…" : "Pay"}
              </button>
            </section>
          )}
        </aside>
      </main>
    </div>
  );
}

function ReceiptView({ paid, onNewSale }: { paid: { order: Order; receipt: Receipt | null }; onNewSale: () => void }) {
  const { order, receipt } = paid;

  function download() {
    if (!receipt) return;
    const bytes = Uint8Array.from(atob(receipt.escpos_base64), (c) => c.charCodeAt(0));
    const url = URL.createObjectURL(new Blob([bytes], { type: "application/octet-stream" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = `receipt-${order.id.slice(0, 8)}.escpos`;
    a.click();
    URL.revokeObjectURL(url);
  }

  return (
    <section className="receipt" aria-label="Receipt">
      <h2>Paid {money(order.total_cents)}</h2>
      {receipt ? <pre>{receipt.text}</pre> : <p className="muted">Rendering receipt…</p>}
      <div className="actions">
        <button onClick={download} disabled={!receipt}>Download ESC/POS</button>
        <button className="pay" onClick={onNewSale}>New sale</button>
      </div>
    </section>
  );
}
