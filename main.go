// Command payment-gateway-settlement-reconciler checks whether a payment
// gateway actually paid a small business for each order. It takes the
// gateway's settlement report, the shop's own order export and, optionally, the
// bank statement; matches every payout line to an order; rebuilds each order's
// fee, tax on the fee, refunds and chargebacks; flags what is unsettled,
// short-settled, held or refunded twice; and books each payout as a journal
// entry with the gateway's fee and the GST or VAT on it split out.
//
// It is one binary using only the Go standard library. It serves a small web
// interface on the loopback address and keeps everything in one JSON file on
// the same machine. It makes no outbound network connection of any kind.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; loopback only unless you deliberately change it")
	data := flag.String("data", "./payment-gateway-settlement-reconciler-data.json", "path to the local data file")
	flag.Parse()
	if err := run(*addr, *data); err != nil {
		log.Fatalf("payment-gateway-settlement-reconciler: %v", err)
	}
}

func run(addr, data string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}
	server := &http.Server{
		Handler:           NewServer(store, ui),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	out := log.New(os.Stdout, "", 0)
	out.Printf("Payment-gateway settlement reconciler")
	out.Printf("  open      http://%s", listener.Addr().String())
	out.Printf("  data file %s", store.Path())
	out.Printf("  offline   nothing is sent anywhere; stop with Ctrl-C")
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
