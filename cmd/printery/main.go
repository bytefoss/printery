package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // quota resets follow TZ; the slim image may have no zoneinfo

	"github.com/bytefoss/printery/internal/airprint"
	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/clientip"
	"github.com/bytefoss/printery/internal/config"
	"github.com/bytefoss/printery/internal/cups"
	"github.com/bytefoss/printery/internal/db"
	"github.com/bytefoss/printery/internal/discovery"
	"github.com/bytefoss/printery/internal/escl"
	"github.com/bytefoss/printery/internal/files"
	"github.com/bytefoss/printery/internal/ipp"
	"github.com/bytefoss/printery/internal/jobs"
	"github.com/bytefoss/printery/internal/printers"
	"github.com/bytefoss/printery/internal/scans"
	"github.com/bytefoss/printery/internal/server"
	"github.com/bytefoss/printery/internal/users"
	"github.com/bytefoss/printery/web"
)

func main() {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config error:", err)
		os.Exit(1)
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		scheme := "http"
		if cfg.TLSCertFile != "" {
			scheme = "https"
		}
		os.Exit(healthcheckURL(scheme+"://127.0.0.1:"+strconv.Itoa(cfg.Port)+"/healthz", cfg.TLSCertFile != ""))
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel})))
	if err := run(cfg); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// healthcheckURL backs the Docker HEALTHCHECK: exit 0 only if url answers 200.
