package analyticsservice

import "io"

// boundedWriter refuses a chunk before writing it when the encoded ceiling
// would be exceeded. It never retains more than the configured byte budget.
type boundedWriter struct {
	Writer    io.Writer
	Remaining int64
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.Remaining {
		return 0, ErrExportLimit
	}
	n, err := w.Writer.Write(p)
	w.Remaining -= int64(n)
	return n, err
}
