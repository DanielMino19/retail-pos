-- Demo data: a small cafe menu sold in two stores.
INSERT INTO products (id, sku, name, price_cents, tax_bps) VALUES
  ('00000000-0000-4000-8000-000000000001', 'COF-ESP', 'Espresso',          250, 1900),
  ('00000000-0000-4000-8000-000000000002', 'COF-LAT', 'Latte',             390, 1900),
  ('00000000-0000-4000-8000-000000000003', 'COF-CAP', 'Cappuccino',        380, 1900),
  ('00000000-0000-4000-8000-000000000004', 'BAK-CRO', 'Croissant',         320, 700),
  ('00000000-0000-4000-8000-000000000005', 'BAK-MUF', 'Blueberry Muffin',  350, 700),
  ('00000000-0000-4000-8000-000000000006', 'SND-HAM', 'Ham & Cheese Toastie', 690, 700),
  ('00000000-0000-4000-8000-000000000007', 'DRK-OJ',  'Orange Juice',      410, 1900),
  ('00000000-0000-4000-8000-000000000008', 'DRK-WAT', 'Still Water 50cl',  180, 1900);

INSERT INTO store_stock (store_id, product_id, quantity)
SELECT s.store_id, p.id, s.qty
FROM products p
CROSS JOIN (VALUES ('store-1', 40), ('store-2', 25)) AS s (store_id, qty);
