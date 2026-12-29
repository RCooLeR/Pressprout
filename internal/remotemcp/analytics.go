package remotemcp

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/RCooLeR/consent"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/analyticsservice"
	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/importer"
	"github.com/RCooLeR/Pressprout/internal/machineops"
	"github.com/RCooLeR/Pressprout/internal/navigationservice"
	"github.com/RCooLeR/Pressprout/internal/readingservice"
	"github.com/RCooLeR/Pressprout/internal/seowriteservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

type analyticsInput struct {
	From            string  `json:"from,omitempty"`
	To              string  `json:"to,omitempty"`
	Locale          string  `json:"locale,omitempty"`
	Sort            string  `json:"sort,omitempty"`
	Report          string  `json:"report,omitempty"`
	ContentID       string  `json:"content_id,omitempty"`
	Cursor          string  `json:"cursor,omitempty"`
	IfMatch         string  `json:"if_match,omitempty"`
	Page            int     `json:"page,omitempty"`
	PerPage         int     `json:"per_page,omitempty"`
	Limit           int     `json:"limit,omitempty"`
	NotFoundMonitor *bool   `json:"not_found_monitor,omitempty"`
	ExcludedIPs     *string `json:"excluded_ips,omitempty"`
}

func analyticsInputFields(operation string) (map[string]any, []string) {
	fields := map[string]any{}
	stringField := func(names ...string) {
		for _, name := range names {
			fields[name] = map[string]any{"type": "string"}
		}
	}
	integerField := func(names ...string) {
		for _, name := range names {
			fields[name] = map[string]any{"type": "integer"}
		}
	}
	var required []string
	switch operation {
	case "getAnalyticsOverview", "getAnalyticsArticle", "listAnalyticsArticles", "listAnalyticsListings", "listAnalyticsReferrers", "listAnalyticsSearches", "exportAnalytics":
		fields["from"] = map[string]any{"type": "string", "format": "date", "description": "Inclusive site date YYYY-MM-DD. Defaults to 29 days before the end date."}
		fields["to"] = map[string]any{"type": "string", "format": "date", "description": "Inclusive site date YYYY-MM-DD. Defaults to today."}
	}
	switch operation {
	case "getAnalyticsArticle":
		fields["content_id"] = map[string]any{"type": "string", "format": "uuid"}
		required = []string{"content_id"}
	case "listAnalyticsArticles":
		stringField("locale")
		integerField("page", "per_page")
	case "listAnalyticsListings", "listAnalyticsReferrers":
		integerField("page", "per_page")
	case "listAnalyticsSearches":
		stringField("sort")
		integerField("page", "per_page")
	case "exportAnalytics":
		stringField("report", "cursor")
		fields["limit"] = map[string]any{"type": "integer", "minimum": 1, "maximum": analyticsservice.MaxExportPageRows}
	case "setAnalyticsSettings":
		stringField("if_match", "excluded_ips")
		fields["not_found_monitor"] = map[string]any{"type": "boolean"}
		required = []string{"if_match", "not_found_monitor"}
	}
	return fields, required
}

func parseAnalyticsInput(operation string, raw []byte) (analyticsInput, analyticsservice.Query, error) {
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	var input *analyticsInput
	var fields map[string]json.RawMessage
	if len(raw) > 64<<10 || jsonv2.Unmarshal(raw, &input, jsonv2.RejectUnknownMembers(true)) != nil || input == nil || jsonv2.Unmarshal(raw, &fields) != nil {
		return analyticsInput{}, analyticsservice.Query{}, storage.ErrInvalid
	}
	allowed, required := analyticsInputFields(operation)
	for name, value := range fields {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return analyticsInput{}, analyticsservice.Query{}, storage.ErrInvalid
		}
	}
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			return analyticsInput{}, analyticsservice.Query{}, storage.ErrInvalid
		}
	}
	q := analyticsservice.Query{From: input.From, To: input.To, Locale: input.Locale, Sort: input.Sort, Report: input.Report, Page: input.Page, PerPage: input.PerPage}
	_, q.FromPresent = fields["from"]
	_, q.ToPresent = fields["to"]
	if input.Limit == 0 {
		if _, ok := fields["limit"]; ok {
			return analyticsInput{}, q, storage.ErrInvalid
		}
		input.Limit = analyticsservice.MaxExportPageRows
	}
	return *input, q, nil
}

