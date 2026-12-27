// server は seller を起動する。
package main

import (
	"net/http"

	"connectrpc.com/connect"
	"github.com/tsutsumi389/nakamise-contracts/gen/go/nakamise/seller/v1/sellerv1connect"
	"github.com/tsutsumi389/nakamise-service-kit/app"
	"github.com/tsutsumi389/nakamise-service-kit/event"

	"github.com/tsutsumi389/nakamise-seller/db"
	"github.com/tsutsumi389/nakamise-seller/internal/shop"
)

func main() {
	app.Main("seller", db.Migrations(), setup)
}

// setup はAPIを組み立てる。
func setup(a *app.App) error {
	h := &shop.Handler{DB: a.DB, Outbox: event.NewOutbox(a.Name)}
	a.Server.Handle(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return sellerv1connect.NewSellerServiceHandler(h, opts...)
	})
	a.Go(h.AnnounceRates)
	return nil
}
