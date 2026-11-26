package seo

import "testing"

func TestImageSitemapXMLBufferStopsAtByteLimit(t *testing.T) {
	body := make(imageXMLBuffer, maxImageXMLBytes-1, maxImageXMLBytes)
	if n, err := body.Write([]byte("x")); err != nil || n != 1 || cap(body) != maxImageXMLBytes {
		t.Fatalf("write at limit: wrote %d, capacity %d, error %v", n, cap(body), err)
	}
	if n, err := body.Write([]byte("y")); err == nil || n != 0 || len(body) != maxImageXMLBytes || body[len(body)-1] != 'x' {
		t.Fatalf("write beyond limit: wrote %d, length %d, error %v", n, len(body), err)
	}
}
