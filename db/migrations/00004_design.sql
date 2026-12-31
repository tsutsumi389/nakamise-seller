-- +goose Up
-- 店舗のページの見た目と読み物。nakamise-contracts の ShopDesign を JSON にしたもの
ALTER TABLE shops ADD COLUMN design jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE shops DROP COLUMN design;
