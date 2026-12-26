package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
)

type SyndicationSubscription struct {
	ContentID          uuid.UUID `json:"content_id"`
	SourceSiteID       uuid.UUID `json:"source_site_id"`
	SourceContentID    uuid.UUID `json:"source_content_id"`
	SourceLocale       string    `json:"source_locale"`
	KeyID              string    `json:"key_id"`
	State              string    `json:"state"`
	Version            int64     `json:"version"`
	LatestGeneration   int64     `json:"latest_generation"`
	AcceptedGeneration int64     `json:"accepted_generation"`
	ProposalState      string    `json:"proposal_state,omitempty"`
	ProposalKind       string    `json:"proposal_kind,omitempty"`
	ProposalRevision   int64     `json:"proposal_revision,omitempty"`
}

type SyndicationInput struct {
	SiteID, ActorID, ContentID uuid.UUID                `json:"-"`
	Operation                  string                   `json:"operation"`
	Update                     *SyndicationUpdate       `json:"update,omitempty"`
	TrustedKeyID               string                   `json:"trusted_key_id,omitempty"`
	ExpectedVersion            int64                    `json:"expected_version,omitempty"`
	ExpectedPlan               string                   `json:"expected_plan,omitempty"`
	Choices                    map[string]string        `json:"choices,omitempty"`
	Mappings                   ContentPromotionMappings `json:"mappings,omitzero"`
}

type SyndicationResult struct {
	Subscription *SyndicationSubscription `json:"subscription,omitempty"`
	Plan         *ContentPromotionPlan    `json:"plan,omitempty"`
	Draft        *ContentPromotionDraft   `json:"draft,omitempty"`
}

type syndicationProposal struct {
	kind, state, fingerprint string
	revision                 int64
	update                   SyndicationUpdate
	decision                 sql.NullString
	decider                  uuid.NullUUID
	receipt                  []byte
}

func (s *Store) lockSyndicationSubscription(ctx context.Context, tx *sql.Tx, in SyndicationInput) (SyndicationSubscription, string, error) {
	sub := SyndicationSubscription{ContentID: in.ContentID}
	var public string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT source_site_id,source_content_id,source_locale,source_public_key,state,version,latest_generation,accepted_generation
		FROM content_syndication_subscriptions WHERE site_id=? AND content_id=? FOR UPDATE`), s.id(in.SiteID), s.id(in.ContentID)).
		Scan(&sub.SourceSiteID, &sub.SourceContentID, &sub.SourceLocale, &public, &sub.State, &sub.Version, &sub.LatestGeneration, &sub.AcceptedGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return sub, "", ErrNotFound
	}
	if err != nil {
		return sub, "", err
	}
	key, err := hexPublicKey(public)
	sub.KeyID = key.KeyID
	return sub, public, err
}

func (s *Store) readSyndicationProposal(ctx context.Context, tx *sql.Tx, in SyndicationInput, generation int64) (syndicationProposal, error) {
	var proposal syndicationProposal
	var payload []byte
	err := tx.QueryRowContext(ctx, s.bind(`SELECT source_revision,kind,state,payload,fingerprint,decision_fingerprint,decided_by,receipt
		FROM content_syndication_updates WHERE site_id=? AND content_id=? AND source_generation=?`),
		s.id(in.SiteID), s.id(in.ContentID), generation).Scan(&proposal.revision, &proposal.kind, &proposal.state, &payload, &proposal.fingerprint,
		&proposal.decision, &proposal.decider, &proposal.receipt)
	if err != nil {
		return proposal, err
	}
	err = json.Unmarshal(payload, &proposal.update)
	return proposal, err
}

func (s *Store) insertSyndicationProposal(ctx context.Context, tx *sql.Tx, in SyndicationInput, state, fingerprint string) error {
	update := *in.Update
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO content_syndication_updates(site_id,content_id,source_generation,source_revision,kind,state,payload,fingerprint,submitted_by)
		VALUES (?,?,?,?,?,?,?,?,?)`), s.id(in.SiteID), s.id(in.ContentID), update.Generation, update.revision(), update.Kind, state,
		string(rawPromotionValue(update)), fingerprint, s.id(in.ActorID))
	return err
}

func (s *Store) prepareSyndication(ctx context.Context, tx *sql.Tx, in SyndicationInput, grant UserGrant, update SyndicationUpdate, typeID uuid.UUID, locale string) (ContentPromotionInput, ContentPromotionPlan, []preparedContentPromotion, error) {
	promotion := ContentPromotionInput{SiteID: in.SiteID, ActorID: in.ActorID, Package: *update.Package, Targets: []ContentPromotionTarget{{
		SourceContentID: update.SourceContentID, ContentID: in.ContentID, TypeID: typeID, Locale: locale, Choices: in.Choices, Mappings: in.Mappings,
	}}, signed: true}
	if err := validateContentPromotion(promotion); err != nil {
		return promotion, ContentPromotionPlan{}, nil, err
	}
	plan, work, err := s.prepareContentPromotion(ctx, tx, promotion, grant)
	if err == nil {
		plan.Fingerprint, err = promotionDigest(struct {
			Plan      string
			Signature string
		}{plan.Fingerprint, update.Signature})
	}
	return promotion, plan, work, err
}

