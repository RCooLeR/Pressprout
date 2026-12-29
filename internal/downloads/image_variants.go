package downloads

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"os"
	"sync"
	"time"

	"github.com/HugoSmits86/nativewebp"
	"github.com/RCooLeR/kit/imagevariant"
	xdraw "golang.org/x/image/draw"
	"github.com/RCooLeR/Pressprout/internal/content"
	"github.com/RCooLeR/Pressprout/internal/storage"
)

const (
	variantSourceBytes  = 32 << 20
	variantOutputBytes  = 32 << 20
	variantCacheBytes   = 128 << 20
	variantCacheEntries = 512
	variantFlights      = 16
	variantWaiters      = 32
	variantDeadline     = 30 * time.Second
)

var errVariantBusy = errors.New("approved image variant capacity is busy")
var errVariantFailed = errors.New("approved image variant processing failed")

type variantKey struct {
	Source    storage.FeaturedRendition
	Recipe    imagevariant.Recipe
	Policy    string
	ForceJPEG bool
}
type variantCached struct {
	key    variantKey
	result imagevariant.Result
}
type variantFlight struct {
	generation context.Context
	done       chan struct{}
	cancel     context.CancelFunc
	waiters    int
	result     imagevariant.Result
	err        error
}
type variantProcessor func(context.Context, string, storage.FeaturedRendition, imagevariant.Recipe) (imagevariant.Result, error)

// This cache owns only reproducible public derivatives, never approvals. Failed
// results are not retained. Every HTTP request checks live placement first.
type approvedImageVariants struct {
	mu         sync.Mutex
	cache      map[variantKey]*list.Element
	lru        *list.List
	bytes      int
	flights    map[variantKey]*variantFlight
	waiters    int
	gate       chan struct{}
	maxBytes   int
	maxEntries int
	quality    int
	maxFlights int
	maxWaiters int
	deadline   time.Duration
	process    variantProcessor
}

func newApprovedImageVariants() *approvedImageVariants {
	return &approvedImageVariants{cache: map[variantKey]*list.Element{}, lru: list.New(), flights: map[variantKey]*variantFlight{}, gate: featuredDecodes, maxBytes: variantCacheBytes, maxEntries: variantCacheEntries, quality: defaultQuality, maxFlights: variantFlights, maxWaiters: variantWaiters, deadline: variantDeadline, process: processApprovedVariant}
}

var publicImageVariants = newApprovedImageVariants()

// ConfigurePublicImageVariants updates the shared variant cache capacity and
// JPEG quality live when site limits change.
func ConfigurePublicImageVariants(maxEntries, maxBytes, quality int) {
	publicImageVariants.setLimits(maxEntries, maxBytes, quality)
}

func (c *approvedImageVariants) setLimits(maxEntries, maxBytes, quality int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if maxEntries > 0 {
		c.maxEntries = maxEntries
	}
	if maxBytes > 0 {
		c.maxBytes = maxBytes
	}
	if quality >= 60 && quality <= 95 {
		c.quality = quality
	}
	for c.lru.Len() > c.maxEntries || c.bytes > c.maxBytes {
		last := c.lru.Back()
		if last == nil {
			break
		}
		cached := last.Value.(variantCached)
		delete(c.cache, cached.key)
		c.bytes -= len(cached.result.JPEG)
		c.lru.Remove(last)
	}
}

func (c *approvedImageVariants) configuredQuality() int {
	c.mu.Lock()
	q := c.quality
	c.mu.Unlock()
	if q < 60 || q > 95 {
		return defaultQuality
	}
	return q
}

func validVariantSource(source storage.FeaturedRendition) bool {
	return source.Size > 0 && source.Size <= variantSourceBytes && source.Width > 0 && source.Width <= content.MaxConfigurableImageEdge && source.Height > 0 && source.Height <= content.MaxConfigurableImageEdge && len(source.Checksum) == 64
}

