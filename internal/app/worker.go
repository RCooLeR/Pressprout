package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/jobs"
	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/semantic"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
)

type workerSearchConfig struct {
	search   *semantic.Search
	index    semantic.VectorIndex
	hostID   uuid.UUID
	interval time.Duration
}

func workerCommand(output io.Writer) *cli.Command {
	flags := append([]cli.Flag{
		installedSiteFlag(),
		publicationHostFlag(),
		mailAlertsConfigFlag(),
		mailSecretsDirFlag(),
		privateFilesDirFlag(),
		autoMigrateFlag(),
		workerSearchIndexFlag(),
		&cli.BoolFlag{Name: "once", Usage: "Process due publications, outbox and mail, then run one batch of durable jobs per queue and exit"},
		// Retained for existing deployments; direct delivery no longer needs an opt-in.
		&cli.BoolFlag{Name: "mail-local-fallback", Hidden: true, Sources: cli.EnvVars("PRESSPROUT_MAIL_LOCAL_FALLBACK")},
	}, smtpFlags()...)
	flags = append(flags, searchFlags()...)
	return &cli.Command{
		Name: "worker", Usage: "Run scheduled publications, outbox deliveries, automatic direct or configured mail, and semantic search indexing", Flags: flags,
		Action: func(ctx context.Context, c *cli.Command) error {
			searchInterval := c.Duration("search-index-interval")
			if searchInterval < 0 || (searchInterval > 0 && searchInterval < time.Minute) {
				return errors.New("search-index-interval must be zero or at least one minute")
			}
			siteID, err := optionalUUID(c, "site-id")
			if err != nil {
				return err
			}
			hostID, err := optionalUUID(c, "host-id")
			if err != nil {
				return err
			}
			if hostID != uuid.Nil && siteID == uuid.Nil {
				return errors.New("supply both --site-id and --host-id to select a publication host")
			}
			var transport mail.Delivery
			explicitMail := false
			for _, name := range []string{"smtp-routes-file", "smtp-addr", "smtp-mode", "smtp-username", "smtp-password-file", "smtp-allow-local-plaintext"} {
				explicitMail = explicitMail || c.IsSet(name)
			}
			if explicitMail {
				transport, err = smtpTransport(c)
				if err != nil {
					return err
				}
			}
			// Without a routes file or SMTP settings the worker delivers through
			// the site's routes document, or its automatic built-in sender.
			recoveryKey, err := accountRecoveryKey(c)
			if err != nil {
				return err
			}
			if err := applyPendingMigrations(ctx, c, commandRegistry(c)); err != nil {
				return err
			}
			store, err := openCommandStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			if err := store.CheckReady(ctx); err != nil {
				return err
			}
			if err := prepareWebhookSecrets(ctx, c, store); err != nil {
				return err
			}
			if siteID == uuid.Nil {
				site, err := installedIdentity(ctx, store, "--site-id")
				if err != nil {
					return err
				}
				siteID, hostID = site.SiteID, site.HostID
			}
			var searchCfg workerSearchConfig
			if searchInterval > 0 {
				epoch, err := store.RuntimeEpoch(ctx)
				if err != nil {
					return err
				}
				search, index, err := configuredSearch(c, store, epoch)
				if err != nil {
					return err
				}
				if index != nil {
					defer index.Close()
					if hostID == uuid.Nil {
						if installed, err := store.InstalledSite(ctx); err == nil && installed.SiteID == siteID {
							hostID = installed.HostID
						} else {
							return errors.New("supply both --site-id and --host-id to run semantic search indexing for an explicit site")
						}
					}
					searchCfg = workerSearchConfig{search: search, index: index, hostID: hostID, interval: searchInterval}
				}
			}
			alerts, err := configuredMailAlerts(c, siteID)
			if err != nil {
				return err
			}
			if transport == nil {
				transport = mail.NewSiteRoutes(store, siteID, c.String("mail-secrets-dir"), recoveryKey)
			}
			return runWorker(ctx, store, commandRegistry(c), siteID, c.Bool("once"), output, transport, alerts, searchCfg)
		},
	}
}

