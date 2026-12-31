-- 店舗そのもののテーブルなので、shop_id の代わりに id で絞る。

-- name: InsertShop :execrows
INSERT INTO shops (id, owner_subject, idempotency_key, status, name, description, legal_name, address, phone, email, invoice_number)
VALUES ($1, $2, $3, 'applied', $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (owner_subject, idempotency_key) DO NOTHING;

-- name: GetShopByKey :one
SELECT * FROM shops WHERE owner_subject = $1 AND idempotency_key = $2;

-- name: GetShop :one
SELECT * FROM shops WHERE id = $1;

-- name: LockShop :one
SELECT * FROM shops WHERE id = $1 FOR UPDATE;

-- name: ListShopsByOwner :many
SELECT * FROM shops WHERE owner_subject = $1 ORDER BY id;

-- name: ListShops :many
SELECT * FROM shops
WHERE (sqlc.arg(status)::text = '' OR status = sqlc.arg(status)) AND id > sqlc.arg(after)
ORDER BY id LIMIT sqlc.arg(max_rows);

-- name: UpdateShop :one
UPDATE shops SET
    status = $2, status_reason = $3, suspended_by_staff = $4, commission_rate_bps = $5,
    name = $6, description = $7, legal_name = $8, address = $9, phone = $10, email = $11, invoice_number = $12,
    flat_fee_yen = $13, free_threshold_yen = $14,
    lead_days = $15, closed_weekdays = $16, closed_periods = $17, regional_fees = $18, design = $19, revision = revision + 1, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: MarkRateAnnounced :exec
UPDATE shops SET rate_announced = true WHERE id = $1;

-- name: LockUnannouncedShops :many
SELECT * FROM shops WHERE NOT rate_announced AND status IN ('active', 'suspended', 'closed') ORDER BY id FOR UPDATE;