func analyticsDateProblem(q analyticsservice.Query) *toolProblem {
	if q.FromPresent {
		if _, err := time.Parse(time.DateOnly, q.From); err != nil {
			return inputProblem("/from", "Use a real start date in YYYY-MM-DD format.")
		}
	}
	if q.ToPresent {
		if _, err := time.Parse(time.DateOnly, q.To); err != nil {
			return inputProblem("/to", "Use a real end date in YYYY-MM-DD format.")
		}
	}
	if q.FromPresent && q.ToPresent && q.From > q.To {
		return inputProblem("/to", "The end date must be on or after the start date.")
	}
	return nil
}

func analyticsToolResult[T any](ctx context.Context, s *Server, result analyticsservice.Result[T], err error) (*mcp.CallToolResult, error) {
	if errors.Is(err, analyticsservice.ErrRange) {
		return inputProblem("/from", "Choose dates that overlap the available reporting period.").result(), nil
	}
	if err != nil {
		return toolFailure("The analytics operation is unavailable or its arguments are invalid."), nil
	}
	body, err := analyticsservice.EncodeAndFence(ctx, analyticsservice.Service{Store: s.Store, HostID: s.HostID}, result)
	if err != nil {
		return toolFailure("The analytics operation is unavailable."), nil
	}
	out := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}
	if err := s.Store.FenceOperationRelease(ctx, result.Release); err != nil {
		return toolFailure("The analytics operation is unavailable."), nil
	}
	return out, nil
}

type analyticsSettingsEnvelope struct {
	Setting storage.AnalyticsSetting `json:"setting"`
	ETag    string                   `json:"etag"`
}

