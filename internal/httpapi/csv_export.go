package httpapi

import (
	"encoding/csv"
	"io"
	"net/http"
	"os"
	"strconv"

	"github.com/RCooLeR/Pressprout/internal/downloads"
)

// Finish the export in a private file before sending any headers. This bounds
// memory and releases the database connection before a slow client reads it.
func writeCSVExport(w http.ResponseWriter, r *http.Request, name string, write func(*csv.Writer) error) {
	file, err := os.CreateTemp("", name+"-*.csv")
	if err != nil {
		failure(w, err)
		return
	}
	if err := os.Remove(file.Name()); err != nil {
		defer os.Remove(file.Name())
	}
	defer file.Close()
	rows := csv.NewWriter(file)
	rows.UseCRLF = true
	err = write(rows)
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
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(downloads.NewStreamWriter(w), file)
}
