// Package mp4 reads the headers of an MP4 file to decide whether browsers can
// play it. It never decodes media and never reads the media data, so a large
// file costs a few small reads.
package mp4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// MediaType is the detected type of an MP4 original.
const MediaType = "video/mp4"

// ErrUnsupported is wrapped by every refusal of a file's content. Its message
// is safe to show to the person who uploaded the file. Read failures are
// returned as they are.
var ErrUnsupported = errors.New("MP4 rejected")

const (
	maxBoxes     = 10_000
	maxDimension = 8192
	maxDuration  = 24 * time.Hour
)

// Info is what the file's movie header says about its picture.
type Info struct {
	// Width and Height are the displayed size, after the track's rotation.
	Width, Height int
	Duration      time.Duration
}

// Inspect accepts a complete, progressive MP4 whose enabled video tracks are
// H.264 and whose enabled audio tracks, if any, are AAC. Other tracks, such as
// chapters, timecodes and metadata, are ignored like browsers ignore them.
func Inspect(r io.ReaderAt, size int64) (Info, error) {
	f := &file{r: r, boxes: maxBoxes}
	whole := box{kind: "file", end: size}
	var start [8]byte
	if size < int64(len(start)) {
		return Info{}, unsupported("it is not an MP4 file")
	}
	if err := f.read(whole, 0, start[:]); err != nil {
		return Info{}, err
	}
	if string(start[4:]) != "ftyp" {
		return Info{}, unsupported("it is not an MP4 file")
	}
	var movie *box
	var media bool
	err := f.each(whole, func(b box) error {
		switch b.kind {
		case "moov":
			if movie != nil {
				return unsupported("it has more than one movie header")
			}
			movie = &b
		case "mdat":
			media = true
		case "moof":
			return errFragmented
		}
		return nil
	})
	if err != nil {
		return Info{}, err
	}
	if movie == nil || !media {
		return Info{}, unsupported("its movie header or media data is missing")
	}
	return f.movie(*movie)
}

var errFragmented = unsupported("it is fragmented; export a progressive MP4")

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, args...))
}

// box is one ISO base media file format box: start and end bound its content.
type box struct {
	kind       string
	start, end int64
}

type file struct {
	r     io.ReaderAt
	boxes int
}

// read fills dst from the beginning of a box's content.
func (f *file) read(b box, offset int64, dst []byte) error {
	if b.start+offset+int64(len(dst)) > b.end {
		return unsupported("its %s header is too short", b.kind)
	}
	if _, err := f.r.ReadAt(dst, b.start+offset); err != nil {
		if errors.Is(err, io.EOF) {
			return unsupported("the file is incomplete")
		}
		return err
	}
	return nil
}

// each visits the boxes inside parent. Fewer than eight trailing bytes cannot
// hold a box; players skip such padding.
func (f *file) each(parent box, visit func(box) error) error {
	for at := parent.start; parent.end-at >= 8; {
		if f.boxes--; f.boxes < 0 {
			return unsupported("it has too many parts")
		}
		var header [16]byte
		outer := box{kind: "box", start: at, end: parent.end}
		if err := f.read(outer, 0, header[:8]); err != nil {
			return err
		}
		length, head := int64(binary.BigEndian.Uint32(header[:4])), int64(8)
		switch length {
		case 0: // The last box of the file reaches to its end.
			length = parent.end - at
		case 1:
			if err := f.read(outer, 8, header[8:]); err != nil {
				return err
			}
			long := binary.BigEndian.Uint64(header[8:])
			if long > uint64(parent.end-at) {
				return unsupported("the file is incomplete")
			}
			length, head = int64(long), 16
		}
		if length < head {
			return unsupported("its structure is damaged")
		}
		if length > parent.end-at {
			return unsupported("the file is incomplete")
		}
		if err := visit(box{kind: string(header[4:8]), start: at + head, end: at + length}); err != nil {
			return err
		}
		at += length
	}
	return nil
}