func (s *Store) Syndication(ctx context.Context, in SyndicationInput) (SyndicationResult, error) {
	if in.SiteID == uuid.Nil || in.ActorID == uuid.Nil || in.ContentID == uuid.Nil {
		return SyndicationResult{}, ErrInvalid
	}
	if len(in.Mappings.Articles)+len(in.Mappings.Media)+len(in.Mappings.Terms)+len(in.Mappings.Sections) != 0 {
		switch in.Operation {
		case "preview-consent", "consent", "preview", "accept":
		default:
			return SyndicationResult{}, ErrInvalid
		}
	}
	var fingerprint string
	var err error
	switch in.Operation {
	case "preview-consent", "consent", "receive":
		if in.Update == nil || in.Update.SourceSiteID == in.SiteID {
			return SyndicationResult{}, ErrInvalid
		}
		if err := verifySyndicationUpdate(*in.Update); err != nil {
			return SyndicationResult{}, err
		}
		fingerprint, err = promotionDigest(in.Update.Signature)
		if err != nil {
			return SyndicationResult{}, err
		}
		if in.Operation != "receive" {
			if in.Update.Kind != "update" || in.TrustedKeyID != in.Update.KeyID {
				return SyndicationResult{}, ErrSyndicationSignature
			}
		}
	case "status", "preview", "accept", "decline", "detach":
		if in.Update != nil {
			return SyndicationResult{}, ErrInvalid
		}
	default:
		return SyndicationResult{}, ErrInvalid
	}
	var result SyndicationResult
	err = s.runWrite(ctx, func(tx *sql.Tx) error {
		result = SyndicationResult{}
		grant, err := s.promotionGrant(ctx, tx, in.SiteID, in.ActorID)
		if err != nil {
			return err
		}
		var gardenID, typeID, ownerID uuid.UUID
		var locale string
		err = tx.QueryRowContext(ctx, s.bind("SELECT garden_id,type_id,owner_id,locale FROM content_items WHERE site_id=? AND content_id=? AND trashed=FALSE"), s.id(in.SiteID), s.id(in.ContentID)).Scan(&gardenID, &typeID, &ownerID, &locale)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		target := TargetFor(gardenID, locale, typeID, ownerID)
		if !grant.Access().Item(CapReadDraft, target) ||
			(in.Operation != "status" && !grant.Access().Item(CapContent, target)) {
			return ErrPromotionForbidden
		}
		sub, public, err := s.lockSyndicationSubscription(ctx, tx, in)
		if in.Operation == "consent" || in.Operation == "preview-consent" {
			if err == nil {
				if public != in.Update.PublicKey || sub.SourceSiteID != in.Update.SourceSiteID ||
					sub.SourceContentID != in.Update.SourceContentID || sub.SourceLocale != in.Update.SourceLocale {
					return ErrSyndicationSignature
				}
				if sub.State == "detached" {
					if in.ExpectedVersion != sub.Version || in.Update.Generation <= sub.LatestGeneration {
						return ErrPromotionPrecondition
					}
					return s.consentSyndication(ctx, tx, in, grant, typeID, locale, fingerprint, sub.Version, &result)
				}
				if in.Operation == "consent" {
					return s.retrySyndicationConsent(ctx, tx, in, sub, fingerprint, &result)
				}
				return ErrConflict
			}
			if !errors.Is(err, ErrNotFound) {
				return err
			}
			return s.consentSyndication(ctx, tx, in, grant, typeID, locale, fingerprint, 0, &result)
		}
		if err != nil {
			return err
		}
		proposal, err := s.readSyndicationProposal(ctx, tx, in, sub.LatestGeneration)
		if err != nil {
			return err
		}
		sub.ProposalKind, sub.ProposalState, sub.ProposalRevision = proposal.kind, proposal.state, proposal.revision
		result.Subscription = &sub
		return s.reviewSyndication(ctx, tx, in, grant, typeID, locale, public, fingerprint, proposal, &result)
	})
	if err != nil {
		return SyndicationResult{}, err
	}
	return result, nil
}

