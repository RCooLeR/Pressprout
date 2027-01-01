# Responsive approved images

Pressprout can derive smaller images on demand from an operator-approved public rendition. It uses the approved, oriented pixels; it does not expose or transform the private original through these routes.

## Presets

| Name | Maximum width | Maximum height | JPEG quality |
| --- | --- | --- | --- |
| small | 320 | 2560 | 82 |
| medium | 640 | 2560 | 82 |
| large | 960 | 2560 | 82 |
| xlarge | 1920 | 2560 | 82 |

Each recipe contains the image without cropping or upscaling and reports its actual dimensions. Portrait images can reach the height bound before the width bound. Opaque raster originals produce JPEG renditions and `.jpg` variants. Transparent raster originals (PNG, GIF, WebP, or AVIF with non-opaque pixels) are encoded as both JPEG on white and lossless WebP; Pressprout keeps lossless WebP when it is at most 1.5× the JPEG size, or when at least 15% of the pixels are more than half transparent (alpha below 128), as in a round portrait, a cut-out with a soft shadow, a logo or a chart (up to 16 MiB). It otherwise falls back to JPEG on white, so photographs with transparent corners or thin edges, or with a slight transparency all over, never bloat into oversized lossless WebP files. Existing approved renditions can be re-evaluated and regenerated in place with `pressprout media rebuild-renditions --private-files-dir <dir> [--site-id <id>] [--format webp|all] --apply`. The default looks only at WebP renditions; use `--format all` to bring back the transparency of pictures that an earlier version turned into JPEG. A stopped run can be started again. A rendition withdrawn during the run stays withdrawn. An original that cannot be read keeps its rendition and is listed under `failed`; the command then exits with an error after all others are done. `Accept` negotiation does not change a URL's format. A fresh encode strips source metadata.

Approval accepts JPEG, PNG, GIF, WebP and AVIF, strips metadata and produces a public JPEG or compact transparent lossless WebP with a maximum edge of 2560. Preview and approval correct EXIF orientation for JPEG originals and ISO BMFF `irot`/`imir`/`clap` transforms for AVIF originals. For other formats, rotate the pixels before upload so the image displays upright without metadata. Presets operate on that approved rendition. Inline and gallery approval remains separate from featured and site-SEO approval. Site SEO accepts raster cover renditions (JPEG or WebP) and serves JPEG at `/_media/site/{version-id}.jpg` for social-crawler compatibility. An SVG original's rendition is a sanitized SVG at `{version-id}.svg` ([SVG renditions](storage.md#svg-renditions)); it has no presets, its candidate list holds only the approved URL, and every preset URL for it returns 404.

For example, a 2560 × 1440 approved cover has 320 × 180 (`small`), 640 × 360 (`medium`), 960 × 540 (`large`), 1920 × 1080 (`xlarge`), and 2560 × 1440 (`approved`) variants. A 100 × 50 image has no smaller advertised candidate. Candidate lists include the existing approved URL as the final width and omit duplicate widths.

## URLs and authority

Article placement URLs append the preset below the immutable version:

~~~text
/_media/featured/{article-id}/{version-id}/small.jpg
/_media/inline/{article-id}/{version-id}/medium.jpg
/_media/gallery/{article-id}/{version-id}/large.jpg
/_media/site/{version-id}/small.jpg
~~~

The existing version.jpg URL is unchanged. Only these named presets exist. Queries, arbitrary dimensions, source URLs and other formats are rejected. When a rebuild turned a picture from WebP into JPEG or back, its former address, with or without a preset, answers 302 to the present one, as long as the picture is public; a withdrawn picture returns 404 at every address. GET and HEAD are supported; one byte range is supported, while multipart ranges return 416.

Every request, including a warm hit, HEAD, range and If-None-Match, runs the native placement lookup. Article images require the current public publication, matching site/host/version and the applicable retained/current field policy. A site image must still be selected by current SEO settings. Removing approval or selection takes effect on the next request. Private previews and password-protected placements do not gain public candidates.

After generation or waiting for another generation, the route repeats the native lookup and compares the exact approved source metadata. Withdrawal returns 404. Source changes or unavailable processing return 503 without image bytes or a reusable validator. The route never falls back to the original.

Successful responses have image/jpeg, nosniff, public, no-cache, must-revalidate and an ETag derived from the encoded variant bytes. X-Pressprout-Image-Width, -Height and -Preset describe the actual result. Conditional requests must reach the application to revalidate authority; an upstream cache must preserve this behavior.

## Themes and the public content API

Native inline/gallery image values provide .Variants and .SrcSet methods alongside .URL, .Width and .Height. A featured image provides .Content.FeaturedImageVariants and .Content.FeaturedImageSrcSet. Candidates have .Preset, .URL, .Width and .Height. A theme must supply an appropriate sizes attribute for its layout.

~~~html
{{with .Content.FeaturedImageURL}}
<img src="{{.}}"{{with $.Content.FeaturedImageSrcSet}} srcset="{{.}}" sizes="(max-width: 42rem) 100vw, 42rem"{{end}} alt="" width="{{$.Content.FeaturedImageWidth}}" height="{{$.Content.FeaturedImageHeight}}">
{{end}}
~~~

The baseline templates add responsive candidates automatically. Independently packaged themes can declare images.responsive in requires when they need these methods. The theme API version remains 1.0.0.

The anonymous public content API adds optional variants and srcset to approved native image DTOs. Candidate URLs use the configured public origin. Image projection remains disabled on nodes without public file delivery. Preview URLs and external URLs are not interpreted as native placements, even when they resemble a media route. Supplying dimensions or a URL to a helper is presentation metadata, not an approval grant.

## Resource limits, failures and recovery

Variants use a process-local LRU with at most 128 entries and 32 MiB of encoded bytes. Its identity includes the exact approved source checksum, size and dimensions, processor policy and all recipe fields. At most 16 distinct generations and 32 waiting requests are admitted. A separate 32-request admission also bounds responses retaining encoded bytes after eviction.

Generation shares the existing two decode slots with approval and private-preview preparation. A generation has its own five-second deadline; one request cancelling does not cancel other waiters. Once the last waiter leaves, the generation is cancelled. Go's synchronous decoder and scaler cannot be interrupted mid-computation, so the slot stays owned until they return. Request waits are bounded; socket write deadlines depend on the host response-writer/server support.

Input and output are each limited to 16 MiB, and approved dimensions to 2560 × 2560. Before a warm hit or 304, the exact approved blob must still exist as a regular file with the recorded size. New generation also verifies its complete digest and image dimensions before decoding.

There is no persisted variant cache, failed-result cache, background retry or new database table. A failed or overloaded request returns 503; a later request can try again. Restarting drops derivatives and regenerates them when requested. Operators must back up and restore the existing authoritative SQL approval/publication state and private blob store. The normal artifact verifier checks the approved rendition blobs. Restored variants need no cache files, and a warm cache cannot hide a missing restored source.
