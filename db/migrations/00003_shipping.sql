-- +goose Up
ALTER TABLE shops
    -- 注文から発送までの営業日の数。0 なら約束しない
    ADD COLUMN lead_days integer NOT NULL DEFAULT 0 CHECK (lead_days BETWEEN 0 AND 90),
    -- 毎週の休業日。0 が日曜、6 が土曜
    ADD COLUMN closed_weekdays integer[] NOT NULL DEFAULT '{}',
    -- [{"first": "2027-01-01", "last": "2027-01-03"}]
    ADD COLUMN closed_periods jsonb NOT NULL DEFAULT '[]',
    -- 送料が違う都道府県。[{"prefecture": "北海道", "fee_yen": 1200}]
    ADD COLUMN regional_fees jsonb NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE shops DROP COLUMN lead_days, DROP COLUMN closed_weekdays, DROP COLUMN closed_periods, DROP COLUMN regional_fees;