func (f *file) movie(movie box) (Info, error) {
	var info Info
	err := f.each(movie, func(b box) error {
		switch b.kind {
		case "mvex":
			return errFragmented
		case "mvhd":
			var err error
			info.Duration, err = f.duration(b)
			return err
		case "trak":
			return f.track(b, &info)
		}
		return nil
	})
	if err != nil {
		return Info{}, err
	}
	if info.Width == 0 {
		return Info{}, unsupported("it has no video track")
	}
	if info.Duration <= 0 {
		return Info{}, unsupported("it has no duration")
	}
	return info, nil
}

func (f *file) duration(b box) (time.Duration, error) {
	var raw [32]byte
	if err := f.read(b, 0, raw[:20]); err != nil {
		return 0, err
	}
	scale, units := uint64(binary.BigEndian.Uint32(raw[12:])), uint64(binary.BigEndian.Uint32(raw[16:]))
	if raw[0] == 1 {
		if err := f.read(b, 0, raw[:]); err != nil {
			return 0, err
		}
		scale, units = uint64(binary.BigEndian.Uint32(raw[20:])), binary.BigEndian.Uint64(raw[24:])
	}
	// The bound also keeps the multiplication below from overflowing.
	if scale == 0 || units/scale >= uint64(maxDuration/time.Second) {
		return 0, unsupported("its duration is missing or longer than a day")
	}
	return time.Duration(units/scale)*time.Second + time.Duration(units%scale)*time.Second/time.Duration(scale), nil
}

type trackParts struct{ header, handler, samples *box }

func (f *file) track(track box, info *Info) error {
	var parts trackParts
	var collect func(box) error
	collect = func(b box) error {
		switch b.kind {
		case "tkhd":
			parts.header = &b
		case "hdlr":
			// minf may repeat a data handler; the media handler comes first.
			if parts.handler == nil {
				parts.handler = &b
			}
		case "stsd":
			parts.samples = &b
		case "mdia", "minf", "stbl":
			return f.each(b, collect)
		}
		return nil
	}
	if err := f.each(track, collect); err != nil {
		return err
	}
	if parts.header == nil || parts.handler == nil {
		return unsupported("a track header is missing")
	}
	var flags, handler [4]byte
	if err := f.read(*parts.header, 0, flags[:]); err != nil {
		return err
	}
	if err := f.read(*parts.handler, 8, handler[:]); err != nil {
		return err
	}
	kind := string(handler[:])
	// Players skip a disabled track, for example chapter pictures.
	if flags[3]&1 == 0 || kind != "vide" && kind != "soun" {
		return nil
	}
	if parts.samples == nil {
		return unsupported("a track has no format description")
	}
	entries := 0
	err := f.each(box{kind: "stsd", start: parts.samples.start + 8, end: parts.samples.end}, func(entry box) error {
		entries++
		if kind == "vide" {
			return f.h264(entry)
		}
		return f.aac(entry)
	})
	if err != nil {
		return err
	}
	if entries == 0 {
		return unsupported("a track has no format description")
	}
	if kind == "vide" && info.Width == 0 {
		return f.displaySize(*parts.header, *parts.samples, info)
	}
	return nil
}

// Browsers decode 8-bit 4:2:0 H.264, which these three profiles are limited to.
var h264Profiles = []byte{66, 77, 100}

func (f *file) h264(entry box) error {
	if entry.kind != "avc1" && entry.kind != "avc3" {
		return unsupported("its video must be H.264, not %s", codec(entry.kind))
	}
	const visualSampleEntry = 78
	found := false
	err := f.each(box{kind: entry.kind, start: entry.start + visualSampleEntry, end: entry.end}, func(b box) error {
		if b.kind != "avcC" {
			return nil
		}
		found = true
		var raw [2]byte
		if err := f.read(b, 0, raw[:]); err != nil {
			return err
		}
		if !slices.Contains(h264Profiles, raw[1]) {
			return unsupported("its H.264 profile %d does not play in browsers; export Baseline, Main or High", raw[1])
		}
		return nil
	})
	if err == nil && !found {
		return unsupported("its H.264 configuration is missing")
	}
	return err
}

