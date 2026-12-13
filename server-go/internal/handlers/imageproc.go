package handlers

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // 注册 GIF 解码器，用于生成缩略图
	"image/jpeg"
	_ "image/png" // 注册 PNG 解码器，用于生成缩略图
	"io"
	"os"
	"path/filepath"
)

// 图片后处理：缩略图生成与元数据清理
//
// 列表页若直接加载原图，单张十几 MB 的图片会让图库页非常缓慢，
// 因此在上传时生成缩略图，旧图片在首次访问缩略图时按需补生成。
const (
	// thumbDirName 缩略图子目录（位于上传目录内）
	thumbDirName = "thumbs"
	// thumbMaxEdge 缩略图长边上限（像素）
	thumbMaxEdge = 800
	// thumbJPEGQuality 缩略图 JPEG 质量
	thumbJPEGQuality = 80
	// maxThumbPixels 超过该像素数的图片不生成缩略图：解码需要的内存过大，直接回退到原图
	maxThumbPixels = 25_000_000
)

// thumbSem 限制同时进行的缩略图生成数量，控制按需补生成时的内存峰值
var thumbSem = make(chan struct{}, 2)

// thumbPath 返回缩略图文件路径。缩略图统一为 JPEG 内容，但沿用原文件名，便于与图片记录对应
func thumbPath(uploadDir, filename string) string {
	return filepath.Join(uploadDir, thumbDirName, filename)
}

// thumbFilename 判断文件接口请求的路径是否指向缩略图，是则返回对应的原文件名
func thumbFilename(relPath string) (string, bool) {
	dir, base := filepath.Split(relPath)
	if filepath.Clean(dir) != thumbDirName || base == "" {
		return "", false
	}
	return base, true
}

// generateThumb 为上传目录中的一张图片生成缩略图
//
// 图片比缩略图上限还小、格式无法解码或像素数超限时返回 false，调用方回退到原图
func generateThumb(uploadDir, filename string) bool {
	src := filepath.Join(uploadDir, filename)
	f, err := os.Open(src)
	if err != nil {
		return false
	}
	defer f.Close()

	// 先读取尺寸，超限的图片不做完整解码
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxThumbPixels {
		return false
	}
	if cfg.Width <= thumbMaxEdge && cfg.Height <= thumbMaxEdge {
		return false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return false
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, resizeToFit(img, thumbMaxEdge), &jpeg.Options{Quality: thumbJPEGQuality}); err != nil {
		return false
	}
	return writeFileAtomic(thumbPath(uploadDir, filename), buf.Bytes())
}

// resizeToFit 等比缩小图片，使长边不超过 maxEdge
// 采用区域平均采样；透明区域与白色背景合成（JPEG 不支持透明通道）
func resizeToFit(src image.Image, maxEdge int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || (w <= maxEdge && h <= maxEdge) {
		return flatten(src)
	}
	scale := float64(maxEdge) / float64(max(w, h))
	tw := max(1, int(float64(w)*scale))
	th := max(1, int(float64(h)*scale))

	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		y0 := b.Min.Y + int(float64(y)/scale)
		y1 := b.Min.Y + max(y0-b.Min.Y+1, int(float64(y+1)/scale))
		if y1 > b.Max.Y {
			y1 = b.Max.Y
		}
		for x := 0; x < tw; x++ {
			x0 := b.Min.X + int(float64(x)/scale)
			x1 := b.Min.X + max(x0-b.Min.X+1, int(float64(x+1)/scale))
			if x1 > b.Max.X {
				x1 = b.Max.X
			}

			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					pr, pg, pb, pa := src.At(sx, sy).RGBA()
					r, g, bl, a, n = r+uint64(pr>>8), g+uint64(pg>>8), bl+uint64(pb>>8), a+uint64(pa>>8), n+1
				}
			}
			// 区域内取平均后与白色背景合成（JPEG 不支持透明通道）
			if n == 0 {
				continue
			}
			avgA := float64(a) / float64(n) / 255
			dst.SetRGBA(x, y, color.RGBA{
				R: compositeWhite(r, n, avgA),
				G: compositeWhite(g, n, avgA),
				B: compositeWhite(bl, n, avgA),
				A: 0xFF,
			})
		}
	}
	return dst
}

// compositeWhite 计算通道总和 sum 在 n 个像素上的平均值，再按不透明度 alpha 与白色背景合成
func compositeWhite(sum, n uint64, alpha float64) uint8 {
	v := float64(sum)/float64(n)*alpha + 255*(1-alpha)
	if v > 255 {
		v = 255
	}
	return uint8(v + 0.5)
}

// flatten 将图片绘制到白色背景上并返回
func flatten(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	return dst
}

