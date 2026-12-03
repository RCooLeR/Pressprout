package httpapi

import (
	"github.com/RCooLeR/kit/webauth/oauthserver"
	"github.com/google/uuid"
	"net/http"
	"pressprout/internal/access"
	"pressprout/internal/machineops"
	"pressprout/internal/storage"
)

func (a *API) remoteMCPSiteApprove(w http.ResponseWriter, r *http.Request, p access.Principal, pending storage.RemoteMCPPending, browser [32]byte) {
	var input struct {
		PendingID     uuid.UUID `json:"pending_id"`
		ReviewContext string    `json:"review_context"`
		Operations    []string  `json:"operations"`
	}
	if !decode(w, r, &input, machineops.MaxOperations*(machineops.MaxIDBytes+4)+(4<<10)) {
		return
	}
	if input.PendingID != pending.ID {
		problem(w, 409, "conflict", "The client request changed. Review it again.")
		return
	}
	session, valid := a.matchesRemoteReview(r, pending.ID, input.ReviewContext)
	if !valid {
		problem(w, 409, "conflict", "The account or client request changed. Review it again.")
		return
	}
	authority, ok := a.draftAuthority(w, r, p)
	if !ok {
		return
	}
	if authority.SessionDigest != session {
		problem(w, 409, "conflict", "The account or client request changed. Review it again.")
		return
	}
	code, digest, err := oauthserver.NewSecret(nil)
	if err != nil {
		failure(w, err)
		return
	}
	_, err = a.store.ApproveRemoteMCP(r.Context(), storage.RemoteMCPApproval{SiteID: a.siteID, PendingID: pending.ID, ActorID: p.UserID, SessionDigest: session, ExpectedEpoch: authority.ExpectedEpoch, BrowserDigest: browser, Configuration: a.remoteMCP.Protocol.Fingerprint(), Generation: a.remoteMCP.Generation, CodeDigest: digest, Operations: input.Operations})
	if err != nil {
		failure(w, err)
		return
	}
	redirect, err := a.remoteFlowRedirect(pending, code, false)
	if err != nil {
		failure(w, err)
		return
	}
	a.clearRemoteFlow(w)
	writeJSON(w, 200, map[string]string{"redirect": redirect})
}