func (s *Server) analyticsTool(ctx context.Context, remote caller, operation string, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	a, err := s.operation(ctx, remote, operation)
	if err != nil {
		return toolFailure("The analytics operation is unavailable."), nil
	}
	in, q, err := parseAnalyticsInput(operation, req.Params.Arguments)
	if err != nil {
		fields, required := analyticsInputFields(operation)
		return invalidArguments(req.Params.Arguments, fields, required, "Invalid analytics arguments."), nil
	}
	if problem := analyticsDateProblem(q); problem != nil {
		return problem.result(), nil
	}
	service := analyticsservice.Service{Store: s.Store, HostID: s.HostID}
	switch operation {
	case "getAnalyticsSummary":
		r, err := service.Summary(ctx, a)
		return analyticsToolResult(ctx, s, r, err)
	case "getAnalyticsOverview":
		r, err := service.Overview(ctx, a, q)
		return analyticsToolResult(ctx, s, r, err)
	case "listAnalyticsArticles":
		r, err := service.Articles(ctx, a, q)
		return analyticsToolResult(ctx, s, r, err)
	case "getAnalyticsArticle":
		id, err := uuid.Parse(in.ContentID)
		if err != nil || id == uuid.Nil || id.String() != in.ContentID {
			return inputProblem("/content_id", "Pass the article UUID as content_id.").result(), nil
		}
		r, err := service.Article(ctx, a, id, q)
		return analyticsToolResult(ctx, s, r, err)
	case "listAnalyticsListings":
		r, err := service.Listings(ctx, a, q)
		return analyticsToolResult(ctx, s, r, err)
	case "listAnalyticsReferrers":
		r, err := service.Referrers(ctx, a, q)
		return analyticsToolResult(ctx, s, r, err)
	case "listAnalyticsSearches":
		r, err := service.Searches(ctx, a, q)
		return analyticsToolResult(ctx, s, r, err)
	case "getAnalyticsNotFound":
		r, err := service.NotFound(ctx, a)
		return analyticsToolResult(ctx, s, r, err)
	case "getAnalyticsSettings":
		r, err := service.ReadSettings(ctx, a)
		return analyticsToolResult(ctx, s, analyticsservice.Result[analyticsSettingsEnvelope]{Data: analyticsSettingsEnvelope{r.Data, strongDraftTag(r.Data.Version)}, Release: r.Release}, err)
	case "setAnalyticsSettings":
		if len(in.IfMatch) < 3 || in.IfMatch[0] != '"' || in.IfMatch[len(in.IfMatch)-1] != '"' || in.NotFoundMonitor == nil {
			return toolFailure("Supply one strong if_match version and the 404 monitor setting."), nil
		}
		expected, err := strconv.ParseInt(in.IfMatch[1:len(in.IfMatch)-1], 10, 64)
		if err != nil || expected < 0 || strongDraftTag(expected) != in.IfMatch {
			return toolFailure("Supply one strong if_match version."), nil
		}
		nextSetting := storage.AnalyticsSetting{
			NotFoundMonitor: *in.NotFoundMonitor,
			KeepExcludedIPs: in.ExcludedIPs == nil,
		}
		if in.ExcludedIPs != nil {
			nextSetting.ExcludedIPs = *in.ExcludedIPs
		}
		r, err := service.WriteSettings(ctx, a, expected, nextSetting)
		if err != nil {
			return toolFailure("The analytics settings could not be saved."), nil
		}
		if r.Conflict {
			result, err := analyticsToolResult(ctx, s, analyticsservice.Result[struct {
				Conflict bool   `json:"conflict"`
				ETag     string `json:"etag"`
			}]{Data: struct {
				Conflict bool   `json:"conflict"`
				ETag     string `json:"etag"`
			}{true, strongDraftTag(r.Setting.Version)}, Release: r.Release}, nil)
			if result != nil {
				result.IsError = true
			}
			return result, err
		}
		if s.AnalyticsExclusions != nil {
			s.AnalyticsExclusions.SetSiteExcludedIPs(r.Setting.ExcludedIPs)
		}
		result, err := analyticsToolResult(ctx, s, analyticsservice.Result[analyticsSettingsEnvelope]{Data: analyticsSettingsEnvelope{r.Setting, strongDraftTag(r.Setting.Version)}, Release: r.Release}, nil)
		if err != nil || result.IsError {
			return toolFailure(`{"outcome":"unknown","message":"Settings may have been saved; read them before retrying."}`), nil
		}
		return result, nil
	case "exportAnalytics":
		r, err := service.ExportRows(ctx, a, q, in.Cursor, in.Limit)
		return analyticsToolResult(ctx, s, r, err)
	}
	return toolFailure("Unsupported analytics operation."), nil
}

