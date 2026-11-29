package desktop

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"os"
	"testing"
)

// orientedJPEG is stored, encoded as a JPEG, with an Exif APP1 segment right after its SOI whose IFD0 holds an
// ImageWidth entry and then the Orientation entry, in order's byte order, of type kind, count and value.
func orientedJPEG(t *testing.T, stored image.Image, order binary.ByteOrder, kind uint16, count, value uint32) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, stored, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return withSegments(out.Bytes(), exifSegment(orientationTIFF(order, kind, count, value)))
}

// orientationTIFF is an Exif TIFF block: its header, then IFD0 at offset 8 with two entries, the second the
// Orientation.
func orientationTIFF(order binary.ByteOrder, kind uint16, count, value uint32) []byte {
	tiff := make([]byte, 8+2+2*12+4)
	if order == binary.LittleEndian {
		copy(tiff, "II*\x00")
	} else {
		copy(tiff, "MM\x00*")
	}
	order.PutUint32(tiff[4:], 8)
	order.PutUint16(tiff[8:], 2)
	width := tiff[10:]
	order.PutUint16(width, 0x0100)
	order.PutUint16(width[2:], 4)
	order.PutUint32(width[4:], 1)
	order.PutUint32(width[8:], 64)
	entry := tiff[22:]
	order.PutUint16(entry, 0x0112)
	order.PutUint16(entry[2:], kind)
	order.PutUint32(entry[4:], count)
	if kind == 3 {
		order.PutUint16(entry[8:], uint16(value))
	} else {
		order.PutUint32(entry[8:], value)
	}
	return tiff
}

// exifSegment is an APP1 segment holding tiff after the Exif header; segment is any APP segment.
func exifSegment(tiff []byte) []byte { return segment(0xE1, append([]byte("Exif\x00\x00"), tiff...)) }

func segment(marker byte, payload []byte) []byte {
	return append([]byte{0xFF, marker, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}, payload...)
}

// withSegments is data, a JPEG, with segments put right after its SOI.
func withSegments(data []byte, segments ...[]byte) []byte {
	out := []byte{0xFF, 0xD8}
	for _, s := range segments {
		out = append(out, s...)
	}
	return append(out, data[2:]...)
}

// quadrants is a picture of width by height whose four quarters are plain colours, far apart: the corner each ends in
// tells every turn and mirror apart.
var quadrantColours = [2][2]color.RGBA{{{230, 20, 20, 255}, {20, 210, 20, 255}}, {{20, 20, 230, 255}, {240, 240, 240, 255}}}

func quadrants(width, height int) *image.RGBA {
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			picture.Set(x, y, quadrantColours[y*2/height][x*2/width])
		}
	}
	return picture
}

// closeTo says whether got is want, give or take what a JPEG's encoding changes.
func closeTo(got color.Color, want color.RGBA) bool {
	r, g, b, _ := got.RGBA()
	for _, d := range []int{int(r>>8) - int(want.R), int(g>>8) - int(want.G), int(b>>8) - int(want.B)} {
		if d < -40 || d > 40 {
			return false
		}
	}
	return true
}

// cleanJPEG is cleanPhoto's picture for data, decoded again.
func cleanJPEG(t *testing.T, data []byte) image.Image {
	t.Helper()
	clean, ext, status, why := cleanPhoto("image/jpeg", data)
	if why != "" || ext != ".jpg" {
		t.Fatalf("cleanPhoto: %d %q %q", status, why, ext)
	}
	picture, err := jpeg.Decode(bytes.NewReader(clean))
	if err != nil {
		t.Fatal(err)
	}
	return picture
}

