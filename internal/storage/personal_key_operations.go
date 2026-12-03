package storage

import (
	"context"
	"database/sql"
	"pressprout/internal/machineops"
)

type PersonalKeyOperationChoice struct {
	machineops.Definition
	Eligible bool   `json:"eligible"`
	Reason   string `json:"reason,omitempty"`
}
type PersonalKeyOperationPreset struct {
	ID         string   `json:"id"`
	Operations []string `json:"operations"`
}
type PersonalKeyOperationChoices struct {
	Operations []PersonalKeyOperationChoice `json:"operations"`
	Presets    []PersonalKeyOperationPreset `json:"presets"`
	Release    PersonalKeyRelease           `json:"-"`
}

func (s *Store) ReadPersonalKeyOperationChoices(ctx context.Context, a EditorialAuthority) (PersonalKeyOperationChoices, error) {
	var result PersonalKeyOperationChoices
	err := s.runWrite(ctx, func(tx *sql.Tx) error {
		manager, err := s.lockPersonalKeyManager(ctx, tx, a, a.ActorID, false)
		if err != nil {
			return err
		}
		if err := s.personalKeyManagerRecovery(ctx, tx, a); err != nil {
			return err
		}
		result.Operations = []PersonalKeyOperationChoice{}
		for _, definition := range machineops.Definitions() {
			eligible := AllowsPerCallOperation(manager.grant, definition.ID)
			if definition.BindingKind == "selected_article" {
				eligible = manager.grant.Allows("content.read_draft", manager.grant.Locale, manager.grant.ObjectID) && (definition.ID != PersonalKeySave || manager.grant.Allows("content.edit", manager.grant.Locale, manager.grant.ObjectID))
			}
			choice := PersonalKeyOperationChoice{Definition: definition, Eligible: eligible}
			if !eligible {
				choice.Reason = "owner_grant"
			}
			result.Operations = append(result.Operations, choice)
		}
		result.Presets = []PersonalKeyOperationPreset{
			{ID: "draft_author", Operations: []string{PersonalKeyArticle, PersonalKeySave}},
			{ID: "article_history", Operations: []string{PersonalKeyHistory}},
			{ID: "analytics_reports", Operations: []string{"getAnalyticsSummary", "getAnalyticsOverview", "listAnalyticsArticles", "getAnalyticsArticle", "listAnalyticsListings", "listAnalyticsReferrers", "listAnalyticsSearches", "getAnalyticsNotFound"}},
			{ID: "analytics_settings_read", Operations: []string{"getAnalyticsSettings"}},
			{ID: "analytics_settings_write", Operations: []string{"setAnalyticsSettings"}},
			{ID: "analytics_export", Operations: []string{"exportAnalytics"}},
		}
		result.Release = s.keyManagementRelease(a, manager, a.ActorID, false, nil, false)
		return s.personalKeyManagerCurrent(manager)
	})
	if err != nil {
		return PersonalKeyOperationChoices{}, err
	}
	return result, nil
}
