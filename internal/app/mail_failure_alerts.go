package app

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/urfave/cli/v3"

	"github.com/RCooLeR/Pressprout/internal/mail"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func mailAlertsConfigFlag() cli.Flag {
	return &cli.StringFlag{Name: "mail-alerts-config-file", Usage: "JSON settings for the site's independent mail failure webhook",
		Sources: cli.EnvVars("PRESSPROUT_MAIL_ALERTS_CONFIG_FILE")}
}

func configuredMailAlerts(c *cli.Command, site uuid.UUID) (*mail.FailureAlerts, error) {
	if !c.IsSet("mail-alerts-config-file") && c.Name != "notify" {
		return nil, nil
	}
	return mail.LoadFailureAlerts(c.String("mail-alerts-config-file"), site)
}

func deliverMailAlerts(ctx context.Context, store *storage.Store, alerts *mail.FailureAlerts, limit int, encoder *json.Encoder) error {
	if limit < 1 || limit > 100 {
		return storage.ErrInvalid
	}
	for range limit {
		result, err := alerts.RunNext(ctx, store)
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := encoder.Encode(result); err != nil {
			return err
		}
	}
	return nil
}