// A phone's portrait photo, kept landscape by its camera with EXIF Orientation 6, comes out of cleanPhoto portrait and
// upright: the sky on top, the sun at the top left. The staged file is the turned one.
func TestAPortraitExif6PhotoComesOutUpright(t *testing.T) {
	turnOn(t, &photoOn)
	// The scene, upright: 48 wide, 64 tall, blue sky over green ground, a red sun in the top left quarter.
	sky, ground, sun := color.RGBA{30, 60, 220, 255}, color.RGBA{30, 200, 40, 255}, color.RGBA{230, 30, 30, 255}
	// Orientation 6: the stored rows run down the scene's right side, so the stored columns run along its top. The
	// camera kept it 64 wide, 48 tall: the sky on the left, and the sun at the bottom left.
	stored := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			switch {
			case x < 32 && y >= 32:
				stored.Set(x, y, sun)
			case x < 32:
				stored.Set(x, y, sky)
			default:
				stored.Set(x, y, ground)
			}
		}
	}
	data := orientedJPEG(t, stored, binary.BigEndian, 3, 1, 6)
	picture := cleanJPEG(t, data)
	if size := picture.Bounds().Size(); size != image.Pt(48, 64) {
		t.Fatalf("not portrait: %v", size)
	}
	for _, c := range []struct {
		x, y int
		want color.RGBA
		what string
	}{{8, 8, sun, "the sun, top left"}, {40, 8, sky, "the sky, top right"}, {24, 24, sky, "the sky, middle"},
		{8, 56, ground, "the ground, bottom left"}, {40, 56, ground, "the ground, bottom right"}} {
		if got := picture.At(c.x, c.y); !closeTo(got, c.want) {
			t.Errorf("%s: %v", c.what, got)
		}
	}
	// Through the stage route: the file kept is the upright one.
	d, _ := stageDeck(t)
	kept, err := os.ReadFile(stagedOK(t, d, "image/jpeg", data))
	if err != nil {
		t.Fatal(err)
	}
	if size, _, err := image.DecodeConfig(bytes.NewReader(kept)); err != nil || size.Width != 48 || size.Height != 64 {
		t.Errorf("the staged photo: %v %v", size, err)
	}
}

// Each of the 8 orientations comes out right, in either byte order. What's expected is worked out from the EXIF
// standard's own words for each value (where the stored picture's first row and first column are seen), not from the
// code's turns.
func TestEachOfTheEightExifOrientationsComesOutRight(t *testing.T) {
	turnOn(t, &photoOn)
	// The side the stored first row is seen on, then the side its first column is seen on (EXIF 2.3, Orientation).
	sides := map[int][2]string{1: {"top", "left"}, 2: {"top", "right"}, 3: {"bottom", "right"}, 4: {"bottom", "left"},
		5: {"left", "top"}, 6: {"right", "top"}, 7: {"right", "bottom"}, 8: {"left", "bottom"}}
	opposite := map[string]string{"top": "bottom", "bottom": "top", "left": "right", "right": "left"}
	const width, height = 64, 32
	stored := quadrants(width, height)
	for _, order := range []binary.ByteOrder{binary.BigEndian, binary.LittleEndian} {
		for orientation := 1; orientation <= 8; orientation++ {
			name := fmt.Sprintf("%v %d", order, orientation)
			if got := photoOrientation(orientedJPEG(t, stored, order, 3, 1, uint32(orientation))); got != orientation {
				t.Errorf("%s: read as %d", name, got)
			}
			picture := cleanJPEG(t, orientedJPEG(t, stored, order, 3, 1, uint32(orientation)))
			size := picture.Bounds().Size()
			if want := image.Pt(width, height); orientation >= 5 && size != image.Pt(height, width) || orientation < 5 && size != want {
				t.Errorf("%s: %v", name, size)
				continue
			}
			// Each stored quarter (its row half r, column half c) ends in the corner of the sides its rows and columns
			// are seen on.
			for r := range 2 {
				for c := range 2 {
					rowSide, columnSide := sides[orientation][0], sides[orientation][1]
					if r == 1 {
						rowSide = opposite[rowSide]
					}
					if c == 1 {
						columnSide = opposite[columnSide]
					}
					across, down := 0, 0
					for _, side := range []string{rowSide, columnSide} {
						switch side {
						case "right":
							across = 1
						case "bottom":
							down = 1
						}
					}
					x, y := (2*across+1)*size.X/4, (2*down+1)*size.Y/4
					if got := picture.At(x, y); !closeTo(got, quadrantColours[r][c]) {
						t.Errorf("%s: the stored quarter %d,%d isn't at %d,%d: %v", name, r, c, x, y, got)
					}
				}
			}
		}
	}
}

