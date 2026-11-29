package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"pressprout/internal/access"
	"pressprout/internal/storage"
)

func usersCommand(output io.Writer) *cli.Command {
	command := &cli.Command{Name: "user", Usage: "Manage local site accounts", Commands: []*cli.Command{fieldGroupsCommand(output, userProfileFields)}}
	for _, subcommand := range []struct {
		name, usage string
		password    bool
		grant       bool
	}{
		{"bootstrap", "Create the first administrator", true, false},
		{"create", "Create a site account", true, true},
		{"grant", "Replace an account's role and editorial scope", false, true},
		{"recover", "Replace an account's password and revoke its sessions", true, false},
		{"recovery-email", "Enroll an operator-verified mailbox or clear recovery for a site account", false, false},
		{"lookup", "Look up a current account ID by login", false, false},
		{"authenticator-reset", "Remove a lost authenticator from a verified account and revoke its sessions", false, false},
	} {
		flags := []cli.Flag{
			&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true},
			&cli.StringFlag{Name: "username", Usage: "Local account name", Required: true},
		}
		if subcommand.password {
			flags = append(flags, &cli.StringFlag{Name: "password-file", Usage: "File containing the account password", Required: true})
		}
		if subcommand.name == "recovery-email" {
			flags = append(flags,
				&cli.StringFlag{Name: "email-file", Usage: "One verified recipient address on a single line"},
				&cli.BoolFlag{Name: "clear", Usage: "Remove this mailbox and invalidate its reset link"})
		}
		if subcommand.grant {
			flags = append(flags,
				&cli.StringFlag{Name: "role", Usage: "Built-in role or a defined custom:<name> role", Required: true},
				&cli.StringFlag{Name: "locale", Usage: "Optional locale scope, required for translators"},
				&cli.StringFlag{Name: "content-id", Usage: "Optional scope restricting the grant to one content UUID"},
			)
		}
		command.Commands = append(command.Commands, &cli.Command{Name: subcommand.name, Usage: subcommand.usage, Flags: flags,
			Action: func(ctx context.Context, c *cli.Command) error {
				return runUserCommand(ctx, c, output, subcommand.password, subcommand.grant)
			}})
	}
	command.Commands = append(command.Commands, &cli.Command{
		Name: "erase", Usage: "Erase a site account's login and access while retaining its historical ID",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "site-id", Usage: "Site UUID", Required: true},
			&cli.StringFlag{Name: "user-id", Usage: "Immutable account UUID", Required: true},
			&cli.BoolFlag{Name: "confirm-erasure", Usage: "Confirm permanent erasure of this account's login and grants"},
		},
		Action: func(ctx context.Context, c *cli.Command) error { return runUserCommand(ctx, c, output, false, false) },
	})
	return command
}

func runUserCommand(ctx context.Context, c *cli.Command, output io.Writer, withPassword, withGrant bool) error {
	siteID, err := uuid.Parse(c.String("site-id"))
	if err != nil || siteID == uuid.Nil {
		return errors.New("site-id must be a nonzero UUID")
	}
	var subject uuid.UUID
	if c.Name == "erase" {
		if !c.Bool("confirm-erasure") {
			return errors.New("account erasure requires --confirm-erasure")
		}
		subject, err = uuid.Parse(c.String("user-id"))
		if err != nil || subject == uuid.Nil {
			return errors.New("user-id must be a nonzero UUID")
		}
	}
	var objectID uuid.UUID
	if withGrant && c.String("content-id") != "" {
		objectID, err = uuid.Parse(c.String("content-id"))
		if err != nil || objectID == uuid.Nil {
			return errors.New("content-id must be a nonzero UUID")
		}
	}
	var password string
	if withPassword {
		password, err = readAccountPassword(c.String("password-file"))
		if err != nil {
			return err
		}
	}
	var recoveryEmail string
	if c.Name == "recovery-email" {
		if !access.ValidUsername(c.String("username")) || c.Bool("clear") == (c.String("email-file") != "") {
			return errors.New("provide a valid username and exactly one of --email-file or --clear")
		}
		if !c.Bool("clear") {
			recoveryEmail, err = readRecoveryAddress(c.String("email-file"))
			if err != nil {
				return err
			}
		}
	}
	engine, dsn, err := databaseConfig(c)
	if err != nil {
		return err
	}
	store, err := storage.Open(ctx, engine, dsn)
	if err != nil {
		return err
	}
	defer store.Close()
	if err = useMailSearchKey(c, store); err != nil {
		return err
	}
	if err = store.CheckSchema(ctx); err != nil {
		return err
	}
	identity := access.New(store)
	username := c.String("username")
	switch c.Name {
	case "bootstrap":
		_, err = identity.CreateUser(ctx, siteID, username, password, access.Admin, "", uuid.Nil, true)
	case "create":
		_, err = identity.CreateUser(ctx, siteID, username, password, access.Role(c.String("role")), c.String("locale"), objectID, false)
	case "grant":
		err = identity.ChangeGrant(ctx, siteID, username, access.Role(c.String("role")), c.String("locale"), objectID)
	case "recover":
		err = identity.RecoverUser(ctx, siteID, username, password)
	case "recovery-email":
		err = store.SetRecoveryEmail(ctx, siteID, strings.ToLower(username), recoveryEmail)
	case "authenticator-reset":
		account, err := store.SiteUserCredential(ctx, siteID, strings.ToLower(username))
		if err != nil {
			return err
		}
		return store.DisableUserTOTP(ctx, siteID, account.UserID, account.Version)
	case "lookup":
		normalized := strings.ToLower(username)
		id, err := store.SiteAccountID(ctx, siteID, normalized)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(map[string]string{"site_id": siteID.String(), "user_id": id.String(), "username": normalized})
	case "erase":
		receipt, err := store.EraseSiteAccount(ctx, siteID, subject)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(receipt)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, "Site account updated.")
	return err
}

// Read a bare mailbox from an operator-controlled file so personal addresses
// need not appear in command histories, process listings or command output.
func readRecoveryAddress(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", errors.New("open recovery email file")
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 257)) // 254 bytes plus CRLF and one overflow byte.
	if err != nil {
		return "", errors.New("read recovery email file")
	}
	email := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if !storage.ValidMailAddress(email) {
		return "", errors.New("recovery email file must contain one bare SMTP address")
	}
	return email, nil
}

func readAccountPassword(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", errors.New("open account password file")
	}
	defer file.Close()
	contents, err := io.ReadAll(io.LimitReader(file, 1027))
	if err != nil {
		return "", errors.New("read account password file")
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(contents), "\n"), "\r")
	if len(password) > 1024 || strings.ContainsAny(password, "\r\n") {
		return "", errors.New("account password file must contain one password of at most 1024 bytes")
	}
	return password, nil
}
