package handlers

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// gradientImage 生成一张带渐变的测试图片
func gradientImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: uint8(x + y), A: 0xFF})
		}
	}
	return img
}

func TestResizeToFitKeepsAspectRatio(t *testing.T) {
	got := resizeToFit(gradientImage(3200, 2000), 800)
	if w, h := got.Bounds().Dx(), got.Bounds().Dy(); w != 800 || h != 500 {
		t.Fatalf("expect 800x500, got %dx%d", w, h)
	}
	// 竖图按长边缩放
	got = resizeToFit(gradientImage(1000, 2000), 800)
	if w, h := got.Bounds().Dx(), got.Bounds().Dy(); h != 800 || w != 400 {
		t.Fatalf("expect 400x800, got %dx%d", w, h)
	}
}

func TestGenerateThumb(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradientImage(1600, 1200)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.png"), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "small.png"), func() []byte {
		var b bytes.Buffer
		png.Encode(&b, gradientImage(200, 120))
		return b.Bytes()
	}(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.png"), []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}

	if !generateThumb(dir, "big.png") {
		t.Fatal("a large image should get a thumbnail")
	}
	f, err := os.Open(thumbPath(dir, "big.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	thumb, err := jpeg.Decode(f)
	if err != nil {
		t.Fatalf("thumbnail must be a decodable JPEG: %v", err)
	}
	if w, h := thumb.Bounds().Dx(), thumb.Bounds().Dy(); w != 800 || h != 600 {
		t.Fatalf("expect 800x600 thumbnail, got %dx%d", w, h)
	}

	// 本身就很小的图片、无法解码的文件不生成缩略图，调用方回退原图
	if generateThumb(dir, "small.png") {
		t.Fatal("images within the size limit do not need a thumbnail")
	}
	if generateThumb(dir, "broken.png") {
		t.Fatal("undecodable files must not produce a thumbnail")
	}
	if generateThumb(dir, "missing.png") {
		t.Fatal("missing files must not produce a thumbnail")
	}
}

func TestThumbFilename(t *testing.T) {
	if name, ok := thumbFilename("thumbs/a.png"); !ok || name != "a.png" {
		t.Fatalf("expect a.png, got %q %v", name, ok)
	}
	for _, p := range []string{"a.png", "thumbs", "thumbs/", "other/a.png", "thumbs/sub/a.png"} {
		if _, ok := thumbFilename(p); ok {
			t.Fatalf("%q should not be treated as a thumbnail path", p)
		}
	}
}

// jpegSegment 构造一个带长度前缀的 JPEG 段
func jpegSegment(marker byte, payload []byte) []byte {
	out := []byte{0xFF, marker, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	return append(out, payload...)
}

// exifPayload 构造只含方向标记的最小 EXIF 数据（小端）
func exifPayload(orientation uint16) []byte {
	payload := append([]byte("Exif\x00\x00"), []byte{
		'I', 'I', 0x2A, 0x00, // 字节序与魔数
		0x08, 0x00, 0x00, 0x00, // 第一个 IFD 的偏移
		0x01, 0x00, // 条目数
		0x12, 0x01, // 方向标记
		0x03, 0x00, // 类型 SHORT
		0x01, 0x00, 0x00, 0x00, // 数量
		0x00, 0x00, 0x00, 0x00, // 值（下方写入）
		0x00, 0x00, 0x00, 0x00, // 下一个 IFD 的偏移
	}...)
	binary.LittleEndian.PutUint16(payload[len(payload)-8:], orientation)
	return payload
}

// jpegWithSegments 在最小 JPEG 的头部插入若干段
func jpegWithSegments(t *testing.T, segments ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, gradientImage(16, 16), nil); err != nil {
		t.Fatal(err)
	}
	src := buf.Bytes()
	out := append([]byte{}, src[:2]...)
	for _, seg := range segments {
		out = append(out, seg...)
	}
	return append(out, src[2:]...)
}

func TestStripJPEGMetadataRemovesExifAndXmp(t *testing.T) {
	src := jpegWithSegments(t,
		jpegSegment(0xE1, exifPayload(1)),
		jpegSegment(0xE1, append([]byte("http://ns.adobe.com/xap/1.0/\x00"), []byte("<x:xmpmeta/>")...)),
		jpegSegment(0xFE, []byte("comment")),
	)
	out := stripJPEGMetadata(src)
	if out == nil {
		t.Fatal("valid JPEG should be processed")
	}
	if bytes.Contains(out, []byte("Exif\x00\x00")) || bytes.Contains(out, []byte("xmp/1.0")) {
		t.Fatal("Exif and XMP segments must be removed")
	}
	if !bytes.Contains(out, []byte("comment")) {
		t.Fatal("other segments must be kept")
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("stripped JPEG must stay decodable: %v", err)
	}
	// 像素数据不重新编码：压缩数据部分与原文件完全一致
	sos := func(b []byte) []byte { return b[bytes.Index(b, []byte{0xFF, 0xDA})-2:] }
	if !bytes.Equal(sos(out), sos(src)) {
		t.Fatal("compressed image data must not be altered")
	}
}

func TestStripJPEGMetadataKeepsRotatedPhotos(t *testing.T) {
	// 依赖 EXIF 方向标记才能正立显示的照片：保留整个文件，否则会横躺
	src := jpegWithSegments(t, jpegSegment(0xE1, exifPayload(6)))
	if got := stripJPEGMetadata(src); got != nil {
		t.Fatal("JPEG with a non-default orientation must be left untouched")
	}
	// 方向标记损坏、无法判断时同样保留
	src = jpegWithSegments(t, jpegSegment(0xE1, append([]byte("Exif\x00\x00"), []byte("garbage")...)))
	if got := stripJPEGMetadata(src); got != nil {
		t.Fatal("unreadable EXIF must not be stripped")
	}
}

func TestStripJPEGMetadataRejectsMalformedInput(t *testing.T) {
	if got := stripJPEGMetadata([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00}); got != nil {
		t.Fatal("truncated data must be rejected")
	}
	if got := stripJPEGMetadata([]byte{0xFF, 0xD8, 0x00, 0x00, 0x00, 0x00}); got != nil {
		t.Fatal("data without a marker must be rejected")
	}
}

// pngChunk 构造一个带 CRC 的 PNG 块
func pngChunk(kind string, data []byte) []byte {
	out := make([]byte, 12+len(data))
	binary.BigEndian.PutUint32(out, uint32(len(data)))
	copy(out[4:], kind)
	copy(out[8:], data)
	binary.BigEndian.PutUint32(out[8+len(data):], crc32.ChecksumIEEE(append([]byte(kind), data...)))
	return out
}

func TestStripPNGMetadata(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, gradientImage(8, 8)); err != nil {
		t.Fatal(err)
	}
	src := buf.Bytes()

	// 在 IHDR 之后插入 Exif 与说明文本块（块结构：长度 4 字节 + 类型 4 字节 + 数据 + CRC 4 字节）
	typeIdx := bytes.Index(src, []byte("IHDR"))
	end := typeIdx + 8 + int(binary.BigEndian.Uint32(src[typeIdx-4:]))
	withMeta := append([]byte{}, src[:end]...)
	withMeta = append(withMeta, pngChunk("eXIf", exifPayload(1))...)
	withMeta = append(withMeta, pngChunk("tEXt", []byte("Comment\x00secret"))...)
	withMeta = append(withMeta, src[end:]...)
	if _, err := png.Decode(bytes.NewReader(withMeta)); err != nil {
		t.Fatalf("test fixture must be a valid PNG: %v", err)
	}
	t.Logf("fixture size %d, IHDR ends at %d, chunk types: %q", len(withMeta), end, func() []string {
		var kinds []string
		for i := 8; i+8 <= len(withMeta); {
			kinds = append(kinds, string(withMeta[i+4:i+8]))
			i += 12 + int(binary.BigEndian.Uint32(withMeta[i:i+4]))
		}
		return kinds
	}())

	out := stripPNGMetadata(withMeta)
	if out == nil {
		t.Fatal("valid PNG should be processed")
	}
	if bytes.Contains(out, []byte("eXIf")) || bytes.Contains(out, []byte("secret")) {
		t.Fatal("metadata chunks must be removed")
	}
	if !bytes.Contains(out, []byte("IHDR")) || !bytes.Contains(out, []byte("IDAT")) {
		t.Fatal("image and header chunks must be kept")
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("stripped PNG must stay decodable: %v", err)
	}
	if stripPNGMetadata([]byte{0x89, 'P', 'N', 'G', 1, 2, 3, 4, 5}) != nil {
		t.Fatal("truncated PNG must be rejected")
	}
}

func TestStripImageMetadataFile(t *testing.T) {
	dir := t.TempDir()

	// 不支持的格式：保持不变
	gifLike := filepath.Join(dir, "a.webp")
	os.WriteFile(gifLike, []byte("RIFF....WEBPVP8 "), 0o600)
	if err := stripImageMetadata(gifLike); err != nil {
		t.Fatalf("unsupported formats must be skipped silently: %v", err)
	}

	jpg := filepath.Join(dir, "b.jpg")
	os.WriteFile(jpg, jpegWithSegments(t, jpegSegment(0xE1, exifPayload(1))), 0o600)
	if err := stripImageMetadata(jpg); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(jpg)
	if bytes.Contains(data, []byte("Exif\x00\x00")) {
		t.Fatal("metadata should be removed from the file on disk")
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("file on disk must stay decodable: %v", err)
	}
}
