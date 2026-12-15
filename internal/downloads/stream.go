package downloads

import (
	"net/http"
	"time"
)

// streamIdleTimeout is how long a reader may accept no bytes. A player that
// has buffered enough, or is paused, stops reading; it asks for the next range
// when it needs more.
const streamIdleTimeout = time.Minute

// streamPieceBytes is how much one deadline covers.
const streamPieceBytes = 64 << 10

// NewStreamWriter returns a writer for a response that carries a large file.
// Each piece extends the connection's write deadline, so the response lasts as
// long as the reader makes progress. The server's fixed limit for a whole
// response would cut a large file on an ordinary connection.
func NewStreamWriter(w http.ResponseWriter) http.ResponseWriter {
	return newStreamWriter(w, streamIdleTimeout)
}

type streamWriter struct {
	http.ResponseWriter
	controller *http.ResponseController
	idle       time.Duration
}

func newStreamWriter(w http.ResponseWriter, idle time.Duration) streamWriter {
	return streamWriter{ResponseWriter: w, controller: http.NewResponseController(w), idle: idle}
}

func (w streamWriter) Write(p []byte) (written int, err error) {
	for {
		// Tests and unusual transports have no deadline to extend.
		_ = w.controller.SetWriteDeadline(time.Now().Add(w.idle))
		n, err := w.ResponseWriter.Write(p[:min(len(p), streamPieceBytes)])
		written += n
		p = p[n:]
		if err != nil || len(p) == 0 {
			return written, err
		}
	}
}
