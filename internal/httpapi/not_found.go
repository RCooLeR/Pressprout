package httpapi

import (
	"encoding/csv"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/access"
	"github.com/RCooLeR/Pressprout/internal/downloads"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

func (a *API) notFoundReport(w http.ResponseWriter, r *http.Request, p access.Principal) {
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.SEO, a.gardenPlace(hostID)) {
		problem(w, http.StatusForbidden, "forbidden", "The 404 report requires an operator grant.")
		return
	}
	setting, err := a.store.GetAnalyticsSetting(r.Context(), a.siteID)
	if err != nil {
		failure(w, err)
		return
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		offset, err = strconv.Atoi(raw)
		if err != nil {
			failure(w, storage.ErrInvalid)
			return
		}
	}
	items, err := a.store.NotFoundReportPage(r.Context(), a.siteID, hostID, 100, offset)
	if err != nil {
		failure(w, err)
		return
	}
	if items == nil {
		items = []storage.NotFoundHit{}
	}
	writeJSON(w, http.StatusOK, struct {
		Enabled bool                  `json:"enabled"`
		Items   []storage.NotFoundHit `json:"items"`
	}{Enabled: setting.NotFoundMonitor, Items: items})
}

func (a *API) notFoundReportCSV(w http.ResponseWriter, r *http.Request, p access.Principal) {
	hostID, ok := a.resolveGardenHost(w, r)
	if !ok {
		return
	}
	if !p.Access.Place(access.SEO, a.gardenPlace(hostID)) {
		problem(w, http.StatusForbidden, "forbidden", "The 404 report requires an operator grant.")
		return
	}
	if !a.notFoundExport.CompareAndSwap(false, true) {
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusServiceUnavailable, "export-busy", "A 404 report download is already in progress. Try again shortly.")
		return
	}
	defer a.notFoundExport.Store(false)

	// Finish the export before sending headers. A database or disk failure
	// returns a problem response, and a slow client holds no database rows.
	file, err := os.CreateTemp("", "pressprout-404-*.csv")
	if err != nil {
		failure(w, err)
		return
	}
	// Unlink on platforms that permit it while the descriptor is open.
	if err := os.Remove(file.Name()); err != nil {
		defer os.Remove(file.Name())
	}
	defer file.Close()

	rows := csv.NewWriter(file)
	rows.UseCRLF = true
	err = rows.Write([]string{"path", "hits", "last_seen"})
	if err == nil {
		err = a.store.VisitNotFoundReport(r.Context(), a.siteID, hostID, func(hit storage.NotFoundHit) error {
			return rows.Write([]string{hit.Path, strconv.FormatInt(hit.Hits, 10), hit.LastSeen.Format(time.RFC3339Nano)})
		})
	}
	rows.Flush()
	if err == nil {
		err = rows.Error()
	}
	if err != nil {
		failure(w, err)
		return
	}
	size, err := file.Seek(0, io.SeekCurrent)
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		failure(w, err)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="pressprout-404-report.csv"`)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(downloads.NewStreamWriter(w), file)
	}
}
