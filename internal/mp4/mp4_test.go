package mp4

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RCooLeR/Pressprout/internal/mp4/mp4test"
)

func inspect(raw []byte) (Info, error) { return Inspect(bytes.NewReader(raw), int64(len(raw))) }

func TestInspectPlayable(t *testing.T) {
	landscape := Info{Width: 320, Height: 180, Duration: 2 * time.Second}
	for name, tt := range map[string]struct {
		options mp4test.Options
		want    Info
	}{
		"H.264 and AAC":            {mp4test.Options{}, landscape},
		"baseline profile":         {mp4test.Options{Profile: 66}, landscape},
		"silent":                   {mp4test.Options{Audio: "none"}, landscape},
		"MPEG-2 AAC":               {mp4test.Options{AudioObjectType: 0x67}, landscape},
		"movie header at the end":  {mp4test.Options{MovieLast: true}, landscape},
		"64-bit times and lengths": {mp4test.Options{LongHeaders: true}, landscape},
		"rotated phone recording":  {mp4test.Options{Width: 1920, Height: 1080, Rotated: true}, Info{Width: 1080, Height: 1920, Duration: 2 * time.Second}},
	} {
		raw := mp4test.Movie(tt.options)
		if got := http.DetectContentType(raw); got != MediaType {
			t.Errorf("%s: detected as %s", name, got)
		}
		if got, err := inspect(raw); err != nil || got != tt.want {
			t.Errorf("%s: got %+v, %v", name, got, err)
		}
	}
	// Some writers leave a few padding bytes after the last box.
	if _, err := inspect(append(mp4test.Movie(mp4test.Options{}), 0, 0, 0)); err != nil {
		t.Error(err)
	}
}

func TestInspectRefusesUnplayable(t *testing.T) {
	playable := mp4test.Movie(mp4test.Options{})
	for name, tt := range map[string]struct {
		raw  []byte
		want string
	}{
		"H.265":                {mp4test.Movie(mp4test.Options{Video: "hvc1"}), "must be H.264, not H.265"},
		"AV1":                  {mp4test.Movie(mp4test.Options{Video: "av01"}), "must be H.264, not AV1"},
		"unprintable codec":    {mp4test.Movie(mp4test.Options{Video: "a\x00<\n"}), "not a?<?"},
		"encrypted":            {mp4test.Movie(mp4test.Options{Video: "encv"}), "an encrypted track"},
		"10-bit H.264":         {mp4test.Movie(mp4test.Options{Profile: 110}), "profile 110"},
		"Opus":                 {mp4test.Movie(mp4test.Options{Audio: "Opus"}), "must be AAC, not Opus"},
		"MP3 in an AAC entry":  {mp4test.Movie(mp4test.Options{AudioObjectType: 0x6B}), "not MP3"},
		"audio only":           {mp4test.Movie(mp4test.Options{NoVideo: true}), "no video track"},
		"fragmented":           {mp4test.Movie(mp4test.Options{Fragmented: true}), "fragmented"},
		"no duration":          {mp4test.Movie(mp4test.Options{NoDuration: true}), "no duration"},
		"too large a picture":  {mp4test.Movie(mp4test.Options{Width: 16000, Height: 9000}), "8192 pixels"},
		"incomplete":           {playable[:len(playable)-1], "incomplete"},
		"no movie header":      {mp4test.Box("ftyp", []byte("isommp41"), make([]byte, 8)), "missing"},
		"another format":       {[]byte("RIFF....WEBPVP8 ............"), "not an MP4"},
		"renamed text":         {[]byte("film.mp4"), "not an MP4"},
		"empty":                {nil, "not an MP4"},
		"length below minimum": {slices.Concat(mp4test.Box("ftyp", []byte("isommp41")), []byte{0, 0, 0, 4, 'm', 'o', 'o', 'v'}), "damaged"},
		"too many parts":       {slices.Concat(mp4test.Box("ftyp"), bytes.Repeat(mp4test.Box("free"), maxBoxes)), "too many parts"},
	} {
		_, err := inspect(tt.raw)
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

type failingReader struct{}

func (failingReader) ReadAt([]byte, int64) (int, error) { return 0, io.ErrClosedPipe }

func TestInspectReportsReadFailures(t *testing.T) {
	if _, err := Inspect(failingReader{}, 1000); !errors.Is(err, io.ErrClosedPipe) || errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
}

func FuzzInspect(f *testing.F) {
	f.Add(mp4test.Movie(mp4test.Options{}))
	f.Add(mp4test.Movie(mp4test.Options{LongHeaders: true, MovieLast: true, Rotated: true}))
	f.Add(mp4test.Movie(mp4test.Options{Fragmented: true, Audio: "none"}))
	f.Fuzz(func(t *testing.T, raw []byte) {
		info, err := inspect(raw)
		if err != nil {
			if !errors.Is(err, ErrUnsupported) || info != (Info{}) {
				t.Fatalf("%+v, %v", info, err)
			}
			return
		}
		if info.Width < 1 || info.Width > maxDimension || info.Height < 1 || info.Height > maxDimension ||
			info.Duration <= 0 || info.Duration > maxDuration {
			t.Fatalf("%+v", info)
		}
	})
}
