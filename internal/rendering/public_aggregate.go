package rendering

import (
	article "github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/i18n"
	"strings"
)

type renderedPublicAggregate struct {
	Available                                                             bool
	Text, Unavailable, RecordID, ApprovedRevision, SourceAggregateVersion string
	Rows                                                                  []renderedPublicAggregateRow
}
type renderedPublicAggregateRow struct{ ID, Text, Price string }

func publicAggregatePresentation(value *article.PublicAggregatePresentation, locale string) *renderedPublicAggregate {
	if value == nil {
		return nil
	}
	result := &renderedPublicAggregate{Unavailable: i18n.Public.Get(locale, "public", "Content unavailable")}
	if value.Status != "available" || value.View == nil || value.RecordID == nil {
		return result
	}
	result.Available = true
	result.RecordID = value.RecordID.String()
	result.Text = value.View.Text
	result.ApprovedRevision = value.View.ApprovedRevision
	result.SourceAggregateVersion = value.View.SourceAggregateVersion
	for _, row := range value.View.Rows {
		prepared := renderedPublicAggregateRow{ID: row.ID.String(), Text: row.Text}
		if money := row.Money; money != nil {
			amount := money.AmountMinor
			if money.Exponent >= 0 && money.Exponent <= 4 && len(amount) > 0 && len(amount) <= 19 {
				if money.Exponent > 0 {
					if len(amount) <= money.Exponent {
						amount = strings.Repeat("0", money.Exponent-len(amount)+1) + amount
					}
					split := len(amount) - money.Exponent
					amount = amount[:split] + "." + amount[split:]
				}
				prepared.Price = amount + " " + money.Currency
			}
		}
		result.Rows = append(result.Rows, prepared)
	}
	return result
}
