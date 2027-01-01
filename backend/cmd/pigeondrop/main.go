// Command pigeondrop is the PigeonDrop server.
//
//	pigeondrop serve          run the HTTP server
//	pigeondrop migrate up     apply pending database migrations
//	pigeondrop migrate status list migrations and whether they are applied
//	pigeondrop invite ...     create, list and revoke invitation codes
//	pigeondrop user ...       list users, set a password
//	pigeondrop stt ...        speech recognition: queue status, queue old recordings, retry failed ones
//	pigeondrop telegram ...   Telegram bot: check that it can be used
//	pigeondrop mail ...       email: send a test letter
//	pigeondrop encryption ... encryption of recordings: make a key, state, check
//	pigeondrop healthcheck    exit 0 if the local server answers /healthz (for Docker)
//	pigeondrop version
//
// All settings come from environment variables; see internal/config.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/config"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/db"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/db/dbgen"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/httpapi"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/mail"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/seal"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/storage"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/supervise"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/telegram"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/transcribe"
)

// version is set at build time: go build -ldflags "-X main.version=1.2.3".
var version = "dev"

const usage = `usage: pigeondrop <command>

commands:
  serve             run the HTTP server
  migrate up        apply pending database migrations
  migrate status    list migrations and whether they are applied
  invite create     print a new invitation code        (also: invite list, invite revoke <id>)
  user list         list users                         (also: user set-password <email>)
  stt status        speech recognition queue           (also: stt check, stt enqueue -missing, stt retry -failed)
  telegram check    ask Telegram who the bot is        (also: telegram status)
  mail check <to>   send a test email
  encryption check  open every recording             (also: encryption status, encryption new-key)
  healthcheck       exit 0 if the local server answers /healthz
  version           print the version
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "pigeondrop:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errors.New("no command given")
	}

	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, version)
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	case "healthcheck":
		return healthcheck(ctx, getenv)
	case "encryption":
		if len(args) == 2 && args[1] == "new-key" { // before any settings: this is how the first key is made
			key, err := seal.NewKey()
			if err != nil {
				return err
			}
			fmt.Fprintln(stdout, key)
			return nil
		}
		cfg, err := config.Load(getenv)
		if err != nil {
			return fmt.Errorf("configuration:\n%w", err)
		}
		return admin(ctx, cfg, args[0], args[1:], stdin, stdout, stderr)
	case "serve":
		cfg, err := config.Load(getenv)
		if err != nil {
			return fmt.Errorf("configuration:\n%w", err)
		}
		return serve(ctx, cfg, newLogger(stdout, cfg.LogLevel))
	case "migrate":
		cfg, err := config.Load(getenv)
		if err != nil {
			return fmt.Errorf("configuration:\n%w", err)
		}
		return migrate(ctx, cfg, args[1:], stdout)
	case "invite", "user", "stt", "telegram", "mail":
		cfg, err := config.Load(getenv)
		if err != nil {
			return fmt.Errorf("configuration:\n%w", err)
		}
		return admin(ctx, cfg, args[0], args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func newLogger(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}))
}

func serve(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := db.Connect(ctx, cfg.DatabaseURL, cfg.MaxDBConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	if cfg.MigrateOnStart {
		applied, err := db.MigrateUp(ctx, pool)
		if err != nil {
			return err
		}
		logger.Info("migrations applied", "count", applied)
	}
	pending, err := db.Pending(ctx, pool)
	if err != nil {
		return err
	}
	if pending > 0 {
		return fmt.Errorf("%d database migration(s) pending: run `pigeondrop migrate up`, or set MIGRATE_ON_START=true", pending)
	}

	queries := dbgen.New(pool)
	// Every background loop below runs under supervise.Run: a panic in a goroutine of its own is not caught by the
	// HTTP server's recovery and would end the whole process.
	go supervise.Run(ctx, logger, "purge of expired entries", supervise.Settings{}, func(ctx context.Context) {
		purgeExpired(ctx, queries, logger)
	})

	messages, err := storage.NewDisk(filepath.Join(cfg.StorageDir, "messages"))
	if err != nil {
		return err
	}

	sealer, err := seal.Setup(ctx, queries, cfg.EncryptionKey, cfg.EncryptionKeyPrevious)
	if err != nil {
		return fmt.Errorf("encryption: %w", err)
	}
	if sealer.On() {
		logger.Info("encryption is on")
		pass := &seal.Pass{Sealer: sealer, DB: queries, Tx: db.InTx(pool), Files: messages, Logger: logger}
		go supervise.Run(ctx, logger, "encryption of what was stored before", supervise.Settings{}, pass.Run)
	} else {
		logger.Warn("encryption is off: recordings and transcripts are stored in the clear (see ENCRYPTION_KEY)")
	}

	intake, wake, stopWorker, err := startSpeechRecognition(ctx, cfg, queries, messages, sealer, logger)
	if err != nil {
		return err
	}
	// Stops the worker (it gives back the recording it holds) before the database pool is closed.
	defer stopWorker()

	tg, stopTelegram, err := startTelegram(ctx, cfg, queries, db.InTx(pool), messages, sealer, logger)
	if err != nil {
		return err
	}
	// Stops the bot and the delivery worker (which gives back the recording it holds) before the pool is closed.
	defer stopTelegram()
	var telegramBot httpapi.TelegramBot // stays nil, not a nil *telegram.Bot, when the bot is off
	if tg.bot != nil {
		telegramBot = tg.bot
	}

	outbox, stopMail, err := startMail(ctx, cfg, logger)
	if err != nil {
		return err
	}
	// Sends what is waiting, before the pool is closed.
	defer stopMail()
	var mailer httpapi.Mailer // stays nil, not a nil *mail.Outbox, when email is off
	if outbox != nil {
		mailer = outbox
	}

	app := &httpapi.Server{
		Pinger: pool, DB: queries, Messages: messages, Logger: logger, DefaultServerURL: cfg.DefaultServerURL,
		Transcription: intake, TranscriptionWake: wake,
		Telegram: telegramBot, TelegramDelivery: tg.intake, TelegramWake: tg.wake,
		Sealer: sealer, Mail: mailer, OpenRegistration: cfg.OpenRegistration, MaxAccounts: cfg.MaxAccounts, PrivacyURL: cfg.PrivacyURL,
		// AllowedOrigins feeds only the CSRF cross-origin check; the server sends no CORS headers.
		Tx: db.InTx(pool), CookieSecure: cfg.CookieSecure, AllowedOrigins: cfg.AllowedOrigins, TrustProxyHeaders: cfg.TrustProxyHeaders,
		Storage: httpapi.StorageLimits{
			MaxAudioBytes: httpapi.DefaultStorageLimits.MaxAudioBytes, AccountBytes: cfg.AccountStorageBytes, WarnPercent: httpapi.DefaultStorageLimits.WarnPercent,
		},
	}
	srv := &http.Server{
		Addr:              ":" + strconv.Itoa(cfg.Port),
		Handler:           httpapi.NewHandler(app),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go supervise.Run(ctx, logger, "purge of the attempt counters", supervise.Settings{}, app.PurgeLimits)

	failed := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", srv.Addr, "version", version, "default_server_url", cfg.DefaultServerURL)
		failed <- srv.ListenAndServe()
	}()

	select {
	case err := <-failed:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	// A redeploy stops the old container with SIGTERM: stop taking new connections and
	// give requests already in flight (an upload mid-conversion) time to finish.
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	return nil
}

// startSpeechRecognition starts the worker that turns recordings into text, if a service for it is configured.
// It returns what the upload needs to queue a recording (nil if recognition is off), the function that wakes the
// worker, and the function that stops it and waits until it has put its recording back in the queue.
func startSpeechRecognition(ctx context.Context, cfg config.Config, q dbgen.Querier, files storage.Store, sealer *seal.Sealer, logger *slog.Logger) (*transcribe.Intake, func(), func(), error) {
	if cfg.SpeechURL == "" {
		return nil, nil, func() {}, nil
	}
	service, err := transcribe.NewHTTP(cfg.SpeechURL, cfg.SpeechToken, cfg.SpeechTimeout)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("speech recognition: %w", err)
	}
	if cfg.SpeechToken == "" {
		logger.Warn("speech recognition is set up without a token: only a service started without one accepts that")
	}
	worker := transcribe.NewWorker(q, files, service, logger, transcribe.Settings{
		MaxAttempts: cfg.SpeechMaxAttempts,
		MaxAudio:    cfg.SpeechMaxAudio,
		DailyAudio:  cfg.SpeechDailyAudio,
		Sealer:      sealer,
		// A call may take its whole timeout, and the lease must outlast it or another worker could take the
		// recording while the first is still waiting.
		Lease: cfg.SpeechTimeout + 30*time.Second,
	})

	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		supervise.Run(workerCtx, logger, "speech recognition worker", supervise.Settings{}, worker.Run)
	}()
	logger.Info("speech recognition is on", "service", cfg.SpeechURL, "timeout", cfg.SpeechTimeout, "max_attempts", cfg.SpeechMaxAttempts, "max_audio", cfg.SpeechMaxAudio)

	stop := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			logger.Warn("the speech recognition worker did not stop in time")
		}
	}
	return &transcribe.Intake{MaxAudio: cfg.SpeechMaxAudio}, worker.Wake, stop, nil
}

// telegramParts is what the rest of the server uses of the Telegram bot; every field is nil when the bot is off.
type telegramParts struct {
	bot *telegram.Bot
	// intake queues a new recording for its owner's chat; wake tells the delivery worker that there is one.
	intake *telegram.Intake
	wake   func()
}

// startTelegram starts the Telegram bot and the worker that sends recordings, if there is a token for them. It
// returns what the server uses of them and the function that stops both and waits until they have.
func startTelegram(ctx context.Context, cfg config.Config, q dbgen.Querier, tx telegram.TxFunc, files storage.Store, sealer *seal.Sealer, logger *slog.Logger) (telegramParts, func(), error) {
	if cfg.TelegramToken == "" {
		return telegramParts{}, func() {}, nil
	}
	client, err := telegram.NewClient(cfg.TelegramAPIURL, cfg.TelegramToken, cfg.TelegramTimeout)
	if err != nil {
		return telegramParts{}, nil, fmt.Errorf("telegram: %w", err)
	}
	bot := telegram.NewBot(client, q, tx, logger, telegram.BotSettings{PageURL: cfg.DefaultServerURL + "/pair"})
	deliverer := telegram.NewDeliverer(q, files, client, logger, telegram.DeliverySettings{
		// A call may take its whole timeout (a recording goes up with it), and the lease must outlast it or another
		// worker could take the delivery while the first is still waiting.
		Lease:  cfg.TelegramTimeout*2 + 30*time.Second,
		Sealer: sealer,
	})

	botCtx, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	for _, loop := range []struct {
		name string
		run  func(context.Context)
	}{{"telegram bot", bot.Run}, {"telegram delivery worker", deliverer.Run}, {"telegram seen deletions", bot.RunSeenDeletions}} {
		running.Add(1)
		go func() {
			defer running.Done()
			supervise.Run(botCtx, logger, loop.name, supervise.Settings{}, loop.run)
		}()
	}
	logger.Info("telegram is on", "wait_for_text", cfg.TelegramWait, "timeout", cfg.TelegramTimeout)

	stop := func() {
		cancel()
		done := make(chan struct{})
		go func() { running.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			logger.Warn("the Telegram bot did not stop in time")
		}
	}
	return telegramParts{bot: bot, intake: &telegram.Intake{Wait: cfg.TelegramWait}, wake: deliverer.Wake}, stop, nil
}

// startMail starts the worker that sends email, if there is a mail server for it. It returns the queue to put letters in
// (nil if email is off) and the function that sends what is left and stops the worker.
func startMail(ctx context.Context, cfg config.Config, logger *slog.Logger) (*mail.Outbox, func(), error) {
	if cfg.SMTPHost == "" {
		return nil, func() {}, nil
	}
	sender, err := newSMTP(cfg)
	if err != nil {
		return nil, nil, err
	}
	outbox := mail.NewOutbox(sender, logger, 200)
	// Not ended by the signal that stops the server: the letters of the last requests are still to be sent.
	mailCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		supervise.Run(mailCtx, logger, "email", supervise.Settings{}, outbox.Run)
	}()
	logger.Info("email is on", "host", cfg.SMTPHost, "port", cfg.SMTPPort, "open_registration", cfg.OpenRegistration)
	return outbox, func() {
		outbox.Close() // the HTTP server has stopped by now: nobody adds to the queue
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			logger.Warn("some emails were not sent before the server stopped")
		}
		cancel()
	}, nil
}

func newSMTP(cfg config.Config) (*mail.SMTP, error) {
	sender, err := mail.NewSMTP(mail.Settings{Host: cfg.SMTPHost, Port: cfg.SMTPPort, Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.MailFrom})
	if err != nil {
		return nil, fmt.Errorf("email: %w", err)
	}
	return sender, nil
}

// purgeExpired deletes expired sessions and pairings once an hour until ctx ends. Expired ones are already
// refused wherever they are used; this only keeps the tables from growing.
func purgeExpired(ctx context.Context, q dbgen.Querier, logger *slog.Logger) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			sessions, err := q.DeleteExpiredSessions(ctx, now)
			if err != nil && ctx.Err() == nil {
				logger.Warn("purge expired sessions", "error", err)
			}
			pairings, err := q.DeleteExpiredPairings(ctx, now)
			if err != nil && ctx.Err() == nil {
				logger.Warn("purge expired pairings", "error", err)
			}
			linkCodes, err := q.DeleteExpiredTelegramLinkCodes(ctx, now)
			if err != nil && ctx.Err() == nil {
				logger.Warn("purge expired Telegram link codes", "error", err)
			}
			emailCodes, err := q.DeleteExpiredEmailCodes(ctx, now)
			if err != nil && ctx.Err() == nil {
				logger.Warn("purge expired codes sent by email", "error", err)
			}
			if sessions > 0 || pairings > 0 || linkCodes > 0 || emailCodes > 0 {
				logger.Info("expired entries removed", "sessions", sessions, "pairings", pairings, "telegram_link_codes", linkCodes, "email_codes", emailCodes)
			}
		}
	}
}

func migrate(ctx context.Context, cfg config.Config, args []string, stdout io.Writer) error {
	if len(args) != 1 || (args[0] != "up" && args[0] != "status") {
		return errors.New("usage: pigeondrop migrate up|status")
	}

	pool, err := db.Connect(ctx, cfg.DatabaseURL, 2)
	if err != nil {
		return err
	}
	defer pool.Close()

	if args[0] == "up" {
		applied, err := db.MigrateUp(ctx, pool)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "applied %d migration(s)\n", applied)
		return nil
	}

	statuses, err := db.Status(ctx, pool)
	if err != nil {
		return err
	}
	for _, s := range statuses {
		fmt.Fprintf(stdout, "%05d  %-8s  %s\n", s.Source.Version, s.State, s.Source.Path)
	}
	return nil
}

// healthcheck asks the server on this machine whether it is healthy. Docker runs it
// as the container's HEALTHCHECK, because the final image has no shell, curl or wget.
func healthcheck(ctx context.Context, getenv func(string) string) error {
	port := getenv("PORT")
	if port == "" {
		port = "3000"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/healthz", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz answered %d", res.StatusCode)
	}
	return nil
}
