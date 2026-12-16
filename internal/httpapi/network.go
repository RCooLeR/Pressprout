package httpapi

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func sessionDigest(token string) ([sha256.Size]byte, error) {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != sha256.Size {
		return [sha256.Size]byte{}, access.ErrCredentials
	}
	return sha256.Sum256(raw), nil
}

// A site session alone cannot manage the network. Each storage write checks
// the same binding and session in its transaction, including after revocation.
func (a *API) networkAccess(w http.ResponseWriter, r *http.Request) ([sha256.Size]byte, bool) {
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return [sha256.Size]byte{}, false
	}
	digest, err := sessionDigest(cookie.Value)
	if err != nil {
		failure(w, err)
		return digest, false
	}
	allowed, err := a.store.NetworkDirectoryOperator(r.Context(), a.siteID, digest)
	if err != nil {
		failure(w, err)
		return digest, false
	}
	if !allowed {
		failure(w, storage.ErrForbidden)
	}
	return digest, allowed
}

func (a *API) listNetworkSites(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	session, ok := a.networkAccess(w, r)
	if !ok {
		return
	}
	params, err := url.ParseQuery(r.URL.RawQuery)
	limit := 25
	var after uuid.UUID
	if err == nil {
		for key, values := range params {
			if len(values) != 1 || values[0] == "" {
				err = storage.ErrInvalid
				break
			}
			switch key {
			case "after":
				after, err = uuid.Parse(values[0])
				if after == uuid.Nil || after.String() != values[0] {
					err = storage.ErrInvalid
				}
			case "limit":
				limit, err = strconv.Atoi(values[0])
			default:
				err = storage.ErrInvalid
			}
			if err != nil {
				break
			}
		}
	}
	if err != nil || limit < 1 || limit > 100 {
		problem(w, http.StatusBadRequest, "pagination", "Supply a valid site cursor and a limit from 1 to 100.")
		return
	}
	rows, err := a.store.NetworkSites(r.Context(), a.siteID, session, after, limit+1)
	if err != nil {
		failure(w, err)
		return
	}
	result := struct {
		Items []storage.NetworkSite `json:"items"`
		Next  string                `json:"next,omitempty"`
	}{Items: rows}
	if len(rows) > limit {
		result.Items, result.Next = rows[:limit], rows[limit-1].SiteID.String()
	}
	if result.Items == nil {
		result.Items = []storage.NetworkSite{}
	}
	writeJSON(w, http.StatusOK, result)
}

type networkSiteDetails struct {
	HostID       uuid.UUID `json:"host_id"`
	DisplayName  string    `json:"display_name"`
	PublicOrigin string    `json:"public_origin"`
	DeskOrigin   string    `json:"desk_origin"`
}

func (d networkSiteDetails) entry(site uuid.UUID) storage.NetworkSite {
	return storage.NetworkSite{SiteID: site, HostID: d.HostID, DisplayName: d.DisplayName,
		PublicOrigin: d.PublicOrigin, DeskOrigin: d.DeskOrigin}
}

func (a *API) addNetworkSite(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	session, ok := a.networkAccess(w, r)
	if !ok {
		return
	}
	var input struct {
		SiteID uuid.UUID `json:"site_id"`
		networkSiteDetails
	}
	if !decode(w, r, &input, 4<<10) {
		return
	}
	saved, err := a.store.AddNetworkSite(r.Context(), a.siteID, session, input.entry(input.SiteID))
	writeNetworkSite(w, saved, err)
}

func (a *API) updateNetworkSite(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	session, ok := a.networkAccess(w, r)
	if !ok {
		return
	}
	site, ok := pathID(w, r)
	if !ok {
		return
	}
	version, ok := requiredVersion(w, r, 1, "network site")
	if !ok {
		return
	}
	var input networkSiteDetails
	if !decode(w, r, &input, 4<<10) {
		return
	}
	saved, err := a.store.UpdateNetworkSite(r.Context(), a.siteID, session, version, input.entry(site))
	writeNetworkSite(w, saved, err)
}

func (a *API) activateNetworkSite(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	session, ok := a.networkAccess(w, r)
	if !ok {
		return
	}
	site, ok := pathID(w, r)
	if !ok {
		return
	}
	version, ok := requiredVersion(w, r, 1, "network site")
	if !ok {
		return
	}
	var input struct {
		HostID uuid.UUID `json:"host_id"`
	}
	if !decode(w, r, &input, 4<<10) {
		return
	}
	saved, err := a.store.ActivateNetworkSite(r.Context(), a.siteID, session, site, input.HostID, version)
	writeNetworkSite(w, saved, err)
}

func (a *API) removeNetworkSite(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	session, ok := a.networkAccess(w, r)
	if !ok {
		return
	}
	site, ok := pathID(w, r)
	if !ok {
		return
	}
	version, ok := requiredVersion(w, r, 1, "network site")
	if !ok {
		return
	}
	var input struct {
		HostID uuid.UUID `json:"host_id"`
	}
	if !decode(w, r, &input, 4<<10) {
		return
	}
	if err := a.store.RemoveNetworkSite(r.Context(), a.siteID, session, site, input.HostID, version); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) prepareNetworkSite(w http.ResponseWriter, r *http.Request, _ access.Principal) {
	session, ok := a.networkAccess(w, r)
	if !ok {
		return
	}
	// Only reserve identities and origin claims here. A separate local
	// command initializes the operator's selected destination database.
	var input struct {
		Key         string `json:"key"`
		DisplayName string `json:"display_name"`
		Public      string `json:"public_origin"`
		Desk        string `json:"desk_origin"`
	}
	if !decode(w, r, &input, 4<<10) {
		return
	}
	saved, err := a.store.PrepareNetworkSite(r.Context(), a.siteID, session, input.Key, input.DisplayName, input.Public, input.Desk)
	writeNetworkSite(w, saved, err)
}

func writeNetworkSite(w http.ResponseWriter, site storage.NetworkSite, err error) {
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("ETag", versionTag(site.Version))
	writeJSON(w, http.StatusOK, site)
}
