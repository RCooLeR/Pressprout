package app

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/editorialmcp"
)

// The external client starts this subprocess. Only the MCP protocol uses stdout.
// The token comes from a file so it stays out of the client's command arguments.
func mcpCommand() *cli.Command {
	return &cli.Command{Name: "mcp", Usage: "Connect an MCP client to a shared article over standard input and output",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "admin-origin", Usage: "Pressprout admin origin", Required: true, Sources: cli.EnvVars("PRESSPROUT_ADMIN_ORIGIN")},
			&cli.StringFlag{Name: "token-file", Usage: "File containing the editor's article connection token", Required: true, Sources: cli.EnvVars("PRESSPROUT_MCP_TOKEN_FILE")},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			raw, err := readBoundedTextFile(c.String("token-file"), 256)
			if err != nil {
				return errors.New("could not read the article connection token file")
			}
			server, err := editorialmcp.NewServer(c.String("admin-origin"), strings.TrimRight(raw, "\r\n"), compiledVersion().Version)
			if err != nil {
				return err
			}
			return server.Run(ctx, &mcp.StdioTransport{MaxLineLength: 128 << 10})
		},
	}
}