func processApprovedVariantWithFormat(ctx context.Context, dir string, source storage.FeaturedRendition, recipe imagevariant.Recipe, forceJPEG bool) (imagevariant.Result, error) {
	var zero imagevariant.Result
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if !validVariantSource(source) {
		return zero, ErrBlobCorrupt
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return zero, err
	}
	defer root.Close()
	input, err := openBlob(root, source.Checksum, source.Size)
	if err != nil {
		return zero, err
	}
	defer input.Close()
	if source.MediaType == content.WebPRendition {
		return transformWebPVariant(ctx, input, source, recipe, forceJPEG)
	}
	return imagevariant.Transform(ctx, input, imagevariant.Source{SHA256: source.Checksum, Size: source.Size, Width: source.Width, Height: source.Height}, recipe, imagevariant.Limits{MaxInputBytes: variantSourceBytes, MaxPixels: content.MaxConfigurableImageEdge * content.MaxConfigurableImageEdge, MaxOutputBytes: variantOutputBytes})
}

func processApprovedVariant(ctx context.Context, dir string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, error) {
	return processApprovedVariantWithFormat(ctx, dir, source, recipe, false)
}

func transformWebPVariant(ctx context.Context, input io.Reader, source storage.FeaturedRendition, recipe imagevariant.Recipe, encodeJPEG bool) (imagevariant.Result, error) {
	var zero imagevariant.Result
	raw, err := io.ReadAll(io.LimitReader(checkedReader{ctx, input}, variantSourceBytes+1))
	if err != nil {
		return zero, err
	}
	if int64(len(raw)) != source.Size {
		return zero, ErrBlobCorrupt
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != source.Checksum {
		return zero, ErrBlobCorrupt
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "webp" || cfg.Width != source.Width || cfg.Height != source.Height || cfg.Width > content.MaxConfigurableImageEdge || cfg.Height > content.MaxConfigurableImageEdge {
		return zero, ErrBlobCorrupt
	}
	pixels, decoded, err := image.Decode(bytes.NewReader(raw))
	if err != nil || decoded != "webp" {
		return zero, ErrBlobCorrupt
	}
	dimensions, err := imagevariant.Fit(source.Width, source.Height, recipe)
	if err != nil {
		return zero, err
	}
	var out bytes.Buffer
	if encodeJPEG {
		dst := image.NewRGBA(image.Rect(0, 0, dimensions.Width, dimensions.Height))
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), pixels, pixels.Bounds(), draw.Over, nil)
		q := recipe.Quality
		if q <= 0 {
			q = 82
		}
		if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: q}); err != nil {
			return zero, err
		}
	} else {
		dst := image.NewNRGBA(image.Rect(0, 0, dimensions.Width, dimensions.Height))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), pixels, pixels.Bounds(), draw.Src, nil)
		cleanTransparentRGB(dst)
		if err := nativewebp.Encode(&out, dst, nil); err != nil {
			return zero, err
		}
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	data := out.Bytes()
	if len(data) == 0 || len(data) > variantOutputBytes {
		return zero, errVariantFailed
	}
	digest := sha256.Sum256(data)
	return imagevariant.Result{JPEG: data, SHA256: hex.EncodeToString(digest[:]), Width: dimensions.Width, Height: dimensions.Height}, nil
}

func (c *approvedImageVariants) get(ctx context.Context, dir string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, bool, error) {
	return c.getWithFormat(ctx, dir, source, recipe, false)
}

func (c *approvedImageVariants) getJPEG(ctx context.Context, dir string, source storage.FeaturedRendition, recipe imagevariant.Recipe) (imagevariant.Result, bool, error) {
	return c.getWithFormat(ctx, dir, source, recipe, true)
}

