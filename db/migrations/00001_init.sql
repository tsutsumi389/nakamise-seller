-- +goose Up
CREATE TABLE shops (
    id                  uuid PRIMARY KEY,
    owner_subject       text NOT NULL,
    idempotency_key     text NOT NULL,
    status              text NOT NULL CHECK (status IN ('applied', 'active', 'suspended', 'closed', 'rejected')),
    status_reason       text NOT NULL DEFAULT '',
    suspended_by_staff  boolean NOT NULL DEFAULT false,
    commission_rate_bps integer NOT NULL DEFAULT 0 CHECK (commission_rate_bps BETWEEN 0 AND 10000),
    -- お客さまに表示する情報
    name                text NOT NULL,
    description         text NOT NULL,
    legal_name          text NOT NULL,
    address             text NOT NULL,
    phone               text NOT NULL,
    email               text NOT NULL,
    invoice_number      text NOT NULL,
    -- 送料。税込みの円
    flat_fee_yen        bigint NOT NULL DEFAULT 0 CHECK (flat_fee_yen >= 0),
    free_threshold_yen  bigint NOT NULL DEFAULT 0 CHECK (free_threshold_yen >= 0),
    -- イベントに入れる、店舗ごとに増える番号
    revision            bigint NOT NULL DEFAULT 0,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (owner_subject, idempotency_key)
);
CREATE INDEX shops_status ON shops (status, id);

-- +goose Down
DROP TABLE shops;