func runWorker(ctx context.Context, store *storage.Store, registry *extension.Registry, siteID uuid.UUID, once bool, output io.Writer, transport mail.Delivery, alerts *mail.FailureAlerts, searchCfg workerSearchConfig) error {
	const pollInterval = 2 * time.Second
	const workTimeout = 30 * time.Second
	var outMu sync.Mutex // Guards JSON line encoding to output across worker and search indexer goroutines.
	encoder := json.NewEncoder(output)
	emit := func(v any) error {
		outMu.Lock()
		defer outMu.Unlock()
		return encoder.Encode(v)
	}
	workerID, startedAt := uuid.New(), time.Now()
	// A worker on the site's routes reloads them when their version changes.
	siteRoutes, _ := transport.(*mail.SiteRoutes)
	const routesCheck = 10 * time.Second
	var nextRoutesCheck time.Time
	refreshRoutes := func() bool {
		if siteRoutes == nil || time.Now().Before(nextRoutesCheck) {
			return false
		}
		nextRoutesCheck = time.Now().Add(routesCheck)
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), workTimeout)
		defer cancel()
		changed, err := siteRoutes.Refresh(work)
		if err != nil {
			slog.WarnContext(ctx, "could not read the site's mail routes", "error", err)
		}
		return changed
	}
	refreshRoutes()
	// The desk shows this redacted description of the mail transport; a
	// failed report never delays publication or delivery.
	transportReport, err := json.Marshal(mail.Describe(transport, alerts != nil))
	if err != nil {
		return err
	}
	var nextReport time.Time
	if err := store.UseModuleRegistry(registry); err != nil {
		return err
	}
	if err := checkActiveModules(ctx, store, registry); err != nil {
		return err
	}
	// Start the concurrent durable job pool automatically with zero extra flags.
	var poolWG sync.WaitGroup
	var poolCancel context.CancelFunc
	pool := jobs.NewPool(store, siteID, "")
	if err := modules.RegisterPoolJobs(ctx, registry, store, siteID, pool); err != nil {
		return err
	}
	if !once {
		poolCtx, cancelPool := context.WithCancel(ctx)
		poolCancel = cancelPool
		defer func() { poolCancel(); poolWG.Wait() }()
		poolWG.Go(func() { pool.Run(poolCtx) })
	}
	var searchWake chan struct{}
	if !once && searchCfg.search != nil && searchCfg.index != nil && searchCfg.interval > 0 {
		searchWake = make(chan struct{}, 1)
		searchCtx, cancelSearch := context.WithCancel(ctx)
		var searchWG sync.WaitGroup
		defer searchWG.Wait()
		defer cancelSearch()
		indexer := newWorkerSearchIndexer(store, siteID, searchCfg.hostID, searchCfg.search, searchCfg.index, searchCfg.interval, searchWake, emit)
		searchWG.Go(func() { indexer.run(searchCtx) })
	}
	notifySearch := func() {
		if searchWake == nil {
			return
		}
		select {
		case searchWake <- struct{}{}:
		default:
		}
	}
	consumers := append([]jobs.Consumer{jobs.PublicationJournal(store)}, modules.JobConsumers(registry, store)...)
	var nextPrune time.Time
	for ctx.Err() == nil {
		if refreshRoutes() {
			if transportReport, err = json.Marshal(mail.Describe(transport, alerts != nil)); err != nil {
				return err
			}
			nextReport = time.Time{}
		}
		if !time.Now().Before(nextReport) {
			work, cancel := context.WithTimeout(context.WithoutCancel(ctx), workTimeout)
			if err := store.ReportMailWorker(work, siteID, workerID, startedAt, transportReport); err != nil {
				slog.WarnContext(ctx, "could not report the mail transport to the desk", "error", err)
			}
			cancel()
			nextReport = time.Now().Add(time.Minute)
		}
		// Stop claiming on shutdown and let the active job finish within its bound.
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), workTimeout)
		schedule, err := store.RunSchedule(work, siteID)
		cancel()
		progress := err == nil
		switch {
		case err == nil:
			notifySearch()
			if err = emit(schedule); err != nil {
				return err
			}
		case !errors.Is(err, storage.ErrNotFound):
			return fmt.Errorf("run scheduled publication: %w", err)
		}
		for _, consumer := range consumers {
			if ctx.Err() != nil {
				return nil
			}
			work, cancel := context.WithTimeout(context.WithoutCancel(ctx), workTimeout)
			delivery, err := jobs.RunOutbox(work, store, siteID, workerID, consumer)
			cancel()
			switch {
			case err == nil:
				progress = true
				if consumer.Name == storage.PublicationJournalConsumer {
					notifySearch()
				}
				if err = emit(delivery); err != nil {
					return err
				}
			case !errors.Is(err, storage.ErrNotFound):
				return fmt.Errorf("run outbox delivery: %w", err)
			}
		}
		if transport != nil && ctx.Err() == nil {
			status, err := runMailAttempt(context.WithoutCancel(ctx), store, transport, siteID, uuid.Nil)
			switch {
			case err == nil:
				progress = true
				if err = emit(status); err != nil {
					return err
				}
			case !errors.Is(err, storage.ErrNotFound):
				return fmt.Errorf("run SMTP delivery: %w", err)
			}
		}
		if ctx.Err() == nil {
			work, cancel := context.WithTimeout(context.WithoutCancel(ctx), workTimeout)
			eventErr := store.CorrelateNextPostmarkEvent(work, siteID)
			cancel()
			if eventErr == nil {
				progress = true
			} else if !errors.Is(eventErr, storage.ErrNotFound) {
				return fmt.Errorf("process Postmark event: %w", eventErr)
			}
		}
		if alerts != nil && ctx.Err() == nil {
			work, cancel := context.WithTimeout(context.WithoutCancel(ctx), workTimeout)
			status, err := alerts.RunNext(work, store)
			cancel()
			switch {
			case err == nil:
				progress = true
				if err = emit(status); err != nil {
					return err
				}
			case !errors.Is(err, storage.ErrNotFound):
				return fmt.Errorf("run mail failure notification: %w", err)
			}
		}
		// Expire site data even when the feature that collected it is turned off.
		// Yield between batches so publication and mail get a turn during catch-up.
		if ctx.Err() == nil && !time.Now().Before(nextPrune) {
			work, cancel := context.WithTimeout(ctx, workTimeout)
			const grantBatch = 128
			more, reportErr := store.PruneNotFound(work, siteID)
			expired, grantErr := store.CleanupEditorialMCP(work, siteID, grantBatch)
			expiredRemote, remoteErr := store.CleanupRemoteMCP(work, siteID, grantBatch)
			expiredAgents, agentErr := store.CleanupAgentConnections(work, siteID, grantBatch)
			_, requestErr := store.ExpireAgentRequests(work, siteID)
			moreLimits, limitErr := store.PruneSignInLimits(work, siteID)
			moreStatistics, statisticsErr := store.PruneAnalytics(work, siteID)
			// Retained mail data, remembered browsers, security events and
			// expired temporary IP blocks.
			moreMail, mailErr := store.PruneMail(work, siteID)
			morePostmark, postmarkErr := store.PrunePostmarkEvents(work, siteID)
			moreDevices, deviceErr := store.PruneSignInDevices(work, siteID)
			moreConsent, consentErr := store.PruneConsent(work, siteID)
			moreSecurity, securityErr := store.PruneSecurityEvents(work, siteID)
			moreKeys, keyErr := store.PrunePersonalKeyHistory(work, siteID)
			moreRevisions, _, revisionErr := store.PruneSiteRevisions(work, siteID, false)
			cancel()
			pruneErr := errors.Join(reportErr, grantErr, remoteErr, agentErr, requestErr, limitErr, statisticsErr, mailErr, postmarkErr, deviceErr, securityErr, keyErr, consentErr, revisionErr)
			switch {
			case ctx.Err() != nil:
				return nil
			case pruneErr != nil:
				if once {
					return fmt.Errorf("expire site data: %w", pruneErr)
				}
				slog.WarnContext(ctx, "could not expire site data", "error", pruneErr)
				nextPrune = time.Now().Add(time.Minute)
			case more || expired == grantBatch || expiredRemote >= grantBatch/2 || expiredAgents == grantBatch || moreLimits || moreStatistics || moreMail || morePostmark || moreDevices || moreSecurity || moreKeys || moreConsent || moreRevisions:
				progress = true
			default:
				nextPrune = time.Now().Add(10 * time.Minute)
			}
		}
		if progress {
			continue
		}
		if once {
			if err := pool.RunOnce(ctx); err != nil {
				return fmt.Errorf("process durable jobs: %w", err)
			}
			return nil
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
	return nil
}

func scheduleCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "schedule", Usage: "Register, inspect or cancel a scheduled publication"}
	for _, sub := range []struct {
		name, usage string
	}{
		{"create", "Register or replace a scheduled publication"},
		{"status", "Show a scheduled publication and its recorded outcome"},
		{"cancel", "Cancel a pending publication"},
	} {
		flags := []cli.Flag{
			&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")},
			&cli.StringFlag{Name: "content-id", Usage: "Content UUID", Required: true},
		}
		if sub.name != "status" {
			flags = append(flags,
				&cli.StringFlag{Name: "actor-id", Usage: "UUID of a site user with publication authority", Required: true},
				&cli.Int64Flag{Name: "generation", Usage: "Current schedule generation, zero for the first schedule", Required: true})
		}
		if sub.name == "create" {
			flags = append(flags,
				&cli.StringFlag{Name: "host-id", Usage: "Host UUID", Required: true},
				&cli.Int64Flag{Name: "expected-version", Usage: "Current content version", Required: true},
				&cli.StringFlag{Name: "action", Usage: "publish, replace or withdraw", Value: "publish"},
				&cli.Int64Flag{Name: "revision", Usage: "Exact revision to publish or replace with"},
				&cli.StringFlag{Name: "path", Usage: "Canonical path including locale for a publication"},
				&cli.StringFlag{Name: "visibility", Usage: "public or private", Value: "public"},
				&cli.StringFlag{Name: "due-at", Usage: "Due instant in RFC3339 with a UTC offset", Required: true},
				&cli.StringFlag{Name: "end-at", Usage: "Withdraw the edition launched by this schedule at an RFC3339 instant"},
				&cli.Int64Flag{Name: "expected-public-revision", Usage: "Current public revision for a replacement or withdrawal"},
				&cli.Int64Flag{Name: "expected-publication-generation", Usage: "Current publication generation for a replacement or withdrawal"},
				&cli.StringFlag{Name: "timezone", Usage: "Display timezone (IANA name)", Value: "UTC"})
		}
		command.Commands = append(command.Commands, &cli.Command{Name: sub.name, Usage: sub.usage, Flags: flags,
			Action: func(ctx context.Context, c *cli.Command) error {
				return runScheduleCommand(ctx, c, output)
			}})
	}
	return command
}

