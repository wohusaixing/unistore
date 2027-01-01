// Package appicon extracts installed-application icons as PNG bytes. It never
// fails callers: when no icon can be extracted it returns a generated default
// application icon.
package appicon

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"unistore/internal/inventory"
)

var (
	modShell32             = windows.NewLazySystemDLL("shell32.dll")
	modUser32              = windows.NewLazySystemDLL("user32.dll")
	modGdi32               = windows.NewLazySystemDLL("gdi32.dll")
	procSHGetFileInfoW     = modShell32.NewProc("SHGetFileInfoW")
	procDestroyIcon        = modUser32.NewProc("DestroyIcon")
	procGetDC              = modUser32.NewProc("GetDC")
	procReleaseDC          = modUser32.NewProc("ReleaseDC")
	procDrawIconEx         = modUser32.NewProc("DrawIconEx")
	procCreateCompatibleDC = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC           = modGdi32.NewProc("DeleteDC")
	procCreateDIBSection   = modGdi32.NewProc("CreateDIBSection")
	procSelectObject       = modGdi32.NewProc("SelectObject")
	procDeleteObject       = modGdi32.NewProc("DeleteObject")
	shgfiIcon              = 0x000000100
	shgfiLargeIcon         = 0x000000000
	diNormal               = 0x0003
	cache                  sync.Map // app signature -> []byte PNG
	defaultPNGOnce         sync.Once
	defaultPNGBytes        []byte
)

type shFileInfo struct {
	hIcon         uintptr
	iIcon         int32
	dwAttributes  uint32
	szDisplayName [260]uint16
	szTypeName    [80]uint16
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

// DefaultPNG returns a generated generic application icon.
func DefaultPNG() []byte {
	defaultPNGOnce.Do(func() {
		defaultPNGBytes = makeDefaultIcon(32)
	})
	return defaultPNGBytes
}

// PNG returns a real icon for the app when one can be extracted, otherwise the
// default icon. Results are cached in memory by app identity and icon inputs.
func PNG(app inventory.App) []byte {
	key := strings.Join([]string{app.ID, app.DisplayIcon, app.InstallLocation, app.UninstallString, app.QuietUninstallString}, "|")
	if v, ok := cache.Load(key); ok {
		return v.([]byte)
	}
	data := DefaultPNG()
	for _, cand := range CandidatePaths(app) {
		if pngBytes, err := extractPNG(cand); err == nil && len(pngBytes) > 0 {
			data = pngBytes
			break
		}
	}
	cache.Store(key, data)
	return data
}

// CandidatePaths returns existing executable/icon files to try for the app, in
// priority order: DisplayIcon, main exe under InstallLocation, uninstall exe.
func CandidatePaths(app inventory.App) []string {
	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			return
		}
		for _, existing := range out {
			if strings.EqualFold(existing, p) {
				return
			}
		}
		out = append(out, p)
	}
	if p := cleanIconPath(app.DisplayIcon); p != "" {
		add(p)
	}
	if loc := strings.TrimSpace(os.ExpandEnv(app.InstallLocation)); loc != "" {
		if st, err := os.Stat(loc); err == nil {
			if st.IsDir() {
				add(findMainExe(loc, app.Name))
			} else {
				add(loc)
			}
		}
	}
	for _, raw := range []string{app.UninstallString, app.QuietUninstallString} {
		add(cleanCommandExe(raw))
	}
	return out
}

// cleanIconPath turns a registry DisplayIcon value into a filesystem path,
// stripping quotes and a trailing ",0" / ",-123" icon index.
func cleanIconPath(raw string) string {
	raw = strings.TrimSpace(os.ExpandEnv(raw))
	if raw == "" {
		return ""
	}
	raw = strings.TrimPrefix(raw, "@")
	if strings.HasPrefix(raw, `"`) {
		if end := strings.Index(raw[1:], `"`); end >= 0 {
			raw = raw[1 : 1+end]
		}
	}
	if idx := strings.LastIndex(raw, ","); idx > 0 && isNumericSuffix(raw[idx+1:]) {
		raw = raw[:idx]
	}
	return strings.Trim(strings.TrimSpace(raw), `"`)
}

func isNumericSuffix(s string) bool {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "-")
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func cleanCommandExe(raw string) string {
	raw = strings.TrimSpace(os.ExpandEnv(raw))
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, `"`) {
		if end := strings.Index(raw[1:], `"`); end >= 0 {
			return strings.TrimSpace(raw[1 : 1+end])
		}
	}
	lower := strings.ToLower(raw)
	if idx := strings.Index(lower, ".exe"); idx >= 0 {
		return strings.TrimSpace(raw[:idx+4])
	}
	if fields := strings.Fields(raw); len(fields) > 0 {
		return fields[0]
	}
	return ""
}

func findMainExe(dir, appName string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	want := strings.ToLower(strings.TrimSpace(appName))
	best, bestScore := "", -1
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".exe") {
			continue
		}
		base := strings.ToLower(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
		if strings.HasPrefix(base, "unins") || strings.Contains(base, "uninstall") || base == "setup" || strings.HasPrefix(base, "update") {
			continue
		}
		score := 0
		if want != "" && base == want {
			score += 100
		}
		if want != "" && (strings.Contains(base, want) || strings.Contains(want, base)) {
			score += 50
		}
		if strings.Contains(base, "app") || strings.Contains(base, "main") {
			score += 5
		}
		if score > bestScore {
			bestScore = score
			best = filepath.Join(dir, entry.Name())
		}
	}
	return best
}

