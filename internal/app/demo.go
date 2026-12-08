package app

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"path"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// These fixed public fixture identities keep repeated demo runs on the same site.
var demoType = storage.TypeDefinition{
	SiteID:    uuid.MustParse("019ac000-0000-7000-8000-000000000001"),
	TypeID:    uuid.MustParse("019ac000-0000-7000-8000-000000000002"),
	Namespace: "demo", Key: "resource", Label: "Resource",
}

var demoPage = template.Must(template.New("resource").Parse(`<!doctype html>
<html lang="{{.Locale}}"><meta charset="utf-8"><title>{{.Title}}</title>
<main><h1>{{.Title}}</h1><p>{{.Path}} · revision {{.Revision}}</p></main></html>
`))

func runDemo(ctx context.Context, s *storage.Store, locale string, w io.Writer) error {
	if locale != "uk" && locale != "en" {
		return errors.New("demo locale must be en or uk")
	}
	if err := s.CheckSchema(ctx); err != nil {
		return err
	}
	if err := s.ProvisionType(ctx, demoType); err != nil {
		return err
	}
	actor := uuid.MustParse("019ac000-0000-7000-8000-000000000003")
	host := uuid.MustParse("019ac000-0000-7000-8000-000000000004")
	// The demo host serves English at / and Ukrainian below /uk/.
	if settings, err := s.ReadingSettings(ctx, demoType.SiteID, host); err != nil {
		return err
	} else if settings.Version == 0 {
		settings.DefaultLocale, settings.Locales = "en", []storage.HomepageLocale{{Locale: "en"}, {Locale: "uk"}}
		if _, err := s.SetReadingSettings(ctx, demoType.SiteID, host, 0, settings); err != nil && !errors.Is(err, storage.ErrConflict) {
			return err
		}
	}
	var group uuid.UUID
	var selected storage.PublishedItem
	for _, item := range []struct{ locale, id, title, path, body string }{
		{"en", "019ac000-0000-7000-8000-000000000005", "Field guide", "/resources/field-guide",
			`{"format":"pressprout.blocks","version":1,"blocks":[
				{"id":"019ac000-0000-7000-8000-000000000011","type":"core.paragraph","version":1,"attrs":{"text":"Record the location and date of each observation."}}]}`},
		{"uk", "019ac000-0000-7000-8000-000000000006", "Польовий довідник", "/uk/resources/polovyi-dovidnyk",
			`{"format":"pressprout.blocks","version":1,"blocks":[
				{"id":"019ac000-0000-7000-8000-000000000012","type":"core.paragraph","version":1,"attrs":{"text":"Запишіть місце й дату кожного спостереження."}}]}`},
	} {
		id := uuid.MustParse(item.id)
		snapshot, err := s.GetRevision(ctx, id, demoType.TypeID, 1)
		if errors.Is(err, storage.ErrNotFound) {
			snapshot, err = s.CreateDraft(ctx, storage.CreateDraftInput{
				SiteID: demoType.SiteID, TypeID: demoType.TypeID, ContentID: id, OwnerID: actor, EditorID: actor,
				TranslationGroupID: group, Locale: item.locale, Title: item.title, Slug: path.Base(item.path), Body: json.RawMessage(item.body),
			})
			if err != nil {
				// Another invocation may have created the same deterministic item.
				concurrent, readErr := s.GetRevision(ctx, id, demoType.TypeID, 1)
				if readErr != nil {
					return err
				}
				snapshot = concurrent
				err = nil
			}
		}
		if err != nil {
			return err
		}
		group = snapshot.TranslationGroupID
		public, _, err := s.ResolvePublic(ctx, demoType.SiteID, host, item.path)
		if errors.Is(err, storage.ErrNotFound) {
			public, err = s.Publish(ctx, storage.PublishInput{
				PublicationChange: storage.PublicationChange{SiteID: demoType.SiteID, ContentID: id, ActorID: actor, ExpectedVersion: 1},
				HostID:            host, Revision: 1, Path: item.path, Visibility: "public",
			})
			if errors.Is(err, storage.ErrConflict) {
				public, _, err = s.ResolvePublic(ctx, demoType.SiteID, host, item.path)
			}
		}
		if err != nil {
			return err
		}
		if public.ContentID != id {
			return errors.New("demo route belongs to another item")
		}
		if item.locale == locale {
			selected = public
		}
	}
	return demoPage.Execute(w, selected)
}