// An orientation that isn't there, isn't one SHORT from 1 to 8, or lies outside its segment leaves the picture as it
// is (it is never refused for it), and nothing out of bounds is read: every cut of the block is tried.
func TestAnExifOrientationThatCantBeReadLeavesThePictureAsItIs(t *testing.T) {
	turnOn(t, &photoOn)
	stored := quadrants(64, 32)
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, stored, nil); err != nil {
		t.Fatal(err)
	}
	be, le := binary.BigEndian, binary.LittleEndian
	six := orientationTIFF(be, 3, 1, 6)
	farIFD := bytes.Clone(six)
	be.PutUint32(farIFD[4:], 0xFFFFFFF0)
	manyEntries := bytes.Clone(six)
	be.PutUint16(manyEntries[8:], 0xFFFF)
	manyOthers := bytes.Clone(manyEntries)
	be.PutUint16(manyOthers[22:], 0x0113)
	xmp := segment(0xE1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta tiff:Orientation=\"6\"/>"))
	for _, c := range []struct {
		name string
		data []byte
		want int
	}{
		{"no EXIF", plain.Bytes(), 1},
		{"orientation 1", orientedJPEG(t, stored, be, 3, 1, 1), 1},
		{"orientation 0", orientedJPEG(t, stored, be, 3, 1, 0), 1},
		{"orientation 9", orientedJPEG(t, stored, be, 3, 1, 9), 1},
		{"orientation 6 as a LONG", orientedJPEG(t, stored, le, 4, 1, 6), 1},
		{"orientation 6, count 2", orientedJPEG(t, stored, le, 3, 2, 6), 1},
		{"IFD0 past the end", withSegments(plain.Bytes(), exifSegment(farIFD)), 1},
		{"more entries than the segment holds, no orientation", withSegments(plain.Bytes(), exifSegment(manyOthers)), 1},
		{"more entries than the segment holds, the orientation inside it", withSegments(plain.Bytes(), exifSegment(manyEntries)), 6},
		{"no byte order", withSegments(plain.Bytes(), exifSegment(append([]byte("XX"), six[2:]...))), 1},
		{"Exif's header misspelt", withSegments(plain.Bytes(), segment(0xE1, append([]byte("Exif\x00X"), six...))), 1},
		{"in an APP2", withSegments(plain.Bytes(), segment(0xE2, append([]byte("Exif\x00\x00"), six...))), 1},
		{"XMP's orientation", withSegments(plain.Bytes(), xmp), 1},
		{"XMP first, then EXIF", withSegments(plain.Bytes(), xmp, exifSegment(six)), 6},
		{"after an APP0 and fill bytes", withSegments(plain.Bytes(), segment(0xE0, []byte("JFIF\x00\x01\x02")), []byte{0xFF}, exifSegment(six)), 6},
		{"the first Exif segment counts", withSegments(plain.Bytes(), exifSegment(orientationTIFF(be, 3, 1, 3)), exifSegment(six)), 3},
	} {
		if got := photoOrientation(c.data); got != c.want {
			t.Errorf("%s: %d", c.name, got)
		}
		picture := cleanJPEG(t, c.data)
		if c.want == 1 && (picture.Bounds().Size() != image.Pt(64, 32) || !closeTo(picture.At(16, 8), quadrantColours[0][0])) {
			t.Errorf("%s: turned", c.name)
		}
	}
	// RT126IMG2B N1: a segment whose length can't even hold itself ends the walk, never sliced (the Exif after it
	// unread), though the picture is no JPEG to decode then.
	for _, length := range []byte{0, 1} {
		if got := photoOrientation(withSegments(plain.Bytes(), []byte{0xFF, 0xE1, 0x00, length}, exifSegment(six))); got != 1 {
			t.Errorf("an APP1 of length %d: %d", length, got)
		}
	}
	// After the first scan, an Exif segment is pixels, not a tag.
	scan := bytes.Index(plain.Bytes(), []byte{0xFF, 0xDA})
	late := append(append(bytes.Clone(plain.Bytes()[:scan]), []byte{0xFF, 0xDA, 0x00, 0x02}...), exifSegment(six)...)
	if got := photoOrientation(late); got != 1 {
		t.Errorf("an Exif segment after the scan: %d", got)
	}
	// A segment whose length runs past the data.
	if got := photoOrientation(withSegments(plain.Bytes(), exifSegment(six))[:30]); got != 1 {
		t.Errorf("a segment cut short: %d", got)
	}
	// Every cut of the TIFF block, in its own whole segment: never a panic; 6 only once the entry is all there.
	for _, order := range []binary.ByteOrder{be, le} {
		tiff := orientationTIFF(order, 3, 1, 6)
		for cut := range len(tiff) + 1 {
			want := 1
			if cut >= 22+12 {
				want = 6
			}
			if got := photoOrientation(withSegments(plain.Bytes(), exifSegment(tiff[:cut]))); got != want {
				t.Errorf("%v cut at %d: %d", order, cut, got)
			}
		}
	}
	// A kind of picture the JPEG decoder doesn't give is refused rather than kept sideways.
	if upright(image.NewNRGBA(image.Rect(0, 0, 4, 2)), 6) != nil {
		t.Error("an NRGBA picture turned")
	}
}

