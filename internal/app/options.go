package app

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/storage"
)

type fieldGroupScope uint8

const (
	siteOptionFields fieldGroupScope = iota
	taxonomyTermFields
	userProfileFields
)

func optionsCommand(output io.Writer) *cli.Command {
	return fieldGroupsCommand(output, siteOptionFields)
}

// The three owners share the same field definition and versioning contract.
// Only site options and taxonomy terms have independently localized values.
func fieldGroupsCommand(output io.Writer, scope fieldGroupScope) *cli.Command {
	key := func() cli.Flag { return &cli.StringFlag{Name: "key", Required: true, Usage: "Stable field group key"} }
	action := func(ctx context.Context, c *cli.Command) error { return runFieldGroupCommand(ctx, c, output, scope) }
	define := &cli.Command{Name: "define", Usage: "Create or revise a versioned field definition", Action: action,
		Flags: []cli.Flag{installedSiteFlag(), key(),
			&cli.Int64Flag{Name: "expected-version", Required: true, Usage: "Current definition version, zero to create"},
			&cli.StringFlag{Name: "file", Required: true, Usage: "JSON file with the title and fields array"}}}
	list := &cli.Command{Name: "list", Usage: "List definitions in key order", Action: action,
		Flags: []cli.Flag{installedSiteFlag(), &cli.StringFlag{Name: "after", Usage: "Exclusive group key cursor"},
			&cli.IntFlag{Name: "limit", Value: 20, Usage: "Maximum results, from 1 to 100"}}}
	show := &cli.Command{Name: "show", Usage: "Print the definition and its current field values", Action: action,
		Flags: []cli.Flag{installedSiteFlag(), key()}}
	commands := []*cli.Command{define, list, show}
	if scope == userProfileFields {
		show.Flags = append(show.Flags, &cli.StringFlag{Name: "user-id", Required: true, Usage: "Site account UUID"})
		return &cli.Command{Name: "fields", Usage: "Define and inspect private site account fields", Commands: commands}
	}
	show.Flags = append(show.Flags, &cli.StringFlag{Name: "locale", Required: true, Usage: "Edition locale"})
	if scope == taxonomyTermFields {
		for _, sub := range commands {
			sub.Flags = append(sub.Flags, &cli.StringFlag{Name: "kind", Required: true, Usage: "category or tag"})
		}
		show.Flags = append(show.Flags, &cli.StringFlag{Name: "term-id", Required: true, Usage: "Logical term UUID"})
		return &cli.Command{Name: "fields", Usage: "Define and inspect localized private taxonomy fields", Commands: commands}
	}
	return &cli.Command{Name: "options", Usage: "Define and inspect native site option pages", Commands: commands}
}

