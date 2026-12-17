package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/handler"
	"github.com/Chebrolupavanapranavi/upi-reconciler/internal/store"
)

const shutdownTimeout = 10 * time.Second

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var txnStore store.Store
	if databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL")); databaseURL != "" {
		connectCtx, cancel := context.WithTimeout(sigCtx, 5*time.Second)
		pgStore, err := store.NewPostgresStore(connectCtx, databaseURL)
		cancel()
		if err != nil {
			log.Fatalf("failed to connect to PostgreSQL: %v", err)
		}
		defer pgStore.Close()
		txnStore = pgStore
		log.Printf("using PostgreSQL store")
	} else {
		txnStore = store.NewMemoryStore()
		log.Printf("DATABASE_URL not set; using in-memory store")
	}

	txnHandler := handler.NewTxnHandler(txnStore)

	srv := &http.Server{
		Addr:              addr,
		Handler:           newRouter(txnHandler),
		ReadHeaderTimeout: 5 * time.Second,
	}

	if err := serveWithGracefulShutdown(sigCtx, stop, srv, shutdownTimeout); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

func newRouter(txnHandler *handler.TxnHandler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", txnHandler.Health)
	mux.HandleFunc("/transactions", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			txnHandler.ListTransactions(w, r)
		case http.MethodPost:
			txnHandler.IngestTransaction(w, r)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/transactions/csv", txnHandler.IngestCSV)
	mux.HandleFunc("/summary", txnHandler.MonthlySummary)

	return loggingMiddleware(mux)
}

func serveWithGracefulShutdown(ctx context.Context, stop context.CancelFunc, srv *http.Server, timeout time.Duration) error {
	errCh := make(chan error, 1)
	go func() {
		log.Printf("upi-reconciler listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		if stop != nil {
			stop()
		}
		log.Printf("shutdown signal received; draining active connections...")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		if err := <-errCh; err != nil {
			return err
		}
		log.Printf("server stopped cleanly")
		return nil
	}
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s (%s)", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}
