// Package app wires the public HTTP server and operator commands to storage.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/RCooLeR/Pressprout/admin"
	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/modules"
	"github.com/RCooLeR/Pressprout/internal/storage"
	"github.com/RCooLeR/Pressprout/pkg/extension"
	"github.com/RCooLeR/Pressprout/pkg/host/metadata"
	"github.com/RCooLeR/Pressprout/pkg/host/pages"
	"github.com/urfave/cli/v3"
)

const registryKey = "pressprout.modules"
const metadataKey = "pressprout.metadata"
const pagesKey = "pressprout.pages"

// commandPages are the site's own pages. Checks of the site render them too.
func commandPages(c *cli.Command) pages.Hooks {
	hooks, _ := c.Root().Metadata[pagesKey].(pages.Hooks)
	return hooks
}

// Every subcommand belongs to the root created by Run. Its registry is built
// once, before a command can open the database or start a worker.
func commandRegistry(c *cli.Command) *extension.Registry {
	return c.Root().Metadata[registryKey].(*extension.Registry)
}

func Run(ctx context.Context, args []string, output io.Writer, register ...func(*extension.Builder) error) error {
	return RunWithOptions(ctx, args, output, nil, metadata.Hooks{}, register...)
}

// RunWithOptions binds the custom host's modules, desk and metadata to this
// command tree only.
func RunWithOptions(ctx context.Context, args []string, output io.Writer, bundle *admin.Bundle, hooks metadata.Hooks, register ...func(*extension.Builder) error) error {
	return RunWithHooks(ctx, args, output, bundle, hooks, pages.Hooks{}, register...)
}

// RunWithHooks also binds the custom host's own pages and addresses.
func RunWithHooks(ctx context.Context, args []string, output io.Writer, bundle *admin.Bundle, hooks metadata.Hooks, printed pages.Hooks, register ...func(*extension.Builder) error) error {
	registry, err := modules.Compile(register...)
	if err != nil {
		return fmt.Errorf("validate compiled modules: %w", err)
	}
	if err := bundle.CheckRegistry(registry); err != nil {
		return err
	}
	root := rootCommand(output, registry, bundle)
	root.Metadata[metadataKey], root.Metadata[pagesKey] = hooks, printed
	return root.Run(ctx, args)
}

