package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/url"
	"os"

	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/urfave/cli/v3"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type remoteMCPFile struct {
	SharedArticleOperations bool   `json:"shared_article_operations"`
	SharedArticleHistory    bool   `json:"shared_article_history"`
	Issuer                  string `json:"issuer"`
	Resource                string `json:"resource"`
	Clients                 []struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		RedirectURIs []string `json:"redirect_uris"`
		Native       bool     `json:"native"`
	} `json:"clients"`
}

// loadRemoteMCPFile reads the operator's remote MCP file. Agent connections
// are always offered: the capability scopes, refresh tokens and client ID
// metadata documents; the site switch in the desk decides whether anyone may
// connect. resolve finds metadata-document clients at serve time and may be
// nil for the configure command, since it is not part of the fingerprint.
func loadRemoteMCPFile(path string, loopback bool, resolve func(context.Context, string) (oauthserver.Client, error)) (*oauthserver.Server, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot read remote MCP configuration")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(data) > 64<<10 {
		return nil, errors.New("invalid remote MCP configuration")
	}
	var file remoteMCPFile
	if jsonv2.Unmarshal(data, &file, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, errors.New("invalid remote MCP configuration")
	}
	if file.SharedArticleHistory && !file.SharedArticleOperations {
		return nil, errors.New("shared_article_history requires shared_article_operations")
	}
	cfg := oauthserver.Config{Issuer: file.Issuer, Resource: file.Resource, Scopes: []string{"article:text", "article:seo", "article:media"}, AllowLoopbackHTTP: loopback,
		RefreshTokens: true, ClientIDMetadataDocuments: true, ResolveClient: resolve}
	if resolve == nil {
		cfg.ResolveClient = func(context.Context, string) (oauthserver.Client, error) {
			return oauthserver.Client{}, oauthserver.ErrInvalid
		}
	}
	if file.SharedArticleOperations {
		cfg.Scopes = append(cfg.Scopes, "article:full-read", "article:save")
	}
	if file.SharedArticleHistory {
		cfg.Scopes = append(cfg.Scopes, "article:history")
	}
	cfg.Scopes = append(cfg.Scopes, storage.AgentScopeNames()...)
	for _, c := range file.Clients {
		cfg.Clients = append(cfg.Clients, oauthserver.Client{ID: c.ID, Name: c.Name, RedirectURIs: c.RedirectURIs, Native: c.Native})
	}
	server, err := oauthserver.New(cfg)
	if err != nil {
		return nil, errors.New("invalid remote MCP configuration")
	}
	return server, nil
}

// defaultRemoteMCPProtocol builds a zero-config OAuth server derived directly
// from the deployment's configured admin origin, enabling agent connections
// (Client ID Metadata Documents + PKCE S256 + refresh token rotation) as soon
// as the Agents module is enabled without needing a separate JSON file.
func defaultRemoteMCPProtocol(adminOrigin *url.URL, resolve func(context.Context, string) (oauthserver.Client, error)) (*oauthserver.Server, error) {
	if adminOrigin == nil || adminOrigin.Host == "" {
		return nil, errors.New("default remote MCP requires admin-origin")
	}
	base := adminOrigin.String()
	cfg := oauthserver.Config{
		Issuer:                    base + "/oauth",
		Resource:                  base + "/mcp",
		Scopes:                    storage.AgentScopeNames(),
		AllowLoopbackHTTP:         adminOrigin.Scheme == "http",
		RefreshTokens:             true,
		ClientIDMetadataDocuments: true,
		ResolveClient:             resolve,
	}
	if cfg.ResolveClient == nil {
		cfg.ResolveClient = func(context.Context, string) (oauthserver.Client, error) {
			return oauthserver.Client{}, oauthserver.ErrInvalid
		}
	}
	return oauthserver.New(cfg)
}
func remoteMCPCommand(output io.Writer) *cli.Command {
	site := func() cli.Flag {
		return &cli.StringFlag{Name: "site-id", Required: true, Sources: cli.EnvVars("PRESSPROUT_SITE_ID")}
	}
	generation := func() cli.Flag { return &cli.Int64Flag{Name: "expected-generation", Required: true} }
	return &cli.Command{Name: "remote-mcp", Usage: "Manage delegated remote MCP activation", Commands: []*cli.Command{
		{Name: "status", Flags: []cli.Flag{site()}, Action: func(ctx context.Context, c *cli.Command) error {
			id, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			store, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			state, err := store.ReadRemoteMCPConfig(ctx, id)
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(map[string]any{"generation": state.Generation, "enabled": state.Enabled})
		}},
		{Name: "configure", Flags: []cli.Flag{site(), generation(), &cli.StringFlag{Name: "config-file", Required: true}, &cli.BoolFlag{Name: "allow-loopback-http"}}, Action: func(ctx context.Context, c *cli.Command) error {
			id, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			server, err := loadRemoteMCPFile(c.String("config-file"), c.Bool("allow-loopback-http"), nil)
			if err != nil {
				return err
			}
			store, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			state, err := store.ConfigureRemoteMCP(ctx, id, c.Int64("expected-generation"), true, server.Fingerprint())
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(map[string]any{"generation": state.Generation, "enabled": state.Enabled})
		}},
		{Name: "disable", Flags: []cli.Flag{site(), generation()}, Action: func(ctx context.Context, c *cli.Command) error {
			id, err := scheduleUUID(c, "site-id")
			if err != nil {
				return err
			}
			store, err := scheduleStore(ctx, c)
			if err != nil {
				return err
			}
			defer store.Close()
			state, err := store.ConfigureRemoteMCP(ctx, id, c.Int64("expected-generation"), false, [32]byte{})
			if err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(map[string]any{"generation": state.Generation, "enabled": state.Enabled})
		}},
	}}
}
