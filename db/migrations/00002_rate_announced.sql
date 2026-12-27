-- +goose Up
-- 手数料率を CommissionRateSet で知らせたか。イベントができる前に承認した店舗では false。
ALTER TABLE shops ADD COLUMN rate_announced boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE shops DROP COLUMN rate_announced;
