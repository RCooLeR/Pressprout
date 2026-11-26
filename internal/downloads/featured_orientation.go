package downloads

import (
	"bufio"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"io"
)

// Read only the JPEG headers. Each metadata segment has a 16-bit length,
// and only an EXIF APP1 segment needs to be buffered.
func jpegOrientation(src io.Reader) int {
	const exifSignature = "Exif\x00\x00"
	const maxTIFFBytes = 65535 - 2 - len(exifSignature)
	reader := bufio.NewReader(src)
	var pair [2]byte
	var tiff []byte
	if _, err := io.ReadFull(reader, pair[:]); err != nil || pair != [2]byte{0xff, 0xd8} {
		return 1
	}
	for {
		prefix, err := reader.ReadByte()
		if err != nil || prefix != 0xff {
			return 1
		}
		marker, err := reader.ReadByte()
		for err == nil && marker == 0xff {
			marker, err = reader.ReadByte()
		}
		if err != nil || marker == 0 || marker == 0xd9 || marker == 0xda {
			return 1
		}
		if marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7) {
			continue
		}
		if _, err := io.ReadFull(reader, pair[:]); err != nil {
			return 1
		}
		size := int(binary.BigEndian.Uint16(pair[:])) - 2
		if size < 0 {
			return 1
		}
		if marker == 0xe1 && size >= len(exifSignature) {
			var signature [len(exifSignature)]byte
			if _, err := io.ReadFull(reader, signature[:]); err != nil {
				return 1
			}
			size -= len(signature)
			if string(signature[:]) == exifSignature {
				if tiff == nil {
					tiff = make([]byte, maxTIFFBytes)
				}
				if _, err := io.ReadFull(reader, tiff[:size]); err != nil {
					return 1
				}
				if orientation := exifOrientation(tiff[:size]); orientation != 0 {
					return orientation
				}
				continue
			}
		}
		if _, err := reader.Discard(size); err != nil {
			return 1
		}
	}
}

// The orientation is a single SHORT in TIFF IFD0, stored inline in its entry.
func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 0
	}
	ifd := order.Uint32(tiff[4:8])
	if ifd < 8 || ifd > uint32(len(tiff)-2) {
		return 0
	}
	directory := tiff[ifd:]
	count := int(order.Uint16(directory[:2]))
	directory = directory[2:]
	if count*12+4 > len(directory) {
		return 0
	}
	var orientation int
	for i := 0; i < count; i++ {
		entry := directory[i*12 : (i+1)*12]
		if order.Uint16(entry[:2]) != 0x0112 {
			continue
		}
		if orientation != 0 || order.Uint16(entry[2:4]) != 3 || order.Uint32(entry[4:8]) != 1 {
			return 0
		}
		orientation = int(order.Uint16(entry[8:10]))
		if orientation < 1 || orientation > 8 {
			return 0
		}
	}
	return orientation
}

// Apply the EXIF transform after resizing so the extra pixel buffer is bounded
// by the cover dimensions rather than the original image dimensions.
func orientFeaturedPixels(ctx context.Context, src *image.RGBA, orientation int) (*image.RGBA, error) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	bounds := src.Bounds()
	if orientation >= 5 {
		bounds = image.Rect(0, 0, h, w)
	}
	dst := image.NewRGBA(bounds)
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < w; x++ {
			dx, dy := x, y
			switch orientation {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			dst.SetRGBA(dx, dy, src.RGBAAt(x, y))
		}
	}
	return dst, nil
}

// A GIF frame can occupy a subrectangle of the logical screen. Transparent
// pixels outside the frame blend with the same white background as its alpha.
type featuredGIFScreen struct {
	image.Image
	screen image.Rectangle
}

func (s featuredGIFScreen) Bounds() image.Rectangle { return s.screen }

func (s featuredGIFScreen) At(x, y int) color.Color {
	if !(image.Point{X: x, Y: y}).In(s.Image.Bounds()) {
		return color.Transparent
	}
	return s.Image.At(x, y)
}
