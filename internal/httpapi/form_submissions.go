package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/formservice"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const formSubmissionsPath = "/api/v1/form-submissions"

type formReceiptView = formservice.Receipt

func (a *API) registerFormSubmissions() {
	a.mux.HandleFunc("GET "+formSubmissionsPath, a.formReview(a.listFormSubmissions))
	a.mux.HandleFunc("GET "+formSubmissionsPath+".csv", a.formReview(a.exportFormSubmissionsCSV))
	a.mux.HandleFunc("GET "+formSubmissionsPath+"/{key}/{id}", a.formReview(a.getFormSubmission))
	a.mux.HandleFunc("POST "+formSubmissionsPath+"/{key}/{id}/draft", a.formReview(a.promoteFormSubmission))
}

func canReviewForms(p access.Principal) bool {
	return p.Allows(access.Forms, p.Locale)
}

func (a *API) formReview(next authenticated) http.HandlerFunc {
	handler := a.auth(func(w http.ResponseWriter, r *http.Request, p access.Principal) {
		if !canReviewForms(p) {
			formReviewFailure(w, storage.ErrForbidden)
			return
		}
		next(w, r, p)
	})
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		handler(w, r)
	}
}

func formReviewFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, storage.ErrForbidden) {
		problem(w, http.StatusForbidden, "forbidden", "This account cannot perform this action on form submissions.")
		return
	}
	failure(w, err)
}

func parseFormReceiptTarget(key, value string) (uuid.UUID, bool) {
	return formservice.ParseTarget(key, value)
}
func formReceiptValue(value storage.FieldValue) any { return formservice.Value(value) }
func (a *API) listFormSubmissions(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionFormSubmission(w, r, p, "listFormSubmissions")
}
func (a *API) getFormSubmission(w http.ResponseWriter, r *http.Request, p access.Principal) {
	a.sessionFormSubmission(w, r, p, "getFormSubmission")
}

func (a *API) promoteFormSubmission(w http.ResponseWriter, r *http.Request, p access.Principal) {
	authority, ok := a.draftAuthority(w, r, p)
	if ok {
		a.authorityFormPromotion(w, r, storage.OperationAuthority(authority))
	}
}
