package trackers

// OCR for simple text captchas (torrent.by's captcha_no_bd.png: 100×40, 4 characters of clean coloured text on a
// white background, no noise). The image is thresholded to black and white, then read by tesseract.

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"strings"
)

// ocrCaptcha reads the characters of a simple captcha image (a PNG). Empty string on any failure.
func ocrCaptcha(imgBytes []byte) string {
	img, err := png.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return ""
	}
	bw := threshold(img, 180)
	f, err := os.CreateTemp("", "captcha-*.png")
	if err != nil {
		return ""
	}
	defer os.Remove(f.Name())
	if err := png.Encode(f, bw); err != nil {
		f.Close()
		return ""
	}
	f.Close()
	out, err := exec.Command("tesseract", f.Name(), "stdout", "--psm", "7",
		"-c", "tessedit_char_whitelist=0123456789abcdefghijklmnopqrstuvwxyz").Output()
	if err != nil {
		return ""
	}
	code := strings.TrimSpace(strings.ToLower(string(out)))
	code = strings.ReplaceAll(code, " ", "")
	return code
}

// threshold: pixels darker than cutoff → black, the rest → white.
func threshold(img image.Image, cutoff uint32) *image.Gray {
	b := img.Bounds()
	bw := image.NewGray(b)
	limit := cutoff * 257 // 0–255 → 0–65535
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			gray := (r*299 + g*587 + bl*114) / 1000
			if gray > limit {
				bw.SetGray(x, y, color.Gray{Y: 255})
			} else {
				bw.SetGray(x, y, color.Gray{Y: 0})
			}
		}
	}
	return bw
}
