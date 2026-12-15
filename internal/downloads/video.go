package downloads

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/mp4"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

// PreparePublicVideo allows public playback of an original MP4 after reading
// from its headers that browsers can play it. A refusal wraps mp4.ErrUnsupported.
func PreparePublicVideo(ctx context.Context, dir string, store *storage.Store, siteID, versionID uuid.UUID) (storage.PublicVideo, error) {
	source, err := store.PrivateFileBlob(ctx, siteID, versionID)
	if err != nil {
		return storage.PublicVideo{}, err
	}
	if source.ContentType != mp4.MediaType {
		return storage.PublicVideo{}, storage.ErrInvalid
	}
	var info mp4.Info
	err = withBlob(dir, source, func(blob *os.File) error {
		info, err = mp4.Inspect(blob, source.Size)
		return err
	})
	if err != nil {
		return storage.PublicVideo{}, err
	}
	video := storage.PublicVideo{Width: info.Width, Height: info.Height, DurationMS: max(info.Duration.Milliseconds(), 1)}
	return video, store.SetPublicVideo(ctx, siteID, versionID, &video)
}

// SaveVideoCompanions replaces a video's poster and subtitles after checking
// that every subtitle file is complete WebVTT, and returns what it stored.
func SaveVideoCompanions(ctx context.Context, dir string, store *storage.Store, siteID, versionID uuid.UUID, companions storage.VideoCompanions) (storage.VideoCompanions, error) {
	companions, err := companions.Normalized()
	if err != nil {
		return storage.VideoCompanions{}, err
	}
	for _, track := range companions.Subtitles {
		source, err := store.PrivateFileBlob(ctx, siteID, track.VersionID)
		if errors.Is(err, storage.ErrNotFound) || err == nil && (source.ContentType != storage.SubtitlesMediaType || source.Size > maxSubtitleBytes) {
			return storage.VideoCompanions{}, storage.ErrVideoSubtitles
		}
		if err != nil {
			return storage.VideoCompanions{}, err
		}
		err = withBlob(dir, source, func(blob *os.File) error {
			raw, err := io.ReadAll(io.LimitReader(blob, maxSubtitleBytes))
			if err == nil && !validSubtitles(raw) {
				return storage.ErrVideoSubtitles
			}
			return err
		})
		if err != nil {
			return storage.VideoCompanions{}, err
		}
	}
	return companions, store.SetVideoCompanions(ctx, siteID, versionID, companions)
}

func withBlob(dir string, file storage.PrivateFileVersion, use func(*os.File) error) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	blob, err := openBlob(root, file.Checksum, file.Size)
	if err != nil {
		return err
	}
	defer blob.Close()
	return use(blob)
}

// publicVideos is the authorization the video route asks for on every request.
type publicVideos interface {
	PublishedVideo(ctx context.Context, site, host, article, version uuid.UUID) (storage.PrivateFileVersion, error)
	PublishedVideoPoster(ctx context.Context, site, host, article, video, poster uuid.UUID) (storage.FeaturedRendition, error)
	PublishedVideoSubtitles(ctx context.Context, site, host, article, video, subtitles uuid.UUID) (storage.PrivateFileVersion, error)
}

// VideoHandler serves the videos of published articles with their posters and
// subtitles. Like the image routes it repeats the authorization for HEAD,
// ranges and conditional requests, so a cached copy never outlives a
// withdrawn publication or permission.
func VideoHandler(site, host uuid.UUID, store *storage.Store, dir string) http.Handler {
	return videoHandler(site, host, dir, store)
}