func runFieldGroupCommand(ctx context.Context, c *cli.Command, output io.Writer, scope fieldGroupScope) error {
	if c.NArg() != 0 {
		return errors.New("supply field group inputs through named flags")
	}
	site, err := optionalUUID(c, "site-id")
	if err != nil {
		return err
	}
	var kind, locale string
	var object uuid.UUID
	if scope == taxonomyTermFields {
		kind = c.String("kind")
		if kind != "category" && kind != "tag" {
			return errors.New("kind must be category or tag")
		}
	}
	var definition optionPageInput
	key, after, limit := c.String("key"), c.String("after"), c.Int("limit")
	expected := c.Int64("expected-version")
	if c.Name != "list" && !storage.ValidOptionPageKey(key) {
		return errors.New("key must be a lowercase field group key of up to 64 characters")
	}
	switch c.Name {
	case "define":
		if expected < 0 {
			return errors.New("expected-version must be nonnegative")
		}
		input, err := readBoundedTextFile(c.String("file"), storage.MaxFieldGroupTransferBytes)
		if err != nil {
			return fmt.Errorf("read field group definition: %w", err)
		}
		definition, err = decodeOptionPageInput([]byte(input))
		if err != nil {
			return err
		}
	case "list":
		if limit < 1 || limit > 100 {
			return errors.New("limit must be between 1 and 100")
		}
		if c.IsSet("after") && !storage.ValidOptionPageKey(after) {
			return errors.New("after must be a valid field group key")
		}
	case "show":
		if scope != userProfileFields {
			locale, err = storage.CanonicalLocale(c.String("locale"))
			if err != nil {
				return errors.New("locale must be a valid BCP 47 language tag")
			}
		}
		switch scope {
		case taxonomyTermFields:
			object, err = scheduleUUID(c, "term-id")
		case userProfileFields:
			object, err = scheduleUUID(c, "user-id")
		}
		if err != nil {
			return err
		}
	}
	store, err := openCommandStore(ctx, c)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.CheckReady(ctx); err != nil {
		return err
	}
	if site == uuid.Nil {
		installed, err := installedIdentity(ctx, store, "--site-id")
		if err != nil {
			return err
		}
		site = installed.SiteID
	}
	out := json.NewEncoder(output)
	var result any
	switch c.Name {
	case "define":
		switch scope {
		case siteOptionFields:
			result, err = store.DefineOptionPage(ctx, site, expected, storage.OptionPageDefinition{
				OptionPageSummary: storage.OptionPageSummary{Key: key, Title: definition.Title}, Fields: definition.Fields})
		case taxonomyTermFields:
			result, err = store.DefineTaxonomyFieldGroup(ctx, site, kind, expected, storage.TaxonomyFieldGroupDefinition{
				TaxonomyFieldGroupSummary: storage.TaxonomyFieldGroupSummary{Kind: kind, Key: key, Title: definition.Title}, Fields: definition.Fields})
		case userProfileFields:
			result, err = store.DefineUserFieldGroup(ctx, site, expected, storage.UserFieldGroupDefinition{
				UserFieldGroupSummary: storage.UserFieldGroupSummary{Key: key, Title: definition.Title}, Fields: definition.Fields})
		}
	case "list":
		switch scope {
		case siteOptionFields:
			rows, err := store.ListOptionPages(ctx, site, after, limit+1)
			return encodeFieldGroupPage(out, rows, err, limit, func(item storage.OptionPageSummary) string { return item.Key })
		case taxonomyTermFields:
			rows, err := store.ListTaxonomyFieldGroups(ctx, site, kind, after, limit+1)
			return encodeFieldGroupPage(out, rows, err, limit, func(item storage.TaxonomyFieldGroupSummary) string { return item.Key })
		case userProfileFields:
			rows, err := store.ListUserFieldGroups(ctx, site, after, limit+1)
			return encodeFieldGroupPage(out, rows, err, limit, func(item storage.UserFieldGroupSummary) string { return item.Key })
		}
	case "show":
		switch scope {
		case siteOptionFields:
			result, err = store.OptionEdition(ctx, site, key, locale)
		case taxonomyTermFields:
			result, err = store.TaxonomyFieldEdition(ctx, site, kind, object, key, locale)
		case userProfileFields:
			result, err = store.UserFieldEdition(ctx, site, object, key)
		}
	default:
		return errors.New("unknown field group command")
	}
	if err != nil {
		return err
	}
	return out.Encode(result)
}

func encodeFieldGroupPage[T any](out *json.Encoder, items []T, err error, limit int, key func(T) string) error {
	if err != nil {
		return err
	}
	if items == nil {
		items = []T{}
	}
	var next string
	if len(items) > limit {
		items, next = items[:limit], key(items[limit-1])
	}
	return out.Encode(struct {
		Items []T    `json:"items"`
		Next  string `json:"next,omitempty"`
	}{items, next})
}

type optionPageInput struct {
	Title  string                    `json:"title"`
	Fields []storage.FieldDefinition `json:"fields"`
}

func decodeOptionPageInput(raw []byte) (optionPageInput, error) {
	var input optionPageInput
	if len(raw) > storage.MaxFieldGroupTransferBytes {
		return optionPageInput{}, fmt.Errorf("field group definition exceeds %d bytes", storage.MaxFieldGroupTransferBytes)
	}
	if err := jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)); err != nil {
		return optionPageInput{}, fmt.Errorf("read field group definition: %w", err)
	}
	if strings.TrimSpace(input.Title) == "" || input.Fields == nil {
		return optionPageInput{}, errors.New("field group definition requires a title and fields array")
	}
	return input, nil
}
