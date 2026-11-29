package desktop

import (
	"bytes"
	"encoding/binary"
	"image"
)

// A camera keeps a JPEG's pixels as its sensor saw them, and says in the EXIF Orientation tag how to turn them to be
// upright. cleanPhoto keeps only the pixels, so it turns them first (1.26.2 IMG2b): a raw POST, or a page that didn't
// redraw the picture, gets it the right way up too. The page's own redraw sends no EXIF, so nothing is turned twice.
// A PNG is kept as it is.

// photoOrientation is the EXIF Orientation of the JPEG in data, 1 to 8: the tag in IFD0 of the first Exif APP1
// segment before the first scan. It is 1 (as stored) when there's none, or it can't be read, or it says anything
// else: a tag that isn't one SHORT from 1 to 8, an offset outside the segment, a segment that runs past the data.
func photoOrientation(data []byte) int {
	for at := 2; at+4 <= len(data) && data[at] == 0xFF; {
		marker := data[at+1]
		switch {
		case marker == 0xFF: // a fill byte
			at++
			continue
		case marker == 0xDA || marker == 0xD9: // the first scan, or the end
			return 1
		case marker == 0x01 || marker >= 0xD0 && marker <= 0xD8: // a marker without a length
			at += 2
			continue
		}
		length := int(data[at+2])<<8 | int(data[at+3])
		if length < 2 || at+2+length > len(data) {
			return 1
		}
		if segment := data[at+4 : at+2+length]; marker == 0xE1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
			return exifOrientation(segment[6:])
		}
		at += 2 + length
	}
	return 1
}

// exifOrientation is the Orientation in tiff, an Exif segment's TIFF block, or 1. Every offset is from the block's
// start and must stay inside it.
func exifOrientation(tiff []byte) int {
	var order binary.ByteOrder
	switch {
	case len(tiff) < 8:
		return 1
	case bytes.HasPrefix(tiff, []byte("II*\x00")):
		order = binary.LittleEndian
	case bytes.HasPrefix(tiff, []byte("MM\x00*")):
		order = binary.BigEndian
	default:
		return 1
	}
	size := uint64(len(tiff))
	ifd := uint64(order.Uint32(tiff[4:]))
	if ifd+2 > size {
		return 1
	}
	count := uint64(order.Uint16(tiff[ifd:]))
	for i := range count {
		entry := ifd + 2 + 12*i
		if entry+12 > size {
			return 1
		}
		if order.Uint16(tiff[entry:]) != 0x0112 {
			continue
		}
		// One SHORT (type 3), held in the first two bytes of the value field.
		value := order.Uint16(tiff[entry+8:])
		if order.Uint16(tiff[entry+2:]) != 3 || order.Uint32(tiff[entry+4:]) != 1 || value < 1 || value > 8 {
			return 1
		}
		return int(value)
	}
	return 1
}

// turnedMemory is about how many bytes turning a decoded picture of size to orientation takes: a second copy of its
// pixels, upright, at the bytes a pixel the copy takes (upright's), while the first is still held. Nothing when it
// isn't turned.
func turnedMemory(size image.Config, orientation int) int {
	if orientation < 2 || orientation > 8 {
		return 0
	}
	return photoMemory(size, false)
}

// upright is picture, as the JPEG decoder gave it, turned and mirrored as orientation says: 5 to 8 swap its width and
// height. 1, or a value outside 1 to 8, gives it as it is; nil if it is of a kind the JPEG decoder doesn't give.
func upright(picture image.Image, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return picture
	}
	b := picture.Bounds()
	w, h := b.Dx(), b.Dy()
	rect := image.Rect(0, 0, w, h)
	if orientation >= 5 {
		rect = image.Rect(0, 0, h, w)
	}
	// from is the stored pixel that the upright picture's pixel x, y is.
	from := func(x, y int) (int, int) {
		switch orientation {
		case 2:
			return w - 1 - x, y
		case 3:
			return w - 1 - x, h - 1 - y
		case 4:
			return x, h - 1 - y
		case 5:
			return y, x
		case 6:
			return y, h - 1 - x
		case 7:
			return w - 1 - y, h - 1 - x
		}
		return w - 1 - y, x
	}
	switch in := picture.(type) {
	case *image.YCbCr:
		// Each sample is copied as it is, chroma included, so nothing is converted: 4:4:4, three bytes a pixel.
		out := image.NewYCbCr(rect, image.YCbCrSubsampleRatio444)
		for y := range rect.Dy() {
			for x := range rect.Dx() {
				sx, sy := from(x, y)
				at, c := y*out.YStride+x, in.COffset(b.Min.X+sx, b.Min.Y+sy)
				out.Y[at], out.Cb[at], out.Cr[at] = in.Y[in.YOffset(b.Min.X+sx, b.Min.Y+sy)], in.Cb[c], in.Cr[c]
			}
		}
		return out
	case *image.Gray:
		out := image.NewGray(rect)
		turnPixels(out.Pix, out.Stride, 1, rect, from, func(x, y int) []byte { return in.Pix[in.PixOffset(b.Min.X+x, b.Min.Y+y):] })
		return out
	case *image.CMYK:
		out := image.NewCMYK(rect)
		turnPixels(out.Pix, out.Stride, 4, rect, from, func(x, y int) []byte { return in.Pix[in.PixOffset(b.Min.X+x, b.Min.Y+y):] })
		return out
	case *image.RGBA: // an Adobe RGB JPEG
		out := image.NewRGBA(rect)
		turnPixels(out.Pix, out.Stride, 4, rect, from, func(x, y int) []byte { return in.Pix[in.PixOffset(b.Min.X+x, b.Min.Y+y):] })
		return out
	}
	return nil
}

// turnPixels fills pix, an upright picture's pixels of size bytes each over rect, from the stored pixel each one is.
func turnPixels(pix []byte, stride, size int, rect image.Rectangle, from func(x, y int) (int, int), stored func(x, y int) []byte) {
	for y := range rect.Dy() {
		for x := range rect.Dx() {
			copy(pix[y*stride+x*size:y*stride+x*size+size], stored(from(x, y)))
		}
	}
}
