package httpapi

import (
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/RCooLeR/Pressprout/internal/downloads"
)

const maxCSVExportBytes int64 = 64 << 20

var errCSVExportTooLarge = errors.New("CSV export exceeds maximum size")

type boundedCSVWriter struct {
	w       io.Writer
	written int64
	limit   int64
}

func (b *boundedCSVWriter) Write(p []byte) (int, error) {
	if b.written+int64(len(p)) > b.limit {
		return 0, errCSVExportTooLarge
	}
	n, err := b.w.Write(p)
	b.written += int64(n)
	return n, err
}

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
	rows := csv.NewWriter(&boundedCSVWriter{w: file, limit: maxCSVExportBytes})
	rows.UseCRLF = true
	err = write(rows)
	rows.Flush()
	if err == nil {
		err = rows.Error()
	}
	if errors.Is(err, errCSVExportTooLarge) {
		problem(w, http.StatusRequestEntityTooLarge, "export-too-large", "This export exceeds the 64 MiB CSV limit. Narrow the filters and try again.")
		return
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
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(downloads.NewStreamWriter(w), file)
}