func (s *Store) consentSyndication(ctx context.Context, tx *sql.Tx, in SyndicationInput, grant UserGrant, typeID uuid.UUID, locale, fingerprint string, detachedVersion int64, result *SyndicationResult) error {
	promotion, plan, work, err := s.prepareSyndication(ctx, tx, in, grant, *in.Update, typeID, locale)
	if err != nil {
		return err
	}
	if detachedVersion > 0 {
		plan.Fingerprint, err = promotionDigest(struct {
			Plan            string
			DetachedVersion int64
		}{plan.Fingerprint, detachedVersion})
		if err != nil {
			return err
		}
	}
	result.Plan = &plan
	if in.Operation == "preview-consent" {
		return nil
	}
	if plan.Fingerprint != in.ExpectedPlan {
		return ErrPromotionPrecondition
	}
	if len(plan.Entries[0].Conflicts) != 0 {
		return ErrPromotionConflict
	}
	draft, err := s.applyContentPromotionDraft(ctx, tx, promotion, grant, work[0])
	if err != nil {
		return err
	}
	update := *in.Update
	version := detachedVersion + 1
	if detachedVersion > 0 {
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_syndication_subscriptions
            SET state='active',version=?,latest_generation=?,accepted_generation=?,consented_by=?
            WHERE site_id=? AND content_id=?`), version, update.Generation, update.Generation, s.id(in.ActorID), s.id(in.SiteID), s.id(in.ContentID))
	} else {
		_, err = tx.ExecContext(ctx, s.bind(`INSERT INTO content_syndication_subscriptions
		(site_id,content_id,source_site_id,source_content_id,source_locale,source_public_key,state,version,latest_generation,accepted_generation,consented_by)
		VALUES (?,?,?,?,?,?,'active',1,?,?,?)`), s.id(in.SiteID), s.id(in.ContentID), s.id(update.SourceSiteID), s.id(update.SourceContentID),
			update.SourceLocale, update.PublicKey, update.Generation, update.Generation, s.id(in.ActorID))
	}
	if uniqueViolation(err) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if err = s.insertSyndicationProposal(ctx, tx, in, "accepted", fingerprint); err != nil {
		return err
	}
	decision, err := syndicationConsentDigest(in)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_syndication_updates SET decision_fingerprint=?,decided_by=?,receipt=?
		WHERE site_id=? AND content_id=? AND source_generation=?`), decision, s.id(in.ActorID), string(rawPromotionValue(draft)),
		s.id(in.SiteID), s.id(in.ContentID), update.Generation)
	if err != nil {
		return err
	}
	result.Subscription = &SyndicationSubscription{ContentID: in.ContentID, SourceSiteID: update.SourceSiteID, SourceContentID: update.SourceContentID,
		SourceLocale: update.SourceLocale, KeyID: update.KeyID, State: "active", Version: version, LatestGeneration: update.Generation, AcceptedGeneration: update.Generation,
		ProposalState: "accepted", ProposalKind: update.Kind, ProposalRevision: update.revision()}
	result.Draft = &draft
	return nil
}

func syndicationConsentDigest(in SyndicationInput) (string, error) {
	in.Update = nil
	return promotionDigest(in)
}

func (s *Store) retrySyndicationConsent(ctx context.Context, tx *sql.Tx, in SyndicationInput, sub SyndicationSubscription, fingerprint string, result *SyndicationResult) error {
	proposal, err := s.readSyndicationProposal(ctx, tx, in, in.Update.Generation)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	decision, err := syndicationConsentDigest(in)
	if err != nil {
		return err
	}
	if proposal.fingerprint != fingerprint || proposal.decision.String != decision ||
		!proposal.decider.Valid || proposal.decider.UUID != in.ActorID || len(proposal.receipt) == 0 {
		return ErrConflict
	}
	latest, err := s.readSyndicationProposal(ctx, tx, in, sub.LatestGeneration)
	if err != nil {
		return err
	}
	sub.ProposalKind, sub.ProposalState, sub.ProposalRevision = latest.kind, latest.state, latest.revision
	result.Subscription = &sub
	result.Draft = new(ContentPromotionDraft)
	return json.Unmarshal(proposal.receipt, result.Draft)
}

