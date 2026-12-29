package remotemcp

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (s *Server) downloadDetail(ctx context.Context, id uuid.UUID) (*mcp.CallToolResult, error) {
	detail, err := s.Store.DownloadPackage(ctx, s.Site, id)
	if err != nil {
		return toolFailure("Download package not found. Check list_download_packages before retrying a write."), nil
	}
	out := struct {
		storage.DownloadPackageDetail
		PublicURL string `json:"public_url,omitempty"`
	}{DownloadPackageDetail: detail}
	if detail.PublicVersionID != nil && !detail.PublicationUnavailable && s.PublicOrigin != nil {
		out.PublicURL = s.PublicOrigin.JoinPath(downloads.PublicPath(id)).String()
	}
	return jsonResult(out)
}

const downloadsForbidden = "There is no such download, or your account does not manage the downloads of its garden."

// managesDownload tells whether the caller manages downloads in the garden of a package.
func (s *Server) managesDownload(ctx context.Context, live callerGrant, pack uuid.UUID) bool {
	garden, err := s.Store.DownloadPackageGarden(ctx, s.Site, pack)
	return err == nil && live.Access.Place(storage.CapDownloads, storage.PlaceIn(garden))
}

func (s *Server) registerDownloadEdits(server toolRegistrar, c caller, grant callerGrant) {
	if !grant.CanMutatePublic() {
		return
	}
	write := &mcp.ToolAnnotations{OpenWorldHint: new(false)}
	id := map[string]any{"type": "string", "format": "uuid"}
	maxFiles := max(storage.MaxDownloadPackageFiles, s.limits().MaxDownloadPackageFiles)
	ids := func(minimum int) map[string]any {
		return map[string]any{"type": "array", "minItems": minimum, "maxItems": maxFiles, "uniqueItems": true, "items": id}
	}
	count := map[string]any{"type": "integer", "minimum": 0}
	// The live rights of the caller, when it may still change downloads somewhere.
	writer := func(ctx context.Context) (callerGrant, bool) {
		live, err := s.readCallerGrant(ctx, c)
		return live, err == nil && live.Access.AnyPlace(storage.CapDownloads) && live.CanMutatePublic() && s.Store.ModuleOn(ctx, builtinmodules.Downloads)
	}
	allowed := func(ctx context.Context, pack uuid.UUID) bool {
		live, ok := writer(ctx)
		return ok && s.managesDownload(ctx, live, pack)
	}
	if grant.Access.Place(storage.CapMedia, storage.WholeSite) && s.PrivateFilesDir != "" {
		server.AddTool(&mcp.Tool{
			Name: "create_download_bundle", Description: "Combine two or more uploaded version_ids with distinct filenames into a new private ZIP. Returns a version_id usable in a package or read_media_file.",
			InputSchema: objectSchema(map[string]any{"name": map[string]any{"type": "string", "description": "A filename ending in .zip"}, "version_ids": ids(2)}, "name", "version_ids"), Annotations: write,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			in, ok := decodeTool[struct {
				Name     string      `json:"name"`
				Versions []uuid.UUID `json:"version_ids"`
			}](req.Params.Arguments, max(8192, s.limits().MaxDownloadPackageFiles*64+4096))
			if !ok || !validFileName(in.Name) {
				return toolFailure("Provide a .zip name and a list of version_ids."), nil
			}
			if live, ok := writer(ctx); !ok || !live.Access.Place(storage.CapMedia, storage.WholeSite) {
				return toolFailure("Creating a bundle requires downloads and media access."), nil
			}
			file, err := downloads.CreateBundle(ctx, s.PrivateFilesDir, s.Store, s.Site, in.Name, in.Versions, s.DownloadMirror)
			if err != nil {
				return toolFailure("Could not create ZIP. Check the .zip name, file availability, total size and distinct filenames."), nil
			}
			return jsonResult(file)
		})
	}
	server.AddTool(&mcp.Tool{
		Name: "create_download_package", Description: "Create a private download package from upload_media version IDs. Optional content_id binds it to a current public article. Omit terms and limits for a package intended for set_public_download.",
		InputSchema: objectSchema(map[string]any{
			"label": map[string]any{"type": "string", "maxLength": 255}, "version_ids": ids(1), "terms": map[string]any{"type": "string"},
			"quota": count, "download_limit": count, "account_download_limit": count, "expires_at": map[string]any{"type": "string", "format": "date-time"}, "content_id": id,
			"garden_id": map[string]any{"type": "string", "format": "uuid", "description": "Garden of the package. Defaults to that of the page or the files."},
		}, "label", "version_ids"), Annotations: write,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in, ok := decodeTool[struct {
			Label        string      `json:"label"`
			Versions     []uuid.UUID `json:"version_ids"`
			Terms        string      `json:"terms"`
			Quota        int64       `json:"quota"`
			Limit        int64       `json:"download_limit"`
			AccountLimit int64       `json:"account_download_limit"`
			ExpiresAt    *time.Time  `json:"expires_at"`
			ContentID    uuid.UUID   `json:"content_id"`
			GardenID     uuid.UUID   `json:"garden_id"`
		}](req.Params.Arguments, max(6*storage.MaxDownloadTermsBytes+(16<<10), 6*storage.MaxDownloadTermsBytes+s.limits().MaxDownloadPackageFiles*64+4096))
		if !ok || len(in.Versions) == 0 || in.Label == "" || (in.ExpiresAt != nil && in.ExpiresAt.IsZero()) {
			return toolFailure("Provide label and version_ids. Omit expires_at or use a future RFC 3339 time."), nil
		}
		live, ok := writer(ctx)
		if !ok {
			return toolFailure(downloadsForbidden), nil
		}
		input := storage.DownloadPackageInput{SiteID: s.Site, Label: in.Label, Versions: in.Versions, Terms: in.Terms, Quota: in.Quota, DownloadLimit: in.Limit, AccountDownloadLimit: in.AccountLimit, ContentID: in.ContentID, GardenID: in.GardenID}
		if in.ExpiresAt != nil {
			input.ExpiresAt = *in.ExpiresAt
		}
		garden, err := s.Store.DownloadGardenFor(ctx, input)
		if reason := storage.RefusalReason(err); reason != "" {
			return toolFailure(reason), nil
		}
		if err != nil || !live.Access.Place(storage.CapDownloads, storage.PlaceIn(garden)) {
			return toolFailure("The files or the page are unavailable, or belong to a garden whose downloads your account does not manage."), nil
		}
		input.GardenID = garden
		pack, err := s.Store.CreateDownloadPackage(ctx, input)
		if err != nil {
			return toolFailure("Could not create package. Check distinct file versions, terms, limits, expiry and any bound publication. Check list_download_packages before retrying."), nil
		}
		return s.downloadDetail(ctx, pack)
	})
	server.AddTool(&mcp.Tool{
		Name: "add_download_file", Description: "Attach an uploaded version to an active package. Keeps its existing public selection.",
		InputSchema: objectSchema(map[string]any{"package_id": id, "version_id": id}, "package_id", "version_id"), Annotations: write,
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in, ok := decodeTool[struct {
			PackageID uuid.UUID `json:"package_id"`
			VersionID uuid.UUID `json:"version_id"`
		}](req.Params.Arguments, 1024)
		if !ok || in.PackageID == uuid.Nil || in.VersionID == uuid.Nil {
			return toolFailure("Provide package_id and version_id."), nil
		}
		if !allowed(ctx, in.PackageID) {
			return toolFailure(downloadsForbidden), nil
		}
		if err := s.Store.AddDownloadPackageFile(ctx, s.Site, in.PackageID, in.VersionID); err != nil {
			if reason := storage.RefusalReason(err); reason != "" {
				return toolFailure(reason), nil
			}
			return toolFailure("Could not attach this version. Check the active package, file and package size with get_download_package."), nil
		}
		return s.downloadDetail(ctx, in.PackageID)
	})
	server.AddTool(&mcp.Tool{
		Name: "set_public_download", Description: "Publish one attached version of an unrestricted package at a stable public URL, or withdraw it with withdraw=true. Use the latest revision from get_download_package as expected_revision.",
		InputSchema: objectSchema(map[string]any{
			"package_id": id, "version_id": id, "withdraw": map[string]any{"type": "boolean"}, "expected_revision": map[string]any{"type": "integer", "minimum": 1},
		}, "package_id", "expected_revision"), Annotations: &mcp.ToolAnnotations{OpenWorldHint: new(true)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in, ok := decodeTool[struct {
			PackageID uuid.UUID `json:"package_id"`
			VersionID uuid.UUID `json:"version_id"`
			Withdraw  bool      `json:"withdraw"`
			Revision  int64     `json:"expected_revision"`
		}](req.Params.Arguments, 1024)
		if !ok || in.PackageID == uuid.Nil || in.Revision < 1 || in.Withdraw != (in.VersionID == uuid.Nil) {
			return toolFailure("Provide package_id, expected_revision and either version_id or withdraw=true."), nil
		}
		if !allowed(ctx, in.PackageID) {
			return toolFailure(downloadsForbidden), nil
		}
		if !in.Withdraw && s.PrivateFilesDir == "" {
			return toolFailure("Configure private file storage before publishing."), nil
		}
		err := s.Store.SetPublicDownload(ctx, s.Site, in.PackageID, in.VersionID, in.Revision)
		switch {
		case errors.Is(err, storage.ErrConflict):
			return toolFailure("The package changed. Reload get_download_package before editing."), nil
		case errors.Is(err, storage.ErrDownloadRestricted):
			return toolFailure("Public files require a package without quotas, terms or a password."), nil
		case err != nil:
			return toolFailure("Could not change the public link. Check the package status and attached versions."), nil
		}
		return s.downloadDetail(ctx, in.PackageID)
	})
}
