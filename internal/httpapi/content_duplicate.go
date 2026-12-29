package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/editorialservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// duplicateArticle creates a new unpublished draft in a fresh translation group
// copied from an existing article's latest draft revision. Block and custom-field
// row identities are regenerated; routes, redirects, schedules, passwords,
// comments and reviews are never copied.
func (a *API) duplicateArticle(w http.ResponseWriter, r *http.Request, p access.Principal) {
	status, ok := a.target(w, r, p)
	if !ok {
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	opAuth := storage.OperationAuthority(authority)
	if err := a.store.CheckDraftCreationAuthority(r.Context(), opAuth); err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	var override struct {
		Title string `json:"title"`
		Slug  string `json:"slug"`
	}
	if r.ContentLength != 0 {
		if !decode(w, r, &override, 8<<10) {
			return
		}
	}
	snap, err := a.store.GetRevision(r.Context(), status.ContentID, status.TypeID, status.DraftRevision)
	if err != nil {
		failure(w, err)
		return
	}
	title := strings.TrimSpace(override.Title)
	if title == "" {
		base := strings.TrimSpace(snap.Title)
		if base == "" {
			title = "Untitled (Copy)"
		} else {
			title = appendBoundedUTF8(base, " (Copy)", 1024)
		}
	}
	slug := strings.TrimSpace(override.Slug)
	if slug == "" && strings.TrimSpace(snap.Slug) != "" {
		slug = appendBoundedUTF8(strings.TrimSpace(snap.Slug), "-copy", 512)
	}
	values, rowMap := cloneFieldValues(snap.Values)
	body := cloneArticleBody(snap.Body, rowMap)

	var overrides map[string]*int64
	if len(snap.ModuleOverrides) > 0 {
		overrides = make(map[string]*int64, len(snap.ModuleOverrides))
		for k, v := range snap.ModuleOverrides {
			val := v
			overrides[k] = &val
		}
	}
	var featured content.FeaturedImageInput
	if snap.FeaturedImageVersionID != nil && *snap.FeaturedImageVersionID != uuid.Nil {
		id := *snap.FeaturedImageVersionID
		featured = content.FeaturedImageInput{VersionID: &id}
	}
	var layoutKey *string
	if snap.LayoutKey != "" {
		lk := snap.LayoutKey
		layoutKey = &lk
	}
	createIn := editorialservice.CreateDraft{
		Draft: editorialservice.Draft{
			DraftFields: editorialservice.DraftFields{
				Title:           title,
				Slug:            slug,
				Body:            body,
				Values:          values,
				TermIDs:         snap.TermIDs,
				FeaturedImage:   featured,
				ModuleOverrides: overrides,
			},
			LayoutKey: layoutKey,
		},
		GardenID: status.GardenID,
		TypeID:   status.TypeID,
		Locale:   status.Locale,
	}
	service := a.editorialService()
	result, err := service.Create(r.Context(), opAuth, createIn)
	if errors.Is(err, editorialservice.ErrInvalidLayout) {
		createIn.LayoutKey = nil
		result, err = service.Create(r.Context(), opAuth, createIn)
	}
	if err != nil {
		draftCreationFailure(w, err)
		return
	}
	a.releaseCreatedDraft(w, r, service, result)
}

func appendBoundedUTF8(base, suffix string, maxBytes int) string {
	if len(base)+len(suffix) <= maxBytes {
		return base + suffix
	}
	limit := max(0, maxBytes-len(suffix))
	cut := 0
	for i := range base {
		if i > limit {
			break
		}
		cut = i
	}
	if cut == 0 && len(base) > 0 && limit > 0 {
		for cut < len(base) && cut < limit {
			_, size := utf8.DecodeRuneInString(base[cut:])
			if cut+size > limit {
				break
			}
			cut += size
		}
	}
	return strings.TrimSpace(base[:cut]) + suffix
}

func cloneFieldValues(src []storage.FieldValue) ([]storage.FieldValue, map[string]string) {
	if len(src) == 0 {
		return nil, nil
	}
	idMap := make(map[uuid.UUID]uuid.UUID, len(src))
	rowMap := make(map[uuid.UUID]uuid.UUID)
	for _, v := range src {
		if v.ID != uuid.Nil {
			idMap[v.ID] = uuid.New()
		}
		if v.RowID != nil && *v.RowID != uuid.Nil {
			if _, ok := rowMap[*v.RowID]; !ok {
				rowMap[*v.RowID] = uuid.New()
			}
		}
	}
	out := make([]storage.FieldValue, len(src))
	for i, v := range src {
		copyVal := v
		if mapped, ok := idMap[v.ID]; ok {
			copyVal.ID = mapped
		}
		if v.ParentID != nil {
			if mapped, ok := idMap[*v.ParentID]; ok {
				p := mapped
				copyVal.ParentID = &p
			} else {
				p := *v.ParentID
				copyVal.ParentID = &p
			}
		}
		if v.RowID != nil {
			if mapped, ok := rowMap[*v.RowID]; ok {
				r := mapped
				copyVal.RowID = &r
			} else {
				r := *v.RowID
				copyVal.RowID = &r
			}
		}
		out[i] = copyVal
	}
	strRowMap := make(map[string]string, len(rowMap))
	for oldID, newID := range rowMap {
		strRowMap[strings.ToLower(oldID.String())] = newID.String()
	}
	return out, strRowMap
}

func cloneArticleBody(raw json.RawMessage, rowMap map[string]string) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return editorialservice.EmptyBody
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return raw
	}
	blockMap := map[string]string{}
	var remapBlock func(node any)
	remapBlock = func(node any) {
		switch v := node.(type) {
		case []any:
			for _, elem := range v {
				remapBlock(elem)
			}
		case map[string]any:
			if idStr, ok := v["id"].(string); ok && idStr != "" {
				fresh := uuid.NewString()
				blockMap[strings.ToLower(idStr)] = fresh
				v["id"] = fresh
			}
			if rowStr, ok := v["row_id"].(string); ok && rowStr != "" {
				if mapped, exists := rowMap[strings.ToLower(rowStr)]; exists {
					v["row_id"] = mapped
				}
			}
			if children, ok := v["blocks"]; ok {
				remapBlock(children)
			}
			if items, ok := v["items"]; ok {
				remapBlock(items)
			}
			if columns, ok := v["columns"]; ok {
				remapBlock(columns)
			}
		}
	}
	if obj, ok := doc.(map[string]any); ok {
		if blocks, hasBlocks := obj["blocks"]; hasBlocks {
			remapBlock(blocks)
		}
		if design, ok := obj["design"].(map[string]any); ok && len(design) > 0 {
			nextDesign := make(map[string]any, len(design))
			for key, val := range design {
				lk := strings.ToLower(key)
				if mapped, exists := blockMap[lk]; exists {
					nextDesign[strings.ToLower(mapped)] = val
				} else if mapped, exists := rowMap[lk]; exists {
					nextDesign[strings.ToLower(mapped)] = val
				} else {
					nextDesign[key] = val
				}
			}
			obj["design"] = nextDesign
		}
	} else if arr, ok := doc.([]any); ok {
		remapBlock(arr)
	}
	encoded, err := json.Marshal(doc)
	if err != nil {
		return raw
	}
	return encoded
}
