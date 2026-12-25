package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/RCooLeR/kit/webauth"
	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type personalKeyRequestContext struct{}
type personalKeyRequests struct {
	slots, waiters chan struct{}
	perKey, total  *webauth.Limiter
}

func newPersonalKeyRequests() *personalKeyRequests {
	return &personalKeyRequests{slots: make(chan struct{}, 4), waiters: make(chan struct{}, 32), perKey: webauth.NewLimiter(120, time.Minute, time.Now), total: webauth.NewLimiter(1200, time.Minute, time.Now)}
}

// This is an exact adapter allowlist, independent of descriptive catalog labels.
func personalKeyOperation(method, pattern string) string {
	if op := machineops.SchemaConfigurationOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.AccountAuditOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.DiagnosticReadOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.ManagedAccountOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.RedirectReadOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.MediaSelectionOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.TaxonomyInspectionOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.RoleWriteOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.RoleDiscoveryOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.MediaMetadataWriteOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.FormSubmissionOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.RevisionRestorationOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.SEOWriteOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.EditorialReviewOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.SEOReadOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.ScheduleOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.LifecycleOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.PublicationOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.TranslationOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.SchemaDiscoveryOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.DraftCreationOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.HTMLConversionOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.NavigationOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.TaxonomyWriteOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.ContentCollectionOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.SearchSettingsOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.MediaOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.ReadingSettingsOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.ConsentOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.MeasurementOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.GeneralSettingsOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.DiscussionOperation(method, pattern); op != "" {
		return op
	}
	if op := machineops.AnalyticsOperation(method, pattern); op != "" {
		return op
	}
	if (pattern == "GET /api/v1/content/{id}/revisions" || pattern == "GET /api/v1/content/{id}/revisions/{revision}") && (method == http.MethodGet || method == http.MethodHead) {
		return storage.PersonalKeyHistory
	}
	if pattern == "GET /api/v1/content/{id}" && (method == http.MethodGet || method == http.MethodHead) {
		return storage.PersonalKeyArticle
	}
	if pattern == "PUT /api/v1/content/{id}" && method == http.MethodPut {
		return storage.PersonalKeySave
	}
	return ""
}
func (a *API) handlePersonalKeyRequest(w http.ResponseWriter, r *http.Request) bool {
	headers := r.Header.Values("Authorization")
	if len(headers) == 0 {
		return false
	}
	// Keep the existing scoped editorial bearer protocol separate. Its parser
	// rejects the new credential; it never falls back to a Desk cookie.
	if isExternalEditorialBearerPath(r.URL.Path) {
		return false
	}
	// Integration keys are the api-keys module.
	if !a.store.ModuleOn(r.Context(), builtinmodules.APIKeys) {
		moduleDisabled(w, builtinmodules.APIKeys)
		return true
	}
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	if len(headers) != 1 {
		problem(w, 400, "credentials", "Send exactly one Authorization header.")
		return true
	}
	for _, cookie := range r.Cookies() {
		if cookie.Name == a.cookie {
			problem(w, 400, "credentials", "Use one credential path for this request.")
			return true
		}
	}
	if len(r.Header.Values("Origin")) != 0 {
		problem(w, 403, "origin", "Integration keys are for server-to-server requests without Origin.")
		return true
	}
	if !a.personalKeyTransport() {
		problem(w, 403, "integration-key-transport", "Personal integration keys require HTTPS or explicit loopback development.")
		return true
	}
	_, pattern := a.mux.Handler(r)
	operation := personalKeyOperation(r.Method, pattern)
	if operation == "" {
		problem(w, 401, "credentials", "This operation does not accept personal integration keys.")
		return true
	}
	scheme, raw, ok := strings.Cut(headers[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		problem(w, 401, "credentials", "Use a personal integration key bearer credential.")
		return true
	}
	id, digest, err := storage.ParsePersonalKeyCredential(raw)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return true
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/content/"), "/")
	pathID := parts[0]
	isAccountAudit := machineops.AccountAuditOperation(r.Method, pattern) != ""
	isManagedAccounts := machineops.ManagedAccountOperation(r.Method, pattern) != ""
	isMediaSelections := machineops.MediaSelectionOperation(r.Method, pattern) != ""
	isRoleWrite := machineops.RoleWriteOperation(r.Method, pattern) != ""
	isRoles := isRoleWrite || machineops.RoleDiscoveryOperation(r.Method, pattern) != ""
	isReviewQueue := operation == "listEditorialReviews"
	isSEOWrite := machineops.SEOWriteOperation(r.Method, pattern) != ""
	isSEO := isSEOWrite || machineops.SEOReadOperation(r.Method, pattern) != ""
	isSchema := machineops.SchemaDiscoveryOperation(r.Method, pattern) != ""
	isCreate := operation == "createDraft"
	isHTMLConversion := operation == "convertHTMLFragment"
	isNavigation := machineops.NavigationOperation(r.Method, pattern) != ""
	isCollection := machineops.ContentCollectionOperation(r.Method, pattern) != ""
	isSchemaConfiguration := machineops.SchemaConfigurationOperation(r.Method, pattern) != ""
	isDiagnosticRead := machineops.DiagnosticReadOperation(r.Method, pattern) != ""
	isRedirectRead := machineops.RedirectReadOperation(r.Method, pattern) != ""
	isTaxonomyInspection := machineops.TaxonomyInspectionOperation(r.Method, pattern) != ""
	isTaxonomyWrite := machineops.TaxonomyWriteOperation(r.Method, pattern) != ""
	isSearch := machineops.SearchSettingsOperation(r.Method, pattern) != ""
	isForms := machineops.FormSubmissionOperation(r.Method, pattern) != ""
	isMedia := machineops.MediaOperation(r.Method, pattern) != ""
	isMediaWrite := machineops.MediaMetadataWriteOperation(r.Method, pattern) != ""
	isReading := machineops.ReadingSettingsOperation(r.Method, pattern) != ""
	isConsent := machineops.ConsentOperation(r.Method, pattern) != ""
	isMeasurement := machineops.MeasurementOperation(r.Method, pattern) != ""
	isGeneral := machineops.GeneralSettingsOperation(r.Method, pattern) != ""
	isAnalytics := machineops.AnalyticsOperation(r.Method, pattern) != ""
	isDiscussion := machineops.DiscussionOperation(r.Method, pattern) != ""
	target, err := uuid.Parse(pathID)
	if !isSchemaConfiguration && !isAccountAudit && !isDiagnosticRead && !isManagedAccounts && !isRedirectRead && !isMediaSelections && !isRoles && !isForms && !isReviewQueue && !isSEO && !isSchema && !isCreate && !isHTMLConversion && !isNavigation && !isCollection && !isTaxonomyWrite && !isTaxonomyInspection && !isSearch && !isMedia && !isMediaWrite && !isReading && !isConsent && !isMeasurement && !isGeneral && !isAnalytics && !isDiscussion && (err != nil || target == uuid.Nil || target.String() != pathID) || (r.URL.RawPath != "" && r.URL.EscapedPath() != r.URL.Path) {
		failure(w, storage.ErrNotFound)
		return true
	}
	control := a.personalKeys
	if control == nil {
		failure(w, storage.ErrPersonalKeyUnavailable)
		return true
	}
	if !control.total.Allow(a.siteID.String()) || !control.perKey.Allow(id.String()) {
		w.Header().Set("Retry-After", "60")
		problem(w, 429, "integration-key-rate", "Too many integration key requests. Try again later.")
		return true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	select {
	case control.waiters <- struct{}{}:
	default:
		problem(w, 503, "integration-key-busy", "The integration key service is busy. Try again later.")
		return true
	}
	select {
	case control.slots <- struct{}{}:
		<-control.waiters
		defer func() { <-control.slots }()
	case <-ctx.Done():
		<-control.waiters
		failure(w, ctx.Err())
		return true
	}
	identity, err := a.store.LookupPersonalKey(ctx, a.siteID, id)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return true
	}
	epoch, err := a.store.RuntimeEpoch(ctx)
	if err != nil {
		editorialAuthorityFailure(w, err)
		return true
	}
	authority := storage.EditorialAuthority{Kind: storage.EditorialPersonalKey, SiteID: a.siteID, ActorID: identity.OwnerID, ExpectedEpoch: epoch, KeyID: id, KeyDigest: digest, KeyVersion: identity.Version, Operation: operation}
	tracked := &personalKeyResponse{ResponseWriter: w}
	ctx = storage.WithIssuer(ctx, authority, identity.Access)
	r = r.WithContext(context.WithValue(ctx, personalKeyRequestContext{}, true))
	if isAccountAudit {
		userID := uuid.Nil
		if operation == "listManagedUserGrantHistory" {
			raw := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/users/"), "/grant-history")
			id, err := uuid.Parse(raw)
			if err != nil || id == uuid.Nil || id.String() != raw {
				failure(tracked, storage.ErrNotFound)
				return true
			}
			userID = id
		}
		a.authorityAccountAudit(tracked, r, storage.OperationAuthority(authority), operation, userID)
	} else if isManagedAccounts {
		userID := uuid.Nil
		if operation == "getManagedUser" {
			raw := strings.TrimPrefix(r.URL.Path, "/api/v1/users/")
			id, err := uuid.Parse(raw)
			if err != nil || id == uuid.Nil || id.String() != raw {
				failure(tracked, storage.ErrNotFound)
				return true
			}
			userID = id
		}
		a.authorityManagedAccounts(tracked, r, storage.OperationAuthority(authority), operation, userID, true)
	} else if isMediaSelections {
		a.authorityMediaSelections(tracked, r, storage.OperationAuthority(authority), operation, true)
	} else if isRoleWrite {
		if operation != "createManagedUserRole" {
			r.SetPathValue("role", strings.TrimPrefix(r.URL.Path, "/api/v1/roles/"))
		}
		a.authorityRoleWrite(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isRoles {
		a.authorityRoleDiscovery(tracked, r, storage.OperationAuthority(authority), operation)
	} else if operation == "restoreRevision" {
		if len(parts) == 4 {
			r.SetPathValue("revision", parts[2])
		}
		a.authorityRestoreRevision(tracked, r, storage.OperationAuthority(authority), target)
	} else if operation == "trashArticle" || operation == "restoreTrashedArticle" {
		a.authorityLifecycle(tracked, r, storage.OperationAuthority(authority), target, operation)
	} else if machineops.EditorialReviewOperation(r.Method, pattern) != "" {
		if (operation == "decideEditorialReview" || operation == "listEditorialReviewComments" || operation == "appendEditorialReviewComment") && len(parts) == 4 {
			r.SetPathValue("revision", parts[2])
		}
		a.authorityReviewOperation(tracked, r, storage.OperationAuthority(authority), target, operation)
	} else if isSEO {
		target = uuid.Nil
		if operation == "getArticleSEOFocus" || operation == "saveEditorialSEO" || operation == "setArticleSEOFocus" {
			target, err = uuid.Parse(pathID)
			if err != nil || target == uuid.Nil || target.String() != pathID {
				failure(tracked, storage.ErrNotFound)
				return true
			}
		}
		if isSEOWrite {
			a.authoritySEOWrite(tracked, r, storage.OperationAuthority(authority), operation, target)
		} else {
			a.authoritySEORead(tracked, r, storage.OperationAuthority(authority), operation, target)
		}
	} else if operation == "getSchedule" || operation == "schedule" || operation == "cancelSchedule" {
		a.authoritySchedule(tracked, r, storage.OperationAuthority(authority), target, operation)
	} else if operation == "publish" || operation == "unpublish" {
		a.authorityPublication(tracked, r, storage.OperationAuthority(authority), target, operation)
	} else if operation == "createTranslation" {
		a.authorityCreateTranslation(tracked, r, storage.OperationAuthority(authority), target)
	} else if operation == "listTranslations" {
		a.authorityTranslations(tracked, r, storage.OperationAuthority(authority), target)
	} else if isSchema {
		target = uuid.Nil
		if operation != "listTypes" && operation != "listLayouts" {
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/types/"), "/")
			r.SetPathValue("id", parts[0])
		}
		if operation == "listLayouts" {
			a.authorityLayouts(tracked, r, storage.OperationAuthority(authority))
		} else {
			a.authoritySchemaDiscovery(tracked, r, storage.OperationAuthority(authority), operation)
		}
	} else if isCreate {
		target = uuid.Nil
		a.authorityCreateDraft(tracked, r, storage.OperationAuthority(authority))
	} else if isHTMLConversion {
		target = uuid.Nil
		a.authorityConvertHTML(tracked, r, storage.OperationAuthority(authority))
	} else if isNavigation {
		target = uuid.Nil
		prefix := "/api/v1/navigation/"
		if operation == "getNavigationLocations" || operation == "assignNavigationLocations" {
			prefix = "/api/v1/navigation-locations/"
		}
		navigationParts := strings.Split(strings.TrimPrefix(r.URL.Path, prefix), "/")
		r.SetPathValue("locale", navigationParts[0])
		if len(navigationParts) == 2 {
			r.SetPathValue("key", navigationParts[1])
		}
		a.authorityNavigation(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isSchemaConfiguration {
		if operation == "getTypeSettings" {
			r.SetPathValue("id", strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/types/"), "/settings"))
		} else {
			location, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/field-groups/"), "/")
			r.SetPathValue("location", location)
			r.SetPathValue("key", key)
		}
		a.authoritySchemaConfiguration(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isDiagnosticRead {
		a.authorityDiagnosticRead(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isRedirectRead {
		a.authorityRedirectRead(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isTaxonomyInspection {
		target = uuid.Nil
		idText, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/taxonomy/terms/"), "/")
		termID, err := uuid.Parse(idText)
		if err != nil || termID == uuid.Nil || termID.String() != idText {
			failure(tracked, storage.ErrNotFound)
			return true
		}
		a.authorityTaxonomyInspection(tracked, r, storage.OperationAuthority(authority), operation, termID)
	} else if isTaxonomyWrite {
		if operation == "updateTaxonomyTerm" || operation == "deleteTaxonomyTerm" {
			r.SetPathValue("id", strings.TrimPrefix(r.URL.Path, "/api/v1/taxonomy/terms/"))
		}
		if operation == "deleteTaxonomyTerm" {
			a.authorityDeleteTaxonomy(tracked, r, storage.OperationAuthority(authority))
		} else {
			a.authorityTaxonomyWrite(tracked, r, storage.OperationAuthority(authority), operation, false)
		}
	} else if isCollection {
		target = uuid.Nil
		a.authorityContentCollection(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isSearch {
		target = uuid.Nil
		a.authoritySearchSettings(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isMediaWrite {
		versionID := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/media/versions/"), "/")[0]
		r.SetPathValue("id", versionID)
		target, _ = uuid.Parse(versionID)
		if operation == "setMediaTexts" {
			a.authorityMediaTextsWrite(tracked, r, storage.OperationAuthority(authority))
		} else {
			a.authorityMediaMetadataWrite(tracked, r, storage.OperationAuthority(authority), operation)
		}
	} else if isForms {
		target = uuid.Nil
		if operation == "getFormSubmission" || operation == "createDraftFromFormSubmission" {
			tail := strings.TrimPrefix(r.URL.Path, "/api/v1/form-submissions/")
			if operation == "createDraftFromFormSubmission" {
				tail = strings.TrimSuffix(tail, "/draft")
			}
			key, id, _ := strings.Cut(tail, "/")
			r.SetPathValue("key", key)
			r.SetPathValue("id", id)
		}
		if operation == "createDraftFromFormSubmission" {
			a.authorityFormPromotion(tracked, r, storage.OperationAuthority(authority))
		} else {
			a.authorityFormSubmission(tracked, r, storage.OperationAuthority(authority), operation)
		}
	} else if isMedia {
		target = uuid.Nil
		if operation == "listMediaVersions" {
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/media/files/"), "/versions")
			r.SetPathValue("id", id)
		} else if operation == "getMediaTexts" || operation == "getImageDescription" || operation == "getMediaRights" || operation == "listMediaRightsHistory" {
			id, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/media/versions/"), "/")
			parsed, err := uuid.Parse(id)
			if err != nil || parsed == uuid.Nil || parsed.String() != id {
				failure(tracked, storage.ErrNotFound)
				return true
			}
			r.SetPathValue("id", id)
		}
		a.authorityMedia(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isReading {
		target = uuid.Nil
		if operation == "listReadingTargets" {
			a.authorityReadingTargets(tracked, r, storage.OperationAuthority(authority))
		} else {
			a.authorityReadingSettings(tracked, r, storage.OperationAuthority(authority), operation)
		}
	} else if isConsent {
		target = uuid.Nil
		a.authorityConsent(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isMeasurement {
		target = uuid.Nil
		a.authorityMeasurement(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isGeneral {
		target = uuid.Nil
		a.authorityGeneralSettings(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isDiscussion {
		target = uuid.Nil
		if operation != "getDiscussionSettings" && operation != "setDiscussionSettings" {
			r.SetPathValue("id", parts[0])
			target, _ = uuid.Parse(parts[0])
			if operation == "moderateDiscussion" && len(parts) == 3 {
				r.SetPathValue("comment", parts[2])
			}
		}
		a.authorityDiscussion(tracked, r, storage.OperationAuthority(authority), operation)
	} else if isAnalytics {
		target = uuid.Nil
		if operation == "getAnalyticsArticle" {
			// This exact adapter runs before ServeMux binds path variables.
			// The shared handler still validates the canonical UUID itself.
			r.SetPathValue("id", strings.TrimPrefix(r.URL.Path, "/api/v1/analytics/articles/"))
		}
		a.authorityAnalytics(tracked, r, storage.OperationAuthority(authority), operation)
	} else if operation == storage.PersonalKeyHistory {
		revision := ""
		if len(parts) == 3 {
			revision = parts[2]
		}
		a.authorityHistory(tracked, r, authority, target, revision)
	} else {
		a.authorityDraft(tracked, r, authority, target)
	}
	if tracked.status >= 400 {
		reason := "unavailable"
		switch tracked.status {
		case 401:
			reason = "credentials"
		case 403, 404:
			reason = "scope"
		case 409, 412, 428:
			reason = "conflict"
		case 400, 413, 415, 422:
			reason = "invalid"
		}
		event := storage.PersonalKeyEvent{KeyID: id, OwnerID: identity.OwnerID, Operation: operation, Reason: reason, Version: identity.Version, TargetID: target}
		audit, cancel := context.WithTimeout(ctx, time.Second)
		_ = a.store.RecordPersonalKeyRefusal(audit, a.siteID, event)
		cancel()
	}
	return true
}

type personalKeyResponse struct {
	http.ResponseWriter
	status int
}

func (w *personalKeyResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *personalKeyResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (a *API) notePersonalKeyUse(r *http.Request, token storage.EditorialRelease) {
	if active, _ := r.Context().Value(personalKeyRequestContext{}).(bool); !active {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	_ = a.store.RecordPersonalKeyUse(ctx, token)
}