func extractPNG(path string) ([]byte, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var info shFileInfo
	r1, _, callErr := procSHGetFileInfoW.Call(
		uintptr(unsafe.Pointer(pathPtr)), 0,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info),
		uintptr(shgfiIcon|shgfiLargeIcon),
	)
	if r1 == 0 || info.hIcon == 0 {
		return nil, fmt.Errorf("SHGetFileInfoW(%s): %v", path, callErr)
	}
	defer procDestroyIcon.Call(info.hIcon)
	return hiconPNG(info.hIcon)
}

// hiconPNG draws the HICON with DrawIconEx onto a 32bpp top-down DIB section.
// Reading pixels back from that DIB is reliable for shell icons, whereas
// GetDIBits on the icon's internal color bitmap produced all-black pixels.
func hiconPNG(hicon uintptr) ([]byte, error) {
	const size = 32
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, errors.New("GetDC failed")
	}
	defer procReleaseDC.Call(0, screenDC)
	hdc, _, _ := procCreateCompatibleDC.Call(screenDC)
	if hdc == 0 {
		return nil, errors.New("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(hdc)

	bi := bitmapInfoHeader{
		biSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		biWidth:       size,
		biHeight:      -size,
		biPlanes:      1,
		biBitCount:    32,
		biCompression: 0, // BI_RGB
	}
	var bits unsafe.Pointer
	hbm, _, callErr := procCreateDIBSection.Call(
		hdc, uintptr(unsafe.Pointer(&bi)), 0,
		uintptr(unsafe.Pointer(&bits)), 0, 0,
	)
	if hbm == 0 || bits == nil {
		return nil, fmt.Errorf("CreateDIBSection: %v", callErr)
	}
	defer procDeleteObject.Call(hbm)
	old, _, _ := procSelectObject.Call(hdc, hbm)
	if old != 0 {
		defer procSelectObject.Call(hdc, old)
	}
	pixels := unsafe.Slice((*byte)(bits), size*size*4)
	clear(pixels)
	r1, _, callErr := procDrawIconEx.Call(hdc, 0, 0, hicon, size, size, 0, 0, uintptr(diNormal))
	if r1 == 0 {
		return nil, fmt.Errorf("DrawIconEx: %v", callErr)
	}

	img := image.NewRGBA(image.Rect(0, 0, size, size))
	hasAlpha, hasColor := false, false
	for i := 0; i+3 < len(pixels); i += 4 {
		b, g, r, a := pixels[i], pixels[i+1], pixels[i+2], pixels[i+3]
		if a != 0 {
			hasAlpha = true
		}
		if r != 0 || g != 0 || b != 0 {
			hasColor = true
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = r, g, b, a
	}
	if !hasColor {
		return nil, errors.New("icon rendered empty")
	}
	if !hasAlpha {
		// GDI drawing without an alpha channel leaves transparent background at
		// RGB 0 and icon pixels filled. Treat non-black pixels as opaque.
		for i := 0; i+3 < len(pixels); i += 4 {
			if pixels[i] != 0 || pixels[i+1] != 0 || pixels[i+2] != 0 {
				img.Pix[i+3] = 255
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func makeDefaultIcon(size int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	radius := float64(size) * 0.22
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			alpha := roundedAlpha(float64(x), float64(y), 0, 0, float64(size), float64(size), radius)
			if alpha <= 0 {
				continue
			}
			t := float64(y) / float64(size-1)
			c := color.RGBA{
				R: uint8(37 + 22*(1-t)),
				G: uint8(99 + 25*(1-t)),
				B: uint8(235 + 12*(1-t)),
				A: uint8(255 * alpha),
			}
			blendPixel(img, x, y, c)
		}
	}
	pad := size * 7 / 32
	gap := size * 3 / 32
	cell := (size - 2*pad - gap) / 2
	cellRadius := float64(size) * 0.045
	for _, pos := range [][2]int{{pad, pad}, {pad + cell + gap, pad}, {pad, pad + cell + gap}, {pad + cell + gap, pad + cell + gap}} {
		for y := pos[1] - 1; y <= pos[1]+cell; y++ {
			for x := pos[0] - 1; x <= pos[0]+cell; x++ {
				if x < 0 || y < 0 || x >= size || y >= size {
					continue
				}
				alpha := roundedAlpha(float64(x), float64(y), float64(pos[0]), float64(pos[1]), float64(cell), float64(cell), cellRadius)
				if alpha > 0 {
					blendPixel(img, x, y, color.RGBA{R: 255, G: 255, B: 255, A: uint8(255 * alpha)})
				}
			}
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return out.Bytes()
}

func roundedAlpha(px, py, x0, y0, w, h, r float64) float64 {
	cx, cy := x0+w/2, y0+h/2
	dx := math.Abs(px+0.5-cx) - (w/2 - r)
	dy := math.Abs(py+0.5-cy) - (h/2 - r)
	if dx < 0 {
		dx = 0
	}
	if dy < 0 {
		dy = 0
	}
	d := math.Sqrt(dx*dx+dy*dy) - r
	if d <= -0.7 {
		return 1
	}
	if d >= 0.7 {
		return 0
	}
	return 0.5 - d/1.4
}

func blendPixel(img *image.RGBA, x, y int, src color.RGBA) {
	if src.A == 0 {
		return
	}
	i := img.PixOffset(x, y)
	if src.A == 255 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src.R, src.G, src.B, 255
		return
	}
	sa := float64(src.A) / 255
	da := float64(img.Pix[i+3]) / 255
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	for k, sc := range []uint8{src.R, src.G, src.B} {
		dst := float64(img.Pix[i+k])
		out := (float64(sc)*sa + dst*da*(1-sa)) / outA
		img.Pix[i+k] = uint8(math.Round(out))
	}
	img.Pix[i+3] = uint8(math.Round(outA * 255))
}