func runScheduleCommand(ctx context.Context, c *cli.Command, output io.Writer) error {
	siteID, err := scheduleUUID(c, "site-id")
	if err != nil {
		return err
	}
	contentID, err := scheduleUUID(c, "content-id")
	if err != nil {
		return err
	}
	store, err := scheduleStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()

	var schedule storage.PublicationSchedule
	if c.Name == "status" {
		schedule, err = store.PublicationSchedule(ctx, siteID, contentID)
	} else {
		schedule, err = updateScheduleCommand(ctx, c, store, siteID, contentID)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(schedule)
}

func updateScheduleCommand(ctx context.Context, c *cli.Command, store *storage.Store, siteID, contentID uuid.UUID) (storage.PublicationSchedule, error) {
	actorID, err := scheduleUUID(c, "actor-id")
	if err != nil {
		return storage.PublicationSchedule{}, err
	}
	generation := c.Int64("generation")
	if c.Name == "cancel" {
		return store.CancelSchedule(ctx, siteID, contentID, actorID, generation)
	}
	hostID, err := scheduleUUID(c, "host-id")
	if err != nil {
		return storage.PublicationSchedule{}, err
	}
	due, err := time.Parse(time.RFC3339Nano, c.String("due-at"))
	if err != nil {
		return storage.PublicationSchedule{}, errors.New("due-at must be a valid RFC3339 instant")
	}
	var endAt *time.Time
	if raw := c.String("end-at"); raw != "" {
		end, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return storage.PublicationSchedule{}, errors.New("end-at must be a valid RFC3339 instant")
		}
		endAt = &end
	}
	action, visibility := c.String("action"), c.String("visibility")
	if action == "withdraw" && !c.IsSet("visibility") {
		visibility = ""
	}
	return store.SchedulePublication(ctx, storage.ScheduleInput{
		PublishInput: storage.PublishInput{
			PublicationChange: storage.PublicationChange{SiteID: siteID, ContentID: contentID,
				ActorID: actorID, ExpectedVersion: c.Int64("expected-version")},
			HostID: hostID, Revision: c.Int64("revision"), Path: c.String("path"), Visibility: visibility,
		}, DueAt: due, EndAt: endAt, Timezone: c.String("timezone"), Action: action, ExpectedGeneration: generation,
		ExpectedPublicRevision: c.Int64("expected-public-revision"), ExpectedPublicationGeneration: c.Int64("expected-publication-generation"),
	})
}

func scheduleUUID(c *cli.Command, flag string) (uuid.UUID, error) {
	id, err := uuid.Parse(c.String(flag))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, fmt.Errorf("%s must be a nonzero UUID", flag)
	}
	return id, nil
}

func scheduleStore(ctx context.Context, c *cli.Command) (*storage.Store, error) {
	engine, dsn, err := databaseConfig(c)
	if err != nil {
		return nil, err
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		return nil, err
	}
	if err = store.CheckSchema(ctx); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err = useMailSearchKey(c, store); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err = usePostmarkEventKey(c, store); err != nil {
		_ = store.Close()
		return nil, err
	}
	return store, nil
}