// writeFileAtomic 先写临时文件再重命名，避免读到写了一半的文件
func writeFileAtomic(path string, data []byte) bool {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".thumb-*")
	if err != nil {
		return false
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpName)
		return false
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return false
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		// 并发请求可能已经生成了同名文件
		_, statErr := os.Stat(path)
		return statErr == nil
	}
	return true
}

// ============================================================
// 元数据清理
//
// 相机与手机拍摄的照片会在文件内记录拍摄时间、设备型号甚至 GPS 坐标，
// 图片以"隐私优先"定位对外提供直链时，这些信息会随文件一起泄露。
// 以下处理只移除元数据所在的段/块，不重新编码像素，因此是无损的。
// ============================================================

var (
	pngSignature = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	exifHeader   = []byte("Exif\x00\x00")
	xmpHeader    = []byte("http://ns.adobe.com/xap/1.0/\x00")
)

// stripImageMetadata 移除图片文件中的元数据（JPEG 的 Exif/XMP 段，PNG 的说明性块）
//
// 不支持的格式或结构不符合预期时保持原文件不变。
// 依赖 EXIF 方向信息才能正立显示的 JPEG 同样保持不变，否则照片会横躺。
func stripImageMetadata(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var out []byte
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		out = stripJPEGMetadata(data)
	case bytes.HasPrefix(data, pngSignature):
		out = stripPNGMetadata(data)
	default:
		return nil // GIF、WebP 等格式暂不处理
	}
	if len(out) == 0 || bytes.Equal(out, data) {
		return nil
	}
	if !writeFileAtomic(path, out) {
		return errors.New("failed to rewrite image without metadata")
	}
	return nil
}

// stripJPEGMetadata 移除 JPEG 中的 Exif 与 XMP 应用段，其余内容原样保留
// 返回 nil 表示结构不符合预期或存在方向依赖，调用方应保留原文件
func stripJPEGMetadata(src []byte) []byte {
	out := make([]byte, 0, len(src))
	out = append(out, src[0], src[1])
	for i := 2; i+4 <= len(src); {
		if src[i] != 0xFF {
			return nil
		}
		marker := src[i+1]
		if marker == 0xFF { // 填充字节
			i++
			continue
		}
		segLen := int(src[i+2])<<8 | int(src[i+3])
		if segLen < 2 {
			return nil
		}
		end := i + 2 + segLen
		if end > len(src) {
			return nil
		}
		if marker == 0xDA { // SOS：其后是压缩数据，直到文件结束
			return append(out, src[i:]...)
		}
		segment := src[i+4 : end]
		switch {
		case marker == 0xE1 && bytes.HasPrefix(segment, exifHeader):
			if orient, ok := exifOrientation(segment[len(exifHeader):]); !ok || orient != 1 {
				return nil
			}
		case marker == 0xE1 && bytes.HasPrefix(segment, xmpHeader):
			// XMP 段直接丢弃
		default:
			out = append(out, src[i:end]...)
		}
		i = end
	}
	return nil
}

// exifOrientation 读取 EXIF 的方向标记（tag 0x0112）。ok 为 false 表示无法解析
func exifOrientation(tiff []byte) (orient int, ok bool) {
	if len(tiff) < 8 {
		return 0, false
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0, false
	}
	if order.Uint16(tiff[2:]) != 42 {
		return 0, false
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd+2 > len(tiff) {
		return 0, false
	}
	count := int(order.Uint16(tiff[ifd:]))
	for n := 0; n < count; n++ {
		entry := ifd + 2 + n*12
		if entry+12 > len(tiff) {
			return 0, false
		}
		if order.Uint16(tiff[entry:]) != 0x0112 {
			continue
		}
		if order.Uint16(tiff[entry+2:]) != 3 { // SHORT
			return 0, false
		}
		return int(order.Uint16(tiff[entry+8:])), true
	}
	// 没有方向标记：浏览器按文件原有像素方向显示，不依赖 EXIF
	return 1, true
}

// stripPNGMetadata 移除 PNG 中的 Exif 与文本块，其余块（含图像数据与色彩配置）原样保留
func stripPNGMetadata(src []byte) []byte {
	out := make([]byte, 0, len(src))
	out = append(out, pngSignature...)
	for i := len(pngSignature); i < len(src); {
		if i+12 > len(src) {
			return nil
		}
		length := int(binary.BigEndian.Uint32(src[i:]))
		end := i + 12 + length
		if end > len(src) {
			return nil
		}
		switch string(src[i+4 : i+8]) {
		case "eXIf", "tEXt", "zTXt", "iTXt":
			// 说明性块，丢弃
		default:
			out = append(out, src[i:end]...)
		}
		i = end
	}
	return out
}