// Each kind of picture the JPEG decoder gives (YCbCr, grey, CMYK, Adobe RGB) is turned, sample for sample, and a
// picture whose bounds don't start at 0, 0 too.
func TestEveryKindOfDecodedJPEGIsTurned(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(2, 3, 6, 5), image.YCbCrSubsampleRatio420)
	for i := range ycc.Y {
		ycc.Y[i] = uint8(10 + i)
	}
	for i := range ycc.Cb {
		ycc.Cb[i], ycc.Cr[i] = uint8(100+i), uint8(200+i)
	}
	grey := image.NewGray(image.Rect(0, 0, 4, 2))
	cmyk := image.NewCMYK(image.Rect(0, 0, 4, 2))
	rgba := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for i := range grey.Pix {
		grey.Pix[i] = uint8(i + 1)
	}
	for i := range cmyk.Pix {
		cmyk.Pix[i], rgba.Pix[i] = uint8(i+1), uint8(i+1)
	}
	for _, stored := range []image.Image{ycc, grey, cmyk, rgba} {
		b := stored.Bounds()
		// Orientation 6: the stored picture's top left pixel is seen at the top right, its bottom left at the top left.
		turned := upright(stored, 6)
		if turned == nil || turned.Bounds() != image.Rect(0, 0, b.Dy(), b.Dx()) {
			t.Errorf("%T: %v", stored, turned)
			continue
		}
		for _, c := range []struct{ sx, sy, x, y int }{{0, 0, b.Dy() - 1, 0}, {0, b.Dy() - 1, 0, 0}, {b.Dx() - 1, 0, b.Dy() - 1, b.Dx() - 1}, {1, 0, b.Dy() - 1, 1}} {
			if want, got := stored.At(b.Min.X+c.sx, b.Min.Y+c.sy), turned.At(c.x, c.y); want != got {
				t.Errorf("%T: stored %d,%d is %v, upright %d,%d is %v", stored, c.sx, c.sy, want, c.x, c.y, got)
			}
		}
		if upright(stored, 1) != stored || upright(stored, 9) != stored {
			t.Errorf("%T: turned for 1 or 9", stored)
		}
	}
}

// Turning keeps a second copy of the pixels while the first is held, so it counts toward the memory a picture may
// take: a 12 MP progressive JPEG fits as it is, and is refused from its header when it would also be turned.
func TestTurningAPhotoCountsTheMemoryItTakes(t *testing.T) {
	turnOn(t, &photoOn)
	base := withJPEGSize(t, testJPEG(t), 4000, 3000)
	progressive := bytes.Clone(base)
	progressive[bytes.Index(progressive, []byte{0xFF, 0xC0})+1] = 0xC2
	turned := withSegments(progressive, exifSegment(orientationTIFF(binary.BigEndian, 3, 1, 6)))
	// As it is, it passes the header's checks (and its made-up pixels then can't be read).
	if _, _, status, says := cleanPhoto("image/jpeg", progressive); status != http.StatusBadRequest || says != photoUnread {
		t.Errorf("12 MP progressive, as it is: %d %q", status, says)
	}
	if _, _, status, says := cleanPhoto("image/jpeg", turned); status != http.StatusRequestEntityTooLarge || says != photoTooHeavy {
		t.Errorf("12 MP progressive, to be turned: %d %q", status, says)
	}
	size := image.Config{Width: 4000, Height: 3000, ColorModel: color.YCbCrModel}
	if turnedMemory(size, 1) != 0 || turnedMemory(size, 0) != 0 || turnedMemory(size, 6) != 4000*3000*3 {
		t.Error("turnedMemory")
	}
	// A baseline JPEG at the most pixels, of any colour model the decoder gives, still fits turned.
	for _, model := range []color.Model{color.YCbCrModel, color.GrayModel, color.CMYKModel, color.RGBAModel} {
		most := image.Config{Width: 5000, Height: 5000, ColorModel: model}
		if photoMemory(most, false)+turnedMemory(most, 8) > photoMemoryMost {
			t.Errorf("%T at 25 MP, turned, doesn't fit", model)
		}
	}
}