func (c *approvedImageVariants) getWithFormat(ctx context.Context, dir string, source storage.FeaturedRendition, recipe imagevariant.Recipe, forceJPEG bool) (imagevariant.Result, bool, error) {
	var zero imagevariant.Result
	if !validVariantSource(source) {
		return zero, false, ErrBlobCorrupt
	}
	key := variantKey{Source: source, Recipe: recipe, Policy: imagevariant.Policy, ForceJPEG: forceJPEG}
	waited := false
	for {
		if err := ctx.Err(); err != nil {
			return zero, waited, err
		}
		c.mu.Lock()
		if entry := c.cache[key]; entry != nil {
			c.lru.MoveToFront(entry)
			result := entry.Value.(variantCached).result
			c.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return zero, waited, err
			}
			return result, waited, nil
		}
		if c.waiters >= c.maxWaiters {
			c.mu.Unlock()
			return zero, waited, errVariantBusy
		}
		flight := c.flights[key]
		if flight != nil && flight.generation.Err() != nil {
			// An abandoned synchronous decoder still owns its slot until it returns.
			// New callers wait for its cleanup, then get a fresh generation; they do
			// not inherit another request's cancellation or spawn untracked work.
			c.waiters++
			c.mu.Unlock()
			waited = true
			select {
			case <-ctx.Done():
			case <-flight.done:
			}
			c.mu.Lock()
			c.waiters--
			c.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return zero, waited, err
			}
			continue
		}
		if flight == nil {
			if len(c.flights) >= c.maxFlights {
				c.mu.Unlock()
				return zero, waited, errVariantBusy
			}
			generation, cancel := context.WithTimeout(context.Background(), c.deadline)
			flight = &variantFlight{generation: generation, done: make(chan struct{}), cancel: cancel}
			c.flights[key] = flight
			go c.generate(generation, key, flight, dir)
		}
		flight.waiters++
		c.waiters++
		c.mu.Unlock()
		waited = true
		select {
		case <-ctx.Done():
			c.mu.Lock()
			flight.waiters--
			c.waiters--
			if flight.waiters == 0 {
				flight.cancel()
			}
			c.mu.Unlock()
			return zero, waited, ctx.Err()
		case <-flight.done:
			c.mu.Lock()
			flight.waiters--
			c.waiters--
			result, err := flight.result, flight.err
			c.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return zero, waited, err
			}
			return result, waited, err
		}
	}
}

func (c *approvedImageVariants) generate(ctx context.Context, key variantKey, flight *variantFlight, dir string) {
	var result imagevariant.Result
	err := errVariantFailed
	admitted := false
	defer func() {
		if recover() != nil {
			result = imagevariant.Result{}
			err = errVariantFailed
		}
		if ctx.Err() != nil {
			result = imagevariant.Result{}
			err = ctx.Err()
		}
		if err != nil {
			result = imagevariant.Result{}
		}
		c.mu.Lock()
		if err == nil && flight.waiters > 0 && len(result.JPEG) > 0 && len(result.JPEG) <= c.maxBytes && len(result.JPEG) <= variantOutputBytes {
			for c.lru.Len() >= c.maxEntries || c.bytes+len(result.JPEG) > c.maxBytes {
				last := c.lru.Back()
				cached := last.Value.(variantCached)
				delete(c.cache, cached.key)
				c.bytes -= len(cached.result.JPEG)
				c.lru.Remove(last)
			}
			entry := c.lru.PushFront(variantCached{key, result})
			c.cache[key] = entry
			c.bytes += len(result.JPEG)
		}
		flight.result, flight.err = result, err
		delete(c.flights, key)
		close(flight.done)
		c.mu.Unlock()
		flight.cancel()
		if admitted {
			<-c.gate
		}
	}()
	select {
	case c.gate <- struct{}{}:
		admitted = true
	case <-ctx.Done():
		err = ctx.Err()
		return
	}
	if key.ForceJPEG {
		result, err = processApprovedVariantWithFormat(ctx, dir, key.Source, key.Recipe, true)
	} else {
		result, err = c.process(ctx, dir, key.Source, key.Recipe)
	}
	if err == nil {
		dimensions, fitErr := imagevariant.Fit(key.Source.Width, key.Source.Height, key.Recipe)
		if fitErr != nil || len(result.JPEG) == 0 || len(result.JPEG) > variantOutputBytes || result.Width != dimensions.Width || result.Height != dimensions.Height {
			result = imagevariant.Result{}
			err = errVariantFailed
		} else {
			digest := sha256.Sum256(result.JPEG)
			if result.SHA256 != hex.EncodeToString(digest[:]) {
				result = imagevariant.Result{}
				err = errVariantFailed
			}
		}
	}
}