// rootCommand builds the whole command tree without opening anything.
func rootCommand(output io.Writer, registry *extension.Registry, bundle *admin.Bundle) *cli.Command {
	return &cli.Command{
		Name: "pressprout", Usage: "Publish content and serve a Pressprout site", Writer: output,
		Metadata: map[string]any{registryKey: registry, adminBundleKey: bundle},
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "engine", Usage: "postgres, mysql or mariadb", Sources: cli.EnvVars("PRESSPROUT_DB_ENGINE")},
			&cli.StringFlag{Name: "dsn-file", Usage: "File containing the database driver's connection string", Sources: cli.EnvVars("PRESSPROUT_DB_DSN_FILE")},
			&cli.IntFlag{Name: "db-max-open-conns", Value: storage.DefaultDBMaxOpenConns, Usage: "Maximum open database connections in the pool", Sources: cli.EnvVars("PRESSPROUT_DB_MAX_OPEN_CONNS")},
			&cli.IntFlag{Name: "db-max-idle-conns", Value: storage.DefaultDBMaxIdleConns, Usage: "Maximum idle database connections in the pool", Sources: cli.EnvVars("PRESSPROUT_DB_MAX_IDLE_CONNS")},
			mailSearchKeyFlag(),
			postmarkEventKeyFlag(),
			breachedPasswordsFlag(),
			&cli.StringFlag{Name: "webhook-secret-key-file", Usage: "Private 64-hex encryption key for outbound webhook signing secrets", Sources: cli.EnvVars("PRESSPROUT_WEBHOOK_SECRET_KEY_FILE")},
		},
		Before: func(ctx context.Context, c *cli.Command) (context.Context, error) {
			if err := configureBreachedPasswords(c.String("breached-passwords-file")); err != nil {
				return ctx, err
			}
			return ctx, nil
		},
		Commands: []*cli.Command{
			versionCommand(output),
			upgradeCommand(output),
			documentationCommand(output),
			serveCommand(output),
			siteCommand(output),
			forModule(builtinmodules.SSO, federationCommand(output)),
			forModule(builtinmodules.SemanticSearch, searchCommand(output)),
			mcpCommand(),
			forModule(builtinmodules.Agents, remoteMCPCommand(output)),
			healthcheckCommand(output),
			contentCommand(output),
			optionsCommand(output),
			seoCommand(output),
			forModule(builtinmodules.Import, importCommand(output)),
			exportCommand(output),
			usersCommand(output),
			roleCommand(output),
			securityCommand(output),
			themeCommand(output),
			moduleCommand(output),
			workerCommand(output),
			scheduleCommand(output),
			outboxCommand(output),
			mailCommand(output),
			postmarkEventCommand(output),
			forModule(builtinmodules.Downloads, downloadCommand(output)),
			mediaCommand(output),
			verifyCommand(output),
			verifyURLsCommand(output),
			forModule(builtinmodules.Quality, qualityCommand(output)),
			backupCommand(output),
			restoreCommand(output),
			forModule(builtinmodules.Forms, formCommand(output)),
			forModule(builtinmodules.Discussion, discussionCommand(output)),
			navigationCommand(output),
			taxonomyCommand(output),
			{Name: "migrate", Usage: "Apply core and compiled module migrations and optionally provision a content type", Flags: []cli.Flag{
				&cli.StringFlag{Name: "type-file", Usage: "JSON content type definition"},
				&cli.DurationFlag{Name: "statement-timeout", Usage: "Maximum duration of each core SQL migration", Value: storage.DefaultMigrationStatementTimeout},
			}, Action: func(ctx context.Context, c *cli.Command) error {
				if c.NArg() != 0 {
					return errors.New("migrate accepts named flags only. Use pressprout upgrade plan to preview changes")
				}
				statementTimeout := c.Duration("statement-timeout")
				if statementTimeout <= 0 {
					return errors.New("--statement-timeout must be positive")
				}
				engine, dsn, err := databaseConfig(c)
				if err != nil {
					return err
				}
				var definition storage.TypeDefinition
				path := c.String("type-file")
				if path != "" {
					definition, err = readTypeDefinition(path)
					if err != nil {
						return err
					}
				}
				s, err := storage.Open(ctx, engine, dsn)
				if err != nil {
					return err
				}
				defer s.Close()
				if err = s.CheckUpgradeModules(ctx, registry); err != nil {
					return err
				}
				plan, _ := s.InspectCoreUpgrade(ctx)
				if err = storage.MigrateWithStatementTimeout(ctx, engine, dsn, statementTimeout); err != nil {
					return err
				}
				if err = s.MigrateModuleRegistry(ctx, registry); err != nil {
					return err
				}
				if path != "" {
					if err = s.ProvisionType(ctx, definition); err != nil {
						return err
					}
				}
				for _, notice := range plan.Notices {
					if _, err = fmt.Fprintf(output, "Upgrade notice (migration %d): %s %s\n", notice.Version, notice.Summary, notice.Action); err != nil {
						return err
					}
				}
				_, err = fmt.Fprintln(output, "Storage schema is current.")
				return err
			}},
			schemaCommand(output),
			{Name: "demo", Usage: "Create the bilingual resource fixture and render one published page", Flags: []cli.Flag{
				&cli.StringFlag{Name: "locale", Value: "en", Usage: "en or uk"},
			}, Action: func(ctx context.Context, c *cli.Command) error {
				engine, dsn, err := databaseConfig(c)
				if err != nil {
					return err
				}
				s, err := storage.Open(ctx, engine, dsn)
				if err != nil {
					return err
				}
				defer s.Close()
				return runDemo(ctx, s, c.String("locale"), output)
			}},
			{Name: "check", Usage: "Check database connectivity, engine version and schema readiness", Action: func(ctx context.Context, c *cli.Command) error {
				if c.NArg() != 0 {
					return errors.New("check accepts named flags only")
				}
				engine, dsn, err := databaseConfig(c)
				if err != nil {
					return err
				}
				s, err := storage.Open(ctx, engine, dsn)
				if err != nil {
					return err
				}
				defer s.Close()
				if err = s.CheckReady(ctx); err != nil {
					return err
				}
				if err = checkActiveModules(ctx, s, registry); err != nil {
					return err
				}
				version, err := s.ServerVersion(ctx)
				if err != nil {
					return err
				}
				_, err = fmt.Fprintf(output, "%s %s: storage schema ready\n", engine, version)
				return err
			}},
		},
	}
}

func databaseConfig(c *cli.Command) (storage.Engine, string, error) {
	path := c.String("dsn-file")
	if path == "" {
		return "", "", errors.New("set PRESSPROUT_DB_DSN_FILE or --dsn-file")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("read database credential file: %w", err)
	}
	// Remove the file's final line ending without changing a password's spaces.
	dsn := strings.TrimRight(string(b), "\r\n")
	return storage.Engine(c.String("engine")), dsn, nil
}

func breachedPasswordsFlag() *cli.StringFlag {
	return &cli.StringFlag{
		Name:    "breached-passwords-file",
		Usage:   "Optional offline SHA-1 hash list (HIBP format) of breached passwords to reject for account passwords",
		Sources: cli.EnvVars("PRESSPROUT_BREACHED_PASSWORDS_FILE"),
	}
}

func configureBreachedPasswords(path string) error {
	if path == "" {
		return nil
	}
	list, err := access.LoadBreachedPasswords(path)
	if err != nil {
		return fmt.Errorf("breached-passwords-file: %w", err)
	}
	access.SetBreachedPasswords(list)
	return nil
}