func (s *Store) reviewSyndication(ctx context.Context, tx *sql.Tx, in SyndicationInput, grant UserGrant, typeID uuid.UUID, locale, public, fingerprint string, proposal syndicationProposal, result *SyndicationResult) error {
	sub := result.Subscription
	if in.Operation == "status" {
		return nil
	}
	if sub.State == "detached" {
		if in.Operation == "detach" && in.ExpectedVersion+1 == sub.Version {
			return nil
		}
		return ErrConflict
	}
	if in.Operation == "receive" {
		return s.receiveSyndication(ctx, tx, in, public, fingerprint, proposal, sub)
	}
	if in.Operation == "preview" {
		if in.ExpectedVersion != 0 && in.ExpectedVersion != sub.Version {
			return ErrPromotionPrecondition
		}
		if proposal.state != "pending" || proposal.kind != "update" {
			return ErrConflict
		}
		_, plan, _, err := s.prepareSyndication(ctx, tx, in, grant, proposal.update, typeID, locale)
		result.Plan = &plan
		return err
	}
	decision, err := promotionDigest(in)
	if err != nil {
		return err
	}
	if proposal.decision.String == decision && proposal.decider.Valid && proposal.decider.UUID == in.ActorID {
		if len(proposal.receipt) == 0 {
			return nil
		}
		result.Draft = new(ContentPromotionDraft)
		return json.Unmarshal(proposal.receipt, result.Draft)
	}
	if in.ExpectedVersion != sub.Version {
		return ErrPromotionPrecondition
	}
	if in.Operation == "detach" {
		sub.State = "detached"
		if proposal.state == "pending" {
			sub.ProposalState = "superseded"
		}
	} else {
		if proposal.state != "pending" {
			return ErrConflict
		}
		sub.ProposalState = "declined"
		if in.Operation == "accept" {
			sub.ProposalState = "accepted"
			if proposal.kind == "revocation" {
				if in.ExpectedPlan != "" {
					return ErrPromotionPrecondition
				}
				if len(in.Mappings.Articles)+len(in.Mappings.Media)+len(in.Mappings.Terms)+len(in.Mappings.Sections) != 0 {
					return ErrInvalid
				}
				sub.State = "revoked"
			} else {
				promotion, plan, work, err := s.prepareSyndication(ctx, tx, in, grant, proposal.update, typeID, locale)
				if err != nil {
					return err
				}
				if plan.Fingerprint != in.ExpectedPlan {
					return ErrPromotionPrecondition
				}
				if len(plan.Entries[0].Conflicts) != 0 {
					return ErrPromotionConflict
				}
				draft, err := s.applyContentPromotionDraft(ctx, tx, promotion, grant, work[0])
				if err != nil {
					return err
				}
				result.Draft = &draft
				sub.State = "active"
			}
			sub.AcceptedGeneration = sub.LatestGeneration
		}
	}
	var receipt any
	if result.Draft != nil {
		receipt = string(rawPromotionValue(result.Draft))
	}
	if in.Operation != "detach" || proposal.state == "pending" {
		_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_syndication_updates SET state=?,decision_fingerprint=?,decided_by=?,receipt=?
			WHERE site_id=? AND content_id=? AND source_generation=?`), sub.ProposalState, decision, s.id(in.ActorID), receipt,
			s.id(in.SiteID), s.id(in.ContentID), sub.LatestGeneration)
		if err != nil {
			return err
		}
	}
	sub.Version++
	_, err = tx.ExecContext(ctx, s.bind(`UPDATE content_syndication_subscriptions SET state=?,version=?,accepted_generation=?
		WHERE site_id=? AND content_id=?`), sub.State, sub.Version, sub.AcceptedGeneration, s.id(in.SiteID), s.id(in.ContentID))
	return err
}

func (s *Store) receiveSyndication(ctx context.Context, tx *sql.Tx, in SyndicationInput, public, fingerprint string, prior syndicationProposal, sub *SyndicationSubscription) error {
	update := *in.Update
	if update.SourceSiteID != sub.SourceSiteID || update.SourceContentID != sub.SourceContentID ||
		update.SourceLocale != sub.SourceLocale || update.PublicKey != public {
		return ErrSyndicationSignature
	}
	if update.Generation == sub.LatestGeneration && fingerprint == prior.fingerprint {
		return nil
	}
	if update.Generation <= sub.LatestGeneration {
		return ErrPromotionPrecondition
	}
	if prior.state == "pending" {
		_, err := tx.ExecContext(ctx, s.bind(`UPDATE content_syndication_updates SET state='superseded'
			WHERE site_id=? AND content_id=? AND source_generation=?`), s.id(in.SiteID), s.id(in.ContentID), sub.LatestGeneration)
		if err != nil {
			return err
		}
	}
	if err := s.insertSyndicationProposal(ctx, tx, in, "pending", fingerprint); err != nil {
		return err
	}
	sub.Version++
	sub.LatestGeneration = update.Generation
	sub.ProposalState, sub.ProposalKind, sub.ProposalRevision = "pending", update.Kind, update.revision()
	_, err := tx.ExecContext(ctx, s.bind(`UPDATE content_syndication_subscriptions SET version=?,latest_generation=?
		WHERE site_id=? AND content_id=?`), sub.Version, sub.LatestGeneration, s.id(in.SiteID), s.id(in.ContentID))
	return err
}

func (s *Store) hasSyndicationSubscription(ctx context.Context, tx *sql.Tx, site, content uuid.UUID) (bool, error) {
	var exists bool
	err := tx.QueryRowContext(ctx, s.bind("SELECT EXISTS(SELECT 1 FROM content_syndication_subscriptions WHERE site_id=? AND content_id=?)"),
		s.id(site), s.id(content)).Scan(&exists)
	return exists, err
}