func videoHandler(site, host uuid.UUID, dir string, videos publicVideos) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		article, video, companion, suffix, ok := parseVideoPath(r.URL.EscapedPath())
		if !ok || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		header := make(http.Header)
		var file storage.PrivateFileVersion
		var err error
		switch suffix {
		case ".mp4":
			file, err = videos.PublishedVideo(r.Context(), site, host, article, video)
			setOriginalHeaders(header, mp4.MediaType)
		case ".vtt":
			file, err = videos.PublishedVideoSubtitles(r.Context(), site, host, article, video, companion)
			setOriginalHeaders(header, storage.SubtitlesMediaType+"; charset=utf-8")
		default:
			var poster storage.FeaturedRendition
			poster, err = videos.PublishedVideoPoster(r.Context(), site, host, article, video, companion)
			// Each address has one representation: the suffix must name the approved format.
			if err == nil && suffix != content.RenditionSuffix(poster.MediaType) {
				err = storage.ErrNotFound
			}
			file = storage.PrivateFileVersion{Checksum: poster.Checksum, Size: poster.Size}
			setRenditionHeaders(header, poster)
		}
		if errors.Is(err, storage.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		header.Set("Cache-Control", "public, no-cache, must-revalidate")
		serveOriginal(w, r, dir, file, header)
	})
}

// parseVideoPath reads {article}/{video}.mp4 and the companions
// {article}/{video}/{file}.jpg, .svg and .vtt.
func parseVideoPath(path string) (article, video, companion uuid.UUID, suffix string, ok bool) {
	if len(path) > 256 {
		return
	}
	rest, found := strings.CutPrefix(path, content.VideoPrefix)
	if !found {
		return
	}
	dot := strings.LastIndexByte(rest, '.')
	if dot < 0 {
		return
	}
	parts := strings.Split(rest[:dot], "/")
	suffix = rest[dot:]
	companions := suffix == ".jpg" || suffix == ".svg" || suffix == ".vtt"
	if !(len(parts) == 2 && suffix == ".mp4") && !(len(parts) == 3 && companions) {
		return
	}
	ids := make([]uuid.UUID, 3)
	for i, part := range parts {
		id, err := uuid.Parse(part)
		if err != nil || id == uuid.Nil || id.String() != part {
			return
		}
		ids[i] = id
	}
	return ids[0], ids[1], ids[2], suffix, true
}

func setOriginalHeaders(header http.Header, mediaType string) {
	header.Set("Content-Type", mediaType)
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
}

// ServePrivateVideo streams an MP4 original to an operator the caller has
// authorized, with the byte ranges a player needs for seeking.
func ServePrivateVideo(w http.ResponseWriter, r *http.Request, dir string, file storage.PrivateFileVersion) {
	if file.ContentType != mp4.MediaType {
		http.NotFound(w, r)
		return
	}
	header := make(http.Header)
	header.Set("Cache-Control", "private, no-store")
	setOriginalHeaders(header, mp4.MediaType)
	serveOriginal(w, r, dir, file, header)
}

// serveOriginal sets header only once the bytes are known to exist.
func serveOriginal(w http.ResponseWriter, r *http.Request, dir string, file storage.PrivateFileVersion, header http.Header) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer root.Close()
	blob, err := openBlob(root, file.Checksum, file.Size)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer blob.Close()
	for name, values := range header {
		w.Header()[name] = values
	}
	w.Header().Set("ETag", `"`+file.Checksum+`"`)
	http.ServeContent(newStreamWriter(w), r, "", time.Time{}, blob)
}

// streamIdleTimeout is how long a reader may accept no bytes. A player that
// has buffered enough, or is paused, stops reading; it asks for the next range
// when it needs more.
const streamIdleTimeout = time.Minute

// streamWriter extends the connection's write deadline while the reader makes
// progress. The server's fixed limit for a whole response would cut a long
// video on an ordinary connection.
type streamWriter struct {
	http.ResponseWriter
	controller *http.ResponseController
}

func newStreamWriter(w http.ResponseWriter) streamWriter {
	return streamWriter{ResponseWriter: w, controller: http.NewResponseController(w)}
}

func (w streamWriter) Write(p []byte) (int, error) {
	// Tests and unusual transports have no deadline to extend.
	_ = w.controller.SetWriteDeadline(time.Now().Add(streamIdleTimeout))
	return w.ResponseWriter.Write(p)
}
