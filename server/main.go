// The open PigeonDrop server: receives recordings from the watch, keeps them in one folder and plays them in a browser.
// One program, one person, no other services. See README.md.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, nil)))
	port := cmp.Or(os.Getenv("PORT"), "8080")
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" { // the image has no curl
		c := http.Client{Timeout: 4 * time.Second}
		r, err := c.Get("http://127.0.0.1:" + port + "/healthz")
		if err != nil || r.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	if err := run(port); err != nil {
		slog.Error("the server stopped", "error", err)
		os.Exit(1)
	}
}

func run(port string) error {
	st, err := openStore(cmp.Or(os.Getenv("DATA_DIR"), "data"))
	if err != nil {
		return err
	}
	defer st.db.Close()
	s := &server{store: st}
	p, err := st.password()
	if err != nil {
		return err
	}
	if p == "" {
		s.setupCode = newSecret()
		fmt.Printf("\n  Choose your password here (replace the name with your server's):\n  https://YOUR-SERVER/setup?code=%s\n\n", s.setupCode)
	}
	srv := &http.Server{Addr: ":" + port, Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, WriteTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		limit, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		done <- srv.Shutdown(limit)
	}()
	slog.Info("listening", "port", port)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-done
}
