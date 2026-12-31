package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/index"
	"github.com/ytvee-dev/gaming-setup-configurator-backend/internal/catalog/query"
)

// TestServeManualAcceptance runs the real pilot router on a disposable database.
func TestServeManualAcceptance(t *testing.T) {
	if os.Getenv("GSC_MANUAL_ACCEPTANCE") != "1" {
		t.Skip("interactive acceptance fixture")
	}
	server := New(t.TempDir(), "")
	if err := server.Bootstrap(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.ResetBootstrapState() })
	if err := server.RunAllMigrations(); err != nil {
		t.Fatal(err)
	}
	observedAt := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
	for _, version := range []string{"issue37-a", "issue37-b"} {
		if err := query.StageVersion(server, version, manualAcceptanceProducts(version == "issue37-b", observedAt)); err != nil {
			t.Fatal(err)
		}
	}
	router, err := apis.NewRouter(server)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.OnServe().Trigger(&core.ServeEvent{App: server, Router: router}); err != nil {
		t.Fatal(err)
	}
	pilot, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:38090")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/", pilot)
	stop := make(chan struct{}, 1)
	mux.HandleFunc("POST /fixture/stop", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		select {
		case stop <- struct{}{}:
		default:
		}
	})
	mux.HandleFunc("POST /fixture/{version}", func(w http.ResponseWriter, r *http.Request) {
		version := r.PathValue("version")
		if version != "issue37-a" && version != "issue37-b" && version != "none" {
			http.NotFound(w, r)
			return
		}
		err := server.RunInTransaction(func(tx core.App) error {
			pointer, err := tx.FindRecordById(index.CollectionName, index.PublishedID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if version == "none" {
				if pointer == nil {
					return nil
				}
				return tx.Delete(pointer)
			}
			if pointer == nil {
				collection, err := tx.FindCollectionByNameOrId(index.CollectionName)
				if err != nil {
					return err
				}
				pointer = core.NewRecord(collection)
				pointer.Id = index.PublishedID
			}
			pointer.Set("version", version)
			pointer.Set("observedAt", observedAt)
			pointer.Set("cities", []index.City{{ID: "ala", Name: "Алматы"}, {ID: "ast", Name: "Астана"}})
			return tx.Save(pointer)
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	httpServer := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	defer httpServer.Close()
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	finished := make(chan error, 1)
	go func() { finished <- httpServer.Serve(listener) }()
	t.Log("acceptance API at http://127.0.0.1:38090")
	select {
	case <-interrupt:
	case <-stop:
	case err := <-finished:
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func manualAcceptanceProducts(second bool, observedAt time.Time) []query.Projection {
	product := func(sku, category string, price *int64) query.Projection {
		return query.Projection{SKU: sku, Category: category, Title: sku, URL: "https://store.example/" + sku,
			ObservedAt: observedAt, PriceKzt: price, StockComplete: true,
			CityOffers: []query.CityOffer{{CityID: "ala", PriceKzt: price}, {CityID: "ast", PriceKzt: price}},
			Facets:     map[string][]string{"brand": {"Alpha"}}}
	}
	estimate := func(sku, category string, specs map[string]string) query.Projection {
		item := product(sku, category, new(int64(8000)))
		item.EstimateOnly = true
		item.CityOffers = nil
		item.Specs = specs
		return item
	}
	storagePrice := new(int64(5000))
	if second {
		storagePrice = nil
	}
	sold := product("GPU-Sold", "gpu", new(int64(31000)))
	sold.CityOffers = nil
	unknown := product("SSD-Unknown", "storage", nil)
	unknown.CityOffers = nil
	unknown.StockComplete = false
	products := []query.Projection{
		product("GPU-01", "gpu", new(int64(10000))),
		sold,
		product("RAM-01", "memory", new(int64(20000))),
		product("RAM-02", "memory", new(int64(23000))),
		product("CPU-01", "cpu", new(int64(7000))),
		product("SSD-01", "storage", storagePrice),
		unknown,
		product("SSD-Zero", "storage", new(int64(0))),
		product("PSU-01", "psu", new(int64(6000))),
		estimate("Board-ATX", "motherboard", map[string]string{"PCB Form Factor": "ATX"}),
		estimate("Case-Small", "case", map[string]string{"CPU Cooler Height Limit": "150mm", "Motherboard Support": "mATX"}),
		estimate("Case-Unknown", "case", map[string]string{"Color": "Green"}),
		estimate("Cooler-160", "cooling", map[string]string{"Product Dimensions": "100×100×160 mm(L×W×H)"}),
	}
	for i := 2; i <= 17; i++ {
		item := product(fmt.Sprintf("GPU-%02d", i), "gpu", new(int64(10000+i*1000)))
		if i%2 == 0 {
			item.Facets["brand"] = []string{"Beta"}
		}
		products = append(products, item)
	}
	return products
}
