package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// exportAccount uses the session cookie as the sole subject selector. The
// identity service reads live authorization and export data in one snapshot.
func (a *API) exportAccount(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(a.cookie)
	if err != nil {
		failure(w, access.ErrCredentials)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 {
		problem(w, http.StatusBadRequest, "account-export", "This download accepts no parameters or request body.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	headers := func() {
		w.Header().Set("Content-Disposition", `attachment; filename="pressprout-account.json"`)
		w.Header().Set("Content-Type", "application/json")
	}
	var profile []byte
	var body *bufio.Writer
	err = a.identity.VisitAccountExport(ctx, a.siteID, cookie.Value, func(account storage.AccountExport, quotas iter.Seq2[storage.AccountDownloadQuotaExport, error]) error {
		if r.Method == http.MethodHead {
			return nil
		}
		var err error
		profile, err = json.Marshal(account)
		if err != nil {
			return err
		}
		for quota, err := range quotas {
			if err != nil {
				return err
			}
			if body == nil {
				headers()
				body = bufio.NewWriter(w)
				// The bounded profile is a JSON object. Extend it with the optional
				// usage array only after the cursor returns its first complete row.
				body.Write(profile[:len(profile)-1])
				body.WriteString(`,"download_quotas":[`)
			} else {
				body.WriteByte(',')
			}
			raw, err := json.Marshal(quota)
			if err != nil {
				return err
			}
			if _, err := body.Write(raw); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		// A truncated attachment must be retried. Appending a problem or closing
		// the JSON array would let a partial account export appear complete.
		if body != nil {
			panic(http.ErrAbortHandler)
		}
		failure(w, err)
		return
	}
	if body == nil {
		headers()
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			if _, err := w.Write(append(profile, '\n')); err != nil {
				panic(http.ErrAbortHandler)
			}
		}
		return
	}
	body.WriteString("]}\n")
	if err := body.Flush(); err != nil {
		panic(http.ErrAbortHandler)
	}
}
