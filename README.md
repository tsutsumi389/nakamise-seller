# nakamise-seller

出店の申込と審査、店舗の情報、送料、休止と退店を扱います。

店舗の状態は、審査中、営業中、休止中、退店、不承認の5つです。運営が休止した店舗は、運営だけが再開できます。
販売手数料率は店舗ごとに運営が決めます。承認したときと変えたときに `CommissionRateSet` を出し、その後に成立した注文に使われます。
状態が変わると `ShopApproved`、`ShopSuspended`、`ShopResumed`、`ShopClosed` を出します。
承認の後に名前が変わると `ShopRenamed` を出します。

送料は、店舗ごとの基本の額と、都道府県ごとに違う額で決めます。買い上げの額で無料にできます。
店舗は、注文から何営業日以内に発送するかと、休業日（毎週の曜日と、続けて休む期間）を決められます。注文の翌日から数えた発送の期限は、`GetPublicShop` の `ship_by` で返します。計算はここだけで行い、画面と order はこの値を使います。

店舗は、店舗のページの見た目（ロゴ、メインの画像、言葉、色、書体、先頭の形、商品の並べ方）と、お知らせ、読み物とおすすめの段を決められます（`SetShopDesign`）。審査はせず、すぐに反映します。問題があれば、運営が店舗を休止します。休止中は、出店者は直せますが、`GetPublicShop` では返しません。再開すると元に戻ります。段に入れた商品がこの店舗のものか、販売中かは、見せるときに購入画面が確かめます。

審査、手数料率の変更、運営による休止と再開には、運営の役割 `shop_reviewer` か `admin` が必要です。

## 開発

```sh
export TEST_DATABASE_URL=postgres://postgres:postgres@127.0.0.1:5432/postgres
make check     # 形式、静的検査、テスト
make generate  # db/ を変えたあと
```

## 起動に必要な環境変数

`DATABASE_URL`、`NATS_URL`、`AUTH_ISSUER`、`AUTH_JWKS_URL`、`AUTH_AUDIENCE`。`PORT` の既定は 8080 です。
手元での起動は [nakamise-platform](https://github.com/tsutsumi389/nakamise-platform) を使います。

## 決まり

- テーブルへの問い合わせは、必ず `shop_id` で絞ります。
- 店舗のデータを扱う操作は、最初に `authn.RequireShop` を呼びます。
- 他のサービスのDBは読みません。APIかイベントを使います。
- `db/migrations` の適用済みのファイルは変えず、新しい番号で足します。
