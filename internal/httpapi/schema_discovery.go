package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/RCooLeR/Pressprout/internal/schemaservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) authoritySchemaDiscovery(w http.ResponseWriter, r *http.Request, authority storage.OperationAuthority, op string) {
	if r.Method == http.MethodHead {
		w = editorialHeadWriter{w}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	ctx := r.Context()
	var body []byte
	var proof storage.SchemaReadAccess
	var err error
	switch op {
	case "listTypes":
		// Authenticate before reporting input details.
		if _, err = a.store.PrepareSchemaRead(ctx, authority, op, uuid.Nil); err != nil {
			editorialAuthorityFailure(w, err)
			return
		}
		var after uuid.UUID
		var limit int
		after, limit, err = schemaservice.ParsePage(r.URL.RawQuery)
		if native, ok := errors.AsType[*schemaservice.PageError](err); ok {
			problem(w, 400, native.Category, native.Detail)
			return
		}
		if err == nil {
			var result schemaservice.Result[schemaservice.Page]
			result, err = schemaservice.List(ctx, a.store, authority, after, limit)
			if err == nil {
				proof = result.Proof
				body, err = schemaservice.EncodeAndFence(ctx, a.store, result)
			}
		}
	case "typeSchema", "listEditorialModuleFields":
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		if op == "typeSchema" {
			view := r.URL.Query().Get("view")
			if view != "" && view != "full" && view != "summary" {
				if _, err = a.store.PrepareSchemaRead(ctx, authority, op, id); err != nil {
					editorialAuthorityFailure(w, err)
					return
				}
				problem(w, 400, "view", "Choose full or summary.")
				return
			}
			var result schemaservice.Result[schemaservice.Schema]
			result, err = schemaservice.Read(ctx, a.store, authority, id)
			if err == nil {
				proof = result.Proof
				if view == "summary" {
					summary := schemaservice.Result[schemaservice.TypeSchemaSummary]{
						Data:  schemaservice.Summarize(result.Data.TypeSchemaStatus),
						Proof: result.Proof,
					}
					body, err = schemaservice.EncodeAndFence(ctx, a.store, summary)
				} else {
					body, err = schemaservice.EncodeAndFence(ctx, a.store, result)
				}
				if err == nil {
					w.Header().Set("ETag", versionTag(result.Data.Version))
				}
			}
		} else {
			var result schemaservice.Result[schemaservice.ModulePage]
			result, err = schemaservice.Modules(ctx, a.store, authority, id)
			if err == nil {
				proof = result.Proof
				body, err = schemaservice.EncodeAndFence(ctx, a.store, result)
			}
		}
	default:
		err = storage.ErrEditorialCredentials
	}
	if err != nil {
		editorialAuthorityFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
	audit, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_ = a.store.NoteOperationRelease(audit, proof.Release)
}