func (f *file) aac(entry box) error {
	if entry.kind != "mp4a" {
		return unsupported("its audio must be AAC, not %s", codec(entry.kind))
	}
	var version [2]byte
	if err := f.read(entry, 8, version[:]); err != nil {
		return err
	}
	// QuickTime's extended sound descriptions come before the child boxes.
	audioSampleEntry := int64(28)
	switch binary.BigEndian.Uint16(version[:]) {
	case 1:
		audioSampleEntry += 16
	case 2:
		audioSampleEntry += 36
	}
	found := false
	err := f.each(box{kind: entry.kind, start: entry.start + audioSampleEntry, end: entry.end}, func(b box) error {
		if b.kind != "esds" {
			return nil
		}
		found = true
		raw := make([]byte, min(b.end-b.start, 512))
		if err := f.read(b, 0, raw); err != nil {
			return err
		}
		switch objectType(raw) {
		case 0x40, 0x66, 0x67, 0x68: // MPEG-4 audio and the three MPEG-2 AAC profiles.
			return nil
		case 0x69, 0x6B:
			return unsupported("its audio must be AAC, not MP3")
		}
		return unsupported("its audio must be AAC")
	})
	if err == nil && !found {
		return unsupported("its AAC configuration is missing")
	}
	return err
}

// objectType reads the codec number in an elementary stream descriptor, or
// zero when the descriptor is damaged.
func objectType(esds []byte) byte {
	if len(esds) < 4 {
		return 0
	}
	const streamTag, decoderTag = 3, 4
	stream, ok := descriptor(esds[4:], streamTag)
	if !ok || len(stream) < 3 {
		return 0
	}
	flags, rest := stream[2], stream[3:]
	skip := 0
	if flags&0x80 != 0 {
		skip += 2
	}
	if flags&0x40 != 0 {
		if len(rest) <= skip {
			return 0
		}
		skip += 1 + int(rest[skip])
	}
	if flags&0x20 != 0 {
		skip += 2
	}
	if len(rest) < skip {
		return 0
	}
	decoder, ok := descriptor(rest[skip:], decoderTag)
	if !ok || len(decoder) == 0 {
		return 0
	}
	return decoder[0]
}

// descriptor returns the content after a tag and its variable-length size. The
// size itself is not needed: only leading fields are read.
func descriptor(raw []byte, tag byte) ([]byte, bool) {
	if len(raw) < 2 || raw[0] != tag {
		return nil, false
	}
	for i := 1; i < len(raw) && i <= 4; i++ {
		if raw[i]&0x80 == 0 {
			return raw[i+1:], true
		}
	}
	return nil, false
}

func (f *file) displaySize(header, samples box, info *Info) error {
	var version [1]byte
	if err := f.read(header, 0, version[:]); err != nil {
		return err
	}
	matrix := int64(40)
	if version[0] == 1 {
		matrix = 52
	}
	var raw [44]byte
	if err := f.read(header, matrix, raw[:]); err != nil {
		return err
	}
	width, height := int(binary.BigEndian.Uint32(raw[36:])>>16), int(binary.BigEndian.Uint32(raw[40:])>>16)
	if width == 0 || height == 0 {
		// The track leaves its size to the first format description.
		var coded [4]byte
		if err := f.read(box{kind: "stsd", start: samples.start + 16, end: samples.end}, 24, coded[:]); err != nil {
			return err
		}
		width, height = int(binary.BigEndian.Uint16(coded[:])), int(binary.BigEndian.Uint16(coded[2:]))
	}
	// A quarter turn has zeros on the matrix diagonal.
	a, d := binary.BigEndian.Uint32(raw[0:]), binary.BigEndian.Uint32(raw[16:])
	b, c := binary.BigEndian.Uint32(raw[4:]), binary.BigEndian.Uint32(raw[12:])
	if a == 0 && d == 0 && b != 0 && c != 0 {
		width, height = height, width
	}
	if width < 1 || height < 1 || width > maxDimension || height > maxDimension {
		return unsupported("its picture must be between 1 and %d pixels on each side", maxDimension)
	}
	info.Width, info.Height = width, height
	return nil
}

// codec names a format in an error message; unusual bytes are replaced.
func codec(kind string) string {
	switch kind {
	case "hvc1", "hev1":
		return "H.265"
	case "av01":
		return "AV1"
	case "vp09":
		return "VP9"
	case "encv", "enca":
		return "an encrypted track"
	}
	return strings.Map(func(r rune) rune {
		if r < '!' || r > '~' {
			return '?'
		}
		return r
	}, kind)
}