// serveAnalytics serves the site tools of an agent connection or a personal
// key. Tools follow the caller's current capabilities; an agent without
// direct execution asks for approval instead of publishing.
func (s *Server) serveAnalytics(w http.ResponseWriter, r *http.Request, remote caller, grant callerGrant, issuerAuth storage.EditorialAuthority, operations machineops.Set, direct bool, instructions string, mediaAllowed bool, limit int64) {
	catalog := &toolCatalog{names: map[string]bool{}}
	modules := s.Store.Modules(r.Context())
	profile := parseMCPProfile(r)
	for _, route := range machineops.PerCallRoutes() {
		if !operations.Has(route.ID) {
			continue
		}
		definition, _ := machineops.Lookup(route.ID)
		if !profile.allowsMachineOp(definition) {
			continue
		}
		// An operation of a built-in module that is off leaves the tool list.
		if module := definition.Module(); module != "" && !modules.On(module) {
			continue
		}
		fields, required := analyticsInputFields(route.ID)
		description := "Run the explicitly approved native analytics operation " + route.ID + "."
		if definition.Domain == "seo" {
			if definition.Effect == "write" {
				fields, required = seoWriteFields(route.ID)
			} else {
				fields, required = seoReadFields(route.ID)
			}
			description = "Read explicitly approved native SEO metadata using the current account and credential scope. Draft lists and overview require edit and draft-read rights. Private focus requires draft-read rights on the supplied article; site defaults require a site-wide operator."
			if definition.Effect == "write" {
				description = "Change SEO metadata using the exact approved operation and current strong ETag. Article writes require both draft-read and edit rights and intersect every credential selector. Draft SEO does not publish; private focus changes no draft revision. Site settings require a site-wide operator and replace public SEO defaults immediately. Omitted related focus targets are preserved; an empty related array clears them. Inspect the resource before retrying an uncertain outcome."
			}
		}
		if definition.Domain == "users" {
			fields, required = managedAccountFields(route.ID)
			description = "Read the explicitly approved account metadata with a current unrestricted site operator grant. No credentials or email are included."
		}
		if route.ID == "listAccountActivity" || route.ID == "listManagedUserGrantHistory" {
			fields, required = accountAuditFields(route.ID)
			description = "Read redacted account activity or one account grant history with an exact current site operator grant. No credentials or email addresses are returned."
		}
		if definition.Domain == "roles" {
			if definition.Effect == "write" {
				fields, required = roleWriteFields(route.ID)
				description = "Change one custom role with an exact operator grant. Updates and deletes require the current strong version; inspect the role before retrying an uncertain result."
			} else {
				fields, required = roleDiscoveryFields(route.ID)
				description = "Read the explicitly approved operator-only role and capability metadata."
			}
		}
		if definition.Domain == "navigation" {
			fields, required = navigationInputFields(route.ID)
			description = "Run the explicitly approved native navigation menu operation " + route.ID + ". Requires the current site-wide operator grant."
		}
		if definition.Domain == "forms" {
			fields, required = formSubmissionFields(route.ID)
			description = "Read private form submissions with the exact approved operation and current forms capability. Account and credential language restrictions intersect before paging; a credential type restriction selects receipts for that type. Article restrictions are not supported. Detail fields obey current field visibility. This does not create drafts or disclose notification recipients."
			if route.ID == "createDraftFromFormSubmission" {
				fields, required = formPromotionFields()
				description = "Create one private draft from a submitted receipt with exact consent and current forms and content capabilities. Locale and type restrictions apply; article restrictions are not supported. While the receipt link exists, repeating the same receipt returns its linked content ID without rewriting it. Permanent purge clears the link; inspect the receipt before retrying uncertain outcomes. No publishing or notification settings access is granted."
			}
		}
		if definition.Domain == "media" {
			fields, required = mediaInputFields(route.ID)
			description = "Read private media metadata using the explicitly approved operator operation " + route.ID + "."
		}
		if route.ID == "listMediaSelections" || route.ID == "mediaSelectionSummaries" {
			fields, required = mediaSelectionFields(route.ID)
			description = "Read editor-shared media picker metadata with current draft-read permission; site operators also see private versions. Key selectors are not supported."
		}
		if route.ID == "getMediaTexts" {
			fields, required = mediaTextsReadFields()
			description = "Read one immutable version's library alt text and caption for a requested language. Requires current draft-reading permission and editor-shared media, or a site operator for private media. These global library defaults cannot carry language, type or article key selectors. Returns data and its strong ETag, without granting writes or downloads."
		}
		if route.ID == "setMediaTexts" {
			fields, required = mediaTextsFields()
			description = "Replace one version's localized alt text and caption using its current strong ETag. Requires a site-wide operator and exact permission. Check current texts before retrying an uncertain outcome."
		}
		if route.ID == "setImageDescription" || route.ID == "saveMediaRights" {
			fields, required = mediaMetadataWriteFields(route.ID)
			description = "Change one immutable media version's library metadata with the exact site-wide operator grant and strong current metadata ETag. Grants no download or media sharing permission."
		}
		if definition.Domain == "discussion" {
			fields, required = discussionInputFields(route.ID)
			description = "Run the explicitly approved native discussion operation " + route.ID + "."
			if route.ID == "moderateDiscussion" {
				description += " Approving a comment can make it public on eligible published content."
			}
		}
		if definition.Domain == "settings" {
			fields, required = generalSettingsInputFields(route.ID)
			description = "Run the explicitly approved General date-convention operation " + route.ID + ". Requires a live site-wide operator. Administration email is excluded and cannot be changed."
		}
		if route.ID == "getConsentSettings" || route.ID == "setConsentSettings" || route.ID == "getConsentPolicies" || route.ID == "getConsentReceipts" {
			fields, required = consentInputFields(route.ID)
			description = "Use the explicitly approved consent settings or bounded history operation. Requires a current site-wide operator; no account or credential selectors are permitted."
		}
		if route.ID == "getReadingSettings" || route.ID == "setReadingSettings" || route.ID == "listReadingTargets" {
			fields, required = readingInputFields(route.ID)
			description = "Run the explicitly approved host-bound Reading settings operation " + route.ID + ". Requires a current site-wide operator. The publication host is server-bound. Replace default_locale and locales; omitted content_id selects the locale archive. Omitted posts_page_id, branding and feed/page conventions preserve their saved values; posts_page_id:null clears that assignment."
		}
		if route.ID == "listReadingTargets" {
			description = "Find current public Reading page targets on the configured host and canonical locale. Requires an explicitly approved live site-wide operator operation. kind=posts-page restricts to exact core/page; content_id cannot combine with q or after."
		}
		if route.ID == "getMeasurementSettings" || route.ID == "setMeasurementSettings" {
			fields, required = measurementInputFields(route.ID)
			description = "Read or change the site GA4 destination using the exact approved operation and current site-wide operator authority. Writes require the current strong ETag and atomically update the consent policy. Enabling measurement does not grant visitor consent. Read current state before retrying an unknown write outcome."
		}
		if route.ID == "getSearchSettings" || route.ID == "setSearchSettings" {
			fields, required = searchSettingsInputFields(route.ID)
			description = "Run the explicitly approved host-bound Search settings operation " + route.ID + ". Requires the owner's current site-wide operator grant. Read includes approved model fingerprint and current per-language index readiness, without inference. Writes select only a mode and the provisioned profile fingerprint; deployment origins, credentials and model configuration cannot be supplied."
		}
		if route.ID == "listLayouts" {
			fields = map[string]any{}
			required = nil
			description = "List active-theme article layout keys and labels under current editorial authority."
		}
		if (definition.Domain == "schemas" || definition.Domain == "modules") && definition.ScopeKind == "editorial" && route.ID != "listLayouts" {
			fields, required = schemaInputFields(route.ID)
			description = "Read explicitly approved native editorial type and schema metadata with the current owner and credential restrictions."
		}

		if definition.Domain == "schemas" && definition.ScopeKind == "site" {
			fields, required = schemaConfigurationFields(route.ID)
			description = "Read private operator configuration for the exact type or field group. Requires the current unrestricted operator and no credential selectors. Definitions include configured defaults and instructions; no saved field editions or schema mutations are exposed."
		}
		if route.ID == "listTranslations" {
			fields, required = translationInputFields()
			description = "List readable translations of the specified source using current account and credential restrictions."
		}
		if definition.Domain == "taxonomy" {
			fields, required = taxonomyWriteFields(route.ID)
			description = "Create or update a taxonomy term with the exact site-wide operator grant. Updates require the full current localization and parent snapshot. Inspect terms before retrying uncertain writes."
			if route.ID == "deleteTaxonomyTerm" {
				description = "Delete a term localization with the exact site-wide operator grant and full current snapshot. This rewrites and may republish articles and update schedules and menus in multiple transactions. Partial progress and uncertain outcomes require inspection before retrying."
			}
		}
		if definition.Domain == "diagnostics" {
			fields, required = map[string]any{}, nil
			description = "Read the exact approved native operational report. Requires a current unrestricted site operator and no credential selectors. Crawler readiness is configured public discovery information, not a publication audit or external probe. Takes no arguments and does not fetch public URLs."
		}
		if definition.Domain == "redirects" {
			fields, required = redirectReadFields(route.ID)
			description = "Read the configured host redirect inventory with the exact approved operation. Requires a current unrestricted site operator and rejects credential locale, type and article selectors. Grants no redirect changes. Prefix enabled reports this server configuration."
		}
		if definition.Domain == "taxonomy" && definition.Effect == "read" {
			fields, required = taxonomyInspectionFields(route.ID)
			description = "Inspect the explicitly approved term usage, translations or historical aliases. Requires an unrestricted site operator and grants no mutation. Key language, type and article restrictions are not supported. Counts are advisory; refresh the current term before deletion."
		}
		if route.ID == "listTaxonomyTerms" {
			fields, required = taxonomyInputFields()
			description = "List taxonomy terms in an allowed locale. Article and type restrictions are not supported; counts require an unrestricted site operator."
		}
		if definition.Domain == "content" && definition.ScopeKind == "editorial" && route.ID != "listTaxonomyTerms" {
			fields, required = contentCollectionFields(route.ID)
			description = "Read the explicitly approved native editorial collection " + route.ID + ". Current owner rights and credential locale/type/article restrictions intersect on every call. Viewing Trash or redirect destinations additionally requires native publication rights; this operation grants no publication or mutation."
		}
		if definition.Domain == "reviews" {
			fields, required = reviewInputFields(route.ID)
			description = "Run only the explicitly approved native article review operation. Native reviewer identity and publication roles still apply. Decisions never publish; uncertain writes must be checked before retrying."
		}
		if route.ID == "getSchedule" || route.ID == "schedule" || route.ID == "cancelSchedule" {
			fields, required = scheduleInputFields(route.ID)
			description = "Use the explicitly approved native publication schedule operation. Read the schedule before retrying an uncertain write."
		}
		if route.ID == "trashArticle" || route.ID == "restoreTrashedArticle" {
			fields, required = lifecycleInputFields()
			description = "Move an article to or from Trash using its current strong ETag and the actual consenting publisher. Trash withdraws publication, cancels schedules and revokes previews; restore only reopens a draft. Check current state before retrying an unknown result. No purge or implicit publication."
		}
		if route.ID == "publish" || route.ID == "unpublish" {
			fields, required = publicationInputFields(route.ID)
			description = "Change article publication through the explicitly approved native operation. Check the article before retrying an uncertain result."
		}
		if route.ID == "createDraft" {
			fields, required = draftCreationInputFields()
			description = "Create a new unpublished draft using native type, locale, field and reference rules. Requires exact creation permission and current edit access. No caller-selected identity or publishing. Non-idempotent: after an uncertain response, inspect the article list before creating again."
		}
		if route.ID == "convertHTMLFragment" {
			fields, required = htmlConversionFields()
			description = "Convert an HTML fragment into a native pressprout.blocks body without saving anything. Requires the content capability. Paragraphs, headings h2 to h6, lists, quotations and mapped images become blocks; images lists every image with its alt text and caption, and dropped lists every left-out element, attribute, link or comment with the block index where it stood. Call once without images to list them, then again with images mapped to editor-shared versions. Save the body with createDraft or a draft save. Each call assigns new block IDs."
		}
		if route.ID == "createTranslation" {
			fields, required = translationCreationFields()
			description = "Create another unpublished identity from the current source draft only. Requires this exact permission, source read and destination create/read rights, without locale/article selectors. Copies permitted copy_once/shared fields and source layout; never copies source body/title or selects private media. Hidden/restricted seeds and inaccessible references reject creation. Retained-source revisions and implicit history permission unions are unsupported. After an uncertain result, check readable translations before retrying."
		}
		if route.ID == "restoreRevision" {
			fields, required = revisionRestorationFields()
			description = "Restore one immutable retained revision as a new draft using the current strong item version. Requires exact restore permission and current draft read/edit rights. Preserves current protected fields and native historical reference/media retention without granting delivery rights. Never publishes or changes schedules. Check the current draft before retrying an unknown outcome."
		}
		if help := operationHelp[route.ID]; help != "" {
			description = help
		}
		schema := map[string]any{"type": "object", "additionalProperties": false, "properties": fields}
		if len(required) > 0 {
			schema["required"] = required
		}
		if storage.AgentNeedsApproval(route.ID) && !direct {
			description = "Ask for " + route.ID + ": this creates a request in the desk approval inbox with these exact arguments, and a person who holds the needed capability decides. Returns a pending request_id; check it with get_approval_request. " + description
		}
		catalog.AddTool(&mcp.Tool{Name: route.Tool, Description: description, InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: definition.Effect != "write", OpenWorldHint: new(route.ID == "deleteTaxonomyTerm" || route.ID == "trashArticle" || route.ID == "publish" || route.ID == "unpublish" || route.ID == "schedule" || route.ID == "cancelSchedule" || route.ID == "setSiteSEOSettings")}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if route.ID == "restoreRevision" {
				return s.restoreRevisionTool(ctx, remote, req)
			}
			if route.ID == "listAccountActivity" || route.ID == "listManagedUserGrantHistory" {
				return s.accountAuditTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "users" {
				return s.managedAccountTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "roles" {
				if definition.Effect == "write" {
					return s.roleWriteTool(ctx, remote, route.ID, req)
				}
				return s.roleDiscoveryTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "reviews" {
				return s.reviewTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "seo" {
				if definition.Effect == "write" {
					return s.seoWriteTool(ctx, remote, route.ID, req)
				}
				return s.seoReadTool(ctx, remote, route.ID, req)
			}
			if storage.AgentNeedsApproval(route.ID) && !direct {
				return s.requestApproval(ctx, remote, route.ID, req.Params.Arguments)
			}
			if route.ID == "getSchedule" || route.ID == "schedule" || route.ID == "cancelSchedule" {
				return s.scheduleTool(ctx, remote, route.ID, req)
			}
			if route.ID == "trashArticle" || route.ID == "restoreTrashedArticle" {
				return s.lifecycleTool(ctx, remote, route.ID, req)
			}
			if route.ID == "publish" || route.ID == "unpublish" {
				return s.publicationTool(ctx, remote, route.ID, req)
			}
			if route.ID == "createTranslation" {
				return s.createTranslationTool(ctx, remote, req)
			}
			if route.ID == "createDraft" {
				return s.createDraftTool(ctx, remote, req)
			}
			if route.ID == "convertHTMLFragment" {
				return s.convertHTMLTool(ctx, remote, req)
			}
			if route.ID == "getSearchSettings" || route.ID == "setSearchSettings" {
				return s.searchSettingsTool(ctx, remote, route.ID, req)
			}
			if route.ID == "listLayouts" {
				return s.layoutsTool(ctx, remote, req)
			}
			if (definition.Domain == "schemas" || definition.Domain == "modules") && definition.ScopeKind == "editorial" {
				return s.schemaTool(ctx, remote, route.ID, req)
			}
			if route.ID == "listTranslations" {
				return s.translationTool(ctx, remote, req)
			}
			if definition.Domain == "schemas" && definition.ScopeKind == "site" {
				return s.schemaConfigurationTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "diagnostics" {
				return s.diagnosticReadTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "redirects" {
				return s.redirectReadTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "taxonomy" && definition.Effect == "read" {
				return s.taxonomyInspectionTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "taxonomy" {
				return s.taxonomyWriteTool(ctx, remote, route.ID, req)
			}
			if route.ID == "listTaxonomyTerms" {
				return s.taxonomyTool(ctx, remote, req)
			}
			if definition.Domain == "content" && definition.ScopeKind == "editorial" {
				return s.contentCollectionTool(ctx, remote, route.ID, req)
			}
			if route.ID == "getReadingSettings" || route.ID == "setReadingSettings" || route.ID == "listReadingTargets" {
				return s.readingTool(ctx, remote, route.ID, req)
			}
			if route.ID == "getConsentSettings" || route.ID == "setConsentSettings" || route.ID == "getConsentPolicies" || route.ID == "getConsentReceipts" {
				return s.consentTool(ctx, remote, route.ID, req)
			}
			if route.ID == "getMeasurementSettings" || route.ID == "setMeasurementSettings" {
				return s.measurementTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "settings" {
				return s.generalSettingsTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "navigation" {
				return s.navigationTool(ctx, remote, route.ID, req)
			}
			if route.ID == "listMediaSelections" || route.ID == "mediaSelectionSummaries" {
				return s.mediaSelectionTool(ctx, remote, route.ID, req)
			}
			if route.ID == "getMediaTexts" {
				return s.mediaTextsReadTool(ctx, remote, req)
			}
			if route.ID == "setMediaTexts" {
				return s.mediaTextsWriteTool(ctx, remote, req)
			}
			if route.ID == "setImageDescription" || route.ID == "saveMediaRights" {
				return s.mediaMetadataWriteTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "forms" {
				if route.ID == "createDraftFromFormSubmission" {
					return s.formPromotionTool(ctx, remote, req)
				}
				return s.formSubmissionTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "media" {
				return s.mediaTool(ctx, remote, route.ID, req)
			}
			if definition.Domain == "discussion" {
				return s.discussionTool(ctx, remote, route.ID, req)
			}
			return s.analyticsTool(ctx, remote, route.ID, req)
		})
	}
	s.registerGardenTools(catalog, remote, grant)
	if profile.includesEditorial() {
		s.registerAgentTools(catalog, remote, operations, mediaAllowed, grant, modules)
		s.registerMediaWorkflowTools(catalog, remote, grant)
		s.registerEditorialExtraTools(catalog, remote, grant, modules)
		s.registerCampaignTools(catalog, remote, grant)
		if modules.On(builtinmodules.Discussion) && grant.Access.Site(storage.CapDiscussion) && grant.CanMutatePublic() {
			s.registerDiscussionSubmit(catalog, remote, r)
		}
		s.registerRedirectAnd404Tools(catalog, remote, grant, modules)
	} else {
		if !remote.personalKey() {
			s.registerApprovalLookupTool(catalog, remote)
		}
		if profile.includesOps() {
			s.registerBackupTools(catalog, remote)
			s.registerNotFoundReport(catalog, remote, grant, modules)
		}
	}
	if profile.includesBuilder() {
		s.registerSiteStructureTools(catalog, remote, grant, modules)
		s.registerSchemaAndDesignTools(catalog, remote, grant, direct)
		s.registerSiteConfigTools(catalog, remote, grant, modules)
	}
	if profile.includesOps() {
		s.registerOpsTools(catalog, remote, grant, modules, direct)
		s.registerModuleMCPTools(r.Context(), catalog, remote, grant)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "pressprout", Version: "1"}, &mcp.ServerOptions{Instructions: instructions + catalog.instructions(profile), PageSize: 250, Capabilities: statelessCapabilities()})
	s.attachObservability(server, "agent")
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			ctx = storage.WithIssuer(ctx, issuerAuth, grant.Access)
			result, err := next(ctx, method, request)
			if method != "tools/list" || err != nil {
				return result, err
			}
			current, err := s.callerOperations(ctx, remote)
			if err != nil || current != operations {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "the approved operations are unavailable"}
			}
			list, ok := result.(*mcp.ListToolsResult)
			if !ok {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "the approved operations are unavailable"}
			}
			list.Cacheable = mcp.Cacheable{CacheScope: "private", TTLMs: 0}
			return list, nil
		}
	})
	if profile == profileStart {
		catalog.start()
	}
	for _, item := range catalog.items {
		handle := item.handle
		if !remote.personalKey() {
			handle = forAgents(handle)
		}
		server.AddTool(item.tool, handle)
	}
	s.registerResources(server, remote, grant, modules)
	s.registerPrompts(server, grant, catalog.names, catalog.hiddenUse)
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: limit, DisableLocalhostProtection: true}).ServeHTTP(w, r)
}

func maxSiteRequest(operations machineops.Set) int64 {
	limit := int64(readingservice.BodyLimit + (64 << 10))
	if operations.Has("setConsentSettings") {
		limit = max(limit, consent.MaxPolicyBytes+(64<<10))
	}
	if operations.Has("createDraft") || operations.Has("createTranslation") {
		limit = max(limit, editorialservice.CreateBodyLimit+(64<<10))
	}
	if operations.Has("convertHTMLFragment") {
		limit = max(limit, importer.MaxHTMLFragmentRequestBytes+(64<<10))
	}
	if operations.Has("saveNavigationMenu") {
		limit = max(limit, navigationservice.InputLimit+(64<<10))
	}
	if operations.Has("setSiteSEOSettings") {
		limit = max(limit, seowriteservice.SettingsBodyLimit+(64<<10))
	}
	if operations.Has("setArticleSEOFocus") {
		limit = max(limit, seowriteservice.FocusBodyLimit+(64<<10))
	}
	return limit
}