func healthcheckURL(url string, insecureTLS bool) int {
	c := http.Client{Timeout: 4 * time.Second}
	if insecureTLS {
		// loopback to our own server; the cert names the public host, not 127.0.0.1
		c.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	}
	resp, err := c.Get(url)
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// trustedNetworkUser picks the account bypassed requests act as: the built-in guest, or
// TRUSTED_NETWORKS_USER, which must not be an admin. Empty means no bypass.
func trustedNetworkUser(ctx context.Context, cfg config.Config, s *auth.Store) (string, error) {
	if len(cfg.TrustedNetworks) == 0 {
		return "", nil
	}
	if cfg.TrustedNetworksUser == "" {
		if _, err := s.EnsureGuest(ctx); err != nil {
			return "", err
		}
		return auth.GuestUsername, nil
	}
	u, err := s.UserByName(ctx, cfg.TrustedNetworksUser)
	switch {
	case errors.Is(err, auth.ErrNoUser):
		slog.Warn("TRUSTED_NETWORKS_USER does not exist yet; trusted networks must log in until it does", "user", cfg.TrustedNetworksUser)
	case err != nil:
		return "", err
	case u.IsAdmin():
		return "", fmt.Errorf("TRUSTED_NETWORKS_USER: %q is an admin; a bypass never grants admin", cfg.TrustedNetworksUser)
	}
	return cfg.TrustedNetworksUser, nil
}

func run(cfg config.Config) error {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return err
	}
	d, err := db.Open(filepath.Join(cfg.DataDir, "printery.db"))
	if err != nil {
		return err
	}
	defer d.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	sup := &cups.Supervisor{
		Cmd: func() *exec.Cmd {
			c := exec.Command("cupsd", "-f", "-c", "/etc/cups/cupsd.conf")
			c.Stderr = os.Stderr
			return c
		},
		Socket: cfg.CupsServer,
		Log:    slog.Default(),
	}
	cupsClient := &cups.Client{R: cups.ExecRunner{Env: []string{"CUPS_SERVER=" + cfg.CupsServer}}}
	printerSvc := &printers.Service{
		DB:          d,
		Cups:        cupsClient,
		Query:       ipp.Query,
		QueryStatus: ipp.QueryStatus,
		Browser:     discovery.DNSSDBrowser{},
		Scan:        &escl.Client{},
		CupsPPDDir:  "/etc/cups/ppd",
		PPDCacheDir: filepath.Join(cfg.DataDir, "ppd"),
	}
	sup.OnRestart = func(ctx context.Context) {
		if err := printerSvc.Reconcile(ctx); err != nil {
			slog.Error("restore queues after cupsd restart", "err", err)
		}
	}
	if err := sup.Start(ctx); err != nil {
		return err
	}
	if err := printerSvc.Reconcile(ctx); err != nil {
		return err
	}
	uploadDir := filepath.Join(cfg.DataDir, "uploads")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return err
	}
	fileStore := &files.Store{DB: d, Dir: uploadDir, MaxBytes: cfg.MaxUploadBytes, ToPDF: files.CupsfilterToPDF(cfg.MaxUploadBytes)}
	if _, err := exec.LookPath("soffice"); err == nil { // only the full image has LibreOffice
		fileStore.Office = files.SofficeToPDF(cfg.ConvertTimeout)
		slog.Info("office conversion enabled", "timeout", cfg.ConvertTimeout)
	}
	hub := jobs.NewHub()
	janitor := &files.Janitor{DB: d, Dir: uploadDir, Retention: cfg.FileRetention, Log: slog.Default()}
	go janitor.Run(ctx, 10*time.Minute)
	jobSvc := &jobs.Service{DB: d, Printers: printerSvc, Files: fileStore, Cups: cupsClient, Hub: hub}
	poller := &jobs.Poller{DB: d, Lister: cups.IPPJobLister{Socket: cfg.CupsServer}, Hub: hub, Interval: 2 * time.Second,
		Reachable: func(ctx context.Context, id string) bool {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_, err := printerSvc.Status(ctx, id)
			return !errors.Is(err, ipp.ErrUnreachable)
		}}
	if cfg.FileRetention == 0 { // delete as soon as a job ends
		jobSvc.OnTerminal, poller.OnTerminal = janitor.Trigger, janitor.Trigger
	}
	go poller.Run(ctx)

	gateway := &airprint.Gateway{
		Jobs:    jobSvc,
		Backend: airprint.SocketTransport(cfg.CupsServer),
		Allowed: func(a netip.Addr) bool { return airprint.LocalAddr(a, airprint.HostNets()) },
	}
	sharing := &airprint.Manager{Printers: printerSvc.List, Gateway: gateway, Adv: airprint.MDNS{}, Port: cfg.CupsPort}
	gateway.Shared = sharing.Shared
	printerSvc.Sharing = sharing
	sharingDone := make(chan struct{})
	go func() { defer close(sharingDone); sharing.Run(ctx) }()

	scanSvc := &scans.Service{DB: d, Dir: filepath.Join(cfg.DataDir, "scans"), Scanners: printerSvc, Client: &escl.Client{}}
	scansDone := make(chan struct{})
	go func() { defer close(scansDone); scanSvc.Run(ctx) }()

	authStore := &auth.Store{DB: d, SessionTTL: cfg.SessionTTL}
	bypassUser, err := trustedNetworkUser(ctx, cfg, authStore)
	if err != nil {
		return err
	}
	webFS, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	if _, err := fs.Stat(webFS, "index.html"); err != nil {
		slog.Warn("web UI not built; run npm run build in web/")
		webFS = nil
	}

	srv := &http.Server{
		IdleTimeout: 120 * time.Second, // no WriteTimeout: SSE responses are long-lived
		Addr:        ":" + strconv.Itoa(cfg.Port),
		Handler: server.New(server.Deps{
			Auth:       authStore,
			BypassUser: bypassUser,
			Policy:     &clientip.Policy{Proxies: cfg.TrustedProxies, Networks: cfg.TrustedNetworks},
			Healthy:    sup.Healthy,
			Mount: func(mux *http.ServeMux, mw *auth.Middleware) {
				(&printers.Handlers{S: printerSvc}).Register(mux, mw)
				(&files.Handlers{S: fileStore}).Register(mux, mw)
				(&jobs.Handlers{S: jobSvc}).Register(mux, mw)
				(&scans.Handlers{S: scanSvc}).Register(mux, mw)
				(&users.Handlers{S: &users.Service{DB: d, Auth: authStore, Quota: jobSvc.Quota, PagesThisMonth: jobs.PagesThisMonth, Office: fileStore.Office != nil}}).Register(mux, mw)
			},
			Web: webFS,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	srv.RegisterOnShutdown(hub.Close) // SSE streams never go idle, so end them or Shutdown waits out its timeout
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			slog.Error("shutdown", "err", err)
		}
	}()
	slog.Info("listening", "addr", srv.Addr, "data_dir", cfg.DataDir, "tls", cfg.TLSCertFile != "")
	serve := srv.ListenAndServe
	if cfg.TLSCertFile != "" {
		serve = func() error { return srv.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile) }
	}
	if err := serve(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-shutdownDone // ListenAndServe returns as soon as Shutdown starts; wait for it to drain
	<-sharingDone  // so phones hear that shared printers are gone
	<-scansDone    // so scanners are released and scanned pages deleted
	return nil
}
