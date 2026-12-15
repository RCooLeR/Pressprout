// Package mp4test builds small MP4 files for tests. They have real headers and
// no decodable pictures.
package mp4test

import (
	"encoding/binary"
	"slices"
)

// Options changes one part of an otherwise playable file. Zero values give a
// two-second 320x180 H.264 and AAC movie with a disabled chapter track.
type Options struct {
	Width, Height   uint16
	Video           string // The video sample entry, "avc1" by default.
	Profile         byte   // The H.264 profile, High by default.
	Audio           string // The audio sample entry, "mp4a" by default; "none" leaves audio out.
	AudioObjectType byte   // The audio codec number, AAC by default.
	Rotated         bool   // A quarter turn in the track header.
	LongHeaders     bool   // 64-bit times and a 64-bit media data size.
	NoVideo         bool
	NoDuration      bool
	Fragmented      bool
	MovieLast       bool   // The movie header follows the media data.
	Media           []byte // The media data, a short placeholder by default.
}

// Box frames content the way MP4 files do.
func Box(kind string, content ...[]byte) []byte {
	body := slices.Concat(content...)
	return slices.Concat(u32(uint32(len(body)+8)), []byte(kind), body)
}

// Movie returns the bytes of an MP4 file.
func Movie(o Options) []byte {
	if o.Width == 0 {
		o.Width, o.Height = 320, 180
	}
	if o.Video == "" {
		o.Video = "avc1"
	}
	if o.Profile == 0 {
		o.Profile = 100
	}
	if o.Audio == "" {
		o.Audio = "mp4a"
	}
	if o.AudioObjectType == 0 {
		o.AudioObjectType = 0x40
	}
	if o.Media == nil {
		o.Media = []byte("media data")
	}
	duration := uint32(2000)
	if o.NoDuration {
		duration = 0
	}
	mvhd := slices.Concat(make([]byte, 12), u32(1000), u32(duration), make([]byte, 80))
	if o.LongHeaders {
		mvhd = slices.Concat([]byte{1, 0, 0, 0}, make([]byte, 16), u32(1000), make([]byte, 4), u32(duration), make([]byte, 80))
	}
	movie := [][]byte{Box("mvhd", mvhd)}
	if !o.NoVideo {
		avcC := Box("avcC", []byte{1, o.Profile, 0, 31, 0xff, 0xe0, 0})
		entry := Box(o.Video, make([]byte, 24), u16(o.Width), u16(o.Height), make([]byte, 50), avcC)
		movie = append(movie, track(o, true, "vide", entry))
	}
	if o.Audio != "none" {
		decoder := slices.Concat([]byte{4, 13, o.AudioObjectType}, make([]byte, 12))
		stream := slices.Concat([]byte{3, byte(3 + len(decoder)), 0, 1, 0}, decoder)
		esds := Box("esds", make([]byte, 4), stream)
		entry := Box(o.Audio, make([]byte, 28), esds)
		movie = append(movie, track(o, true, "soun", entry))
	}
	// Chapter titles travel as a text track with a format browsers do not know.
	movie = append(movie, track(o, false, "text", Box("text", make([]byte, 8))))
	if o.Fragmented {
		movie = append(movie, Box("mvex", Box("trex", make([]byte, 24))))
	}
	header := Box("ftyp", []byte("isom"), u32(512), []byte("isomiso2avc1mp41"))
	moov, mdat := Box("moov", movie...), Box("mdat", o.Media)
	if o.LongHeaders {
		mdat = slices.Concat(u32(1), []byte("mdat"), make([]byte, 4), u32(uint32(len(o.Media)+16)), o.Media)
	}
	if o.MovieLast {
		return slices.Concat(header, mdat, moov)
	}
	return slices.Concat(header, moov, mdat)
}

func track(o Options, enabled bool, handler string, entry []byte) []byte {
	var flags byte
	if enabled {
		flags = 1
	}
	matrix := []uint32{1 << 16, 0, 0, 0, 1 << 16, 0, 0, 0, 1 << 30}
	if o.Rotated {
		matrix = []uint32{0, 1 << 16, 0, 0xffff0000, 0, 0, 0, 0, 1 << 30}
	}
	times := make([]byte, 20)
	version := byte(0)
	if o.LongHeaders {
		version, times = 1, make([]byte, 32)
	}
	header := slices.Concat([]byte{version, 0, 0, flags}, times, make([]byte, 16))
	for _, value := range matrix {
		header = append(header, u32(value)...)
	}
	header = slices.Concat(header, u32(uint32(o.Width)<<16), u32(uint32(o.Height)<<16))
	samples := Box("stsd", make([]byte, 4), u32(1), entry)
	return Box("trak", Box("tkhd", header), Box("mdia",
		Box("hdlr", make([]byte, 8), []byte(handler), make([]byte, 13)),
		Box("minf", Box("hdlr", make([]byte, 8), []byte("url "), make([]byte, 13)), Box("stbl", samples))))
}

func u16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
