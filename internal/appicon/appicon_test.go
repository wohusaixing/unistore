package appicon

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"unistore/internal/inventory"
)

func TestCleanIconPathAndCommand(t *testing.T) {
	cases := map[string]string{
		`"C:\Program Files\App\app.exe",0`:  `C:\Program Files\App\app.exe`,
		`C:\Program Files\App\app.exe,0`:    `C:\Program Files\App\app.exe`,
		`C:\Program Files\App\app.exe,-123`: `C:\Program Files\App\app.exe`,
		`"C:\Program Files\App\app.exe,0"`:  `C:\Program Files\App\app.exe`,
		`C:\Program Files\App\icon.ico`:     `C:\Program Files\App\icon.ico`,
		`  C:\App\thing.exe  `:              `C:\App\thing.exe`,
	}
	for input, want := range cases {
		if got := cleanIconPath(input); got != want {
			t.Errorf("cleanIconPath(%q)=%q want %q", input, got, want)
		}
	}
	if got := cleanCommandExe(`"C:\Program Files\App\unins000.exe" /SILENT`); got != `C:\Program Files\App\unins000.exe` {
		t.Errorf("cleanCommandExe=%q", got)
	}
	if got := cleanCommandExe(`C:\App\uninstall.exe /S`); got != `C:\App\uninstall.exe` {
		t.Errorf("cleanCommandExe=%q", got)
	}
}

func TestDefaultPNGIsValidAndUsedAsFallback(t *testing.T) {
	data := DefaultPNG()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("default PNG decode: %v", err)
	}
	if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
		t.Fatalf("default icon size=%v", img.Bounds().Size())
	}
	got := PNG(inventory.App{ID: "missing-app"})
	if !bytes.Equal(got, data) {
		t.Fatalf("missing app should use default icon")
	}
}

func TestCandidatePathsPreferDisplayIconAndMainExe(t *testing.T) {
	dir := t.TempDir()
	mainExe := filepath.Join(dir, "myapp.exe")
	uninstallExe := filepath.Join(dir, "unins000.exe")
	iconFile := filepath.Join(dir, "custom.ico")
	for _, p := range []string{mainExe, uninstallExe, iconFile} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app := inventory.App{
		Name:            "My App",
		InstallLocation: dir,
		DisplayIcon:     `"` + iconFile + `",0`,
		UninstallString: `"` + uninstallExe + `" /S`,
	}
	got := CandidatePaths(app)
	if len(got) != 3 || got[0] != iconFile || got[1] != mainExe || got[2] != uninstallExe {
		t.Fatalf("CandidatePaths=%v", got)
	}
	// Without DisplayIcon it should skip the uninstaller and pick the main exe.
	app.DisplayIcon = ""
	got = CandidatePaths(app)
	if len(got) != 2 || got[0] != mainExe {
		t.Fatalf("fallback CandidatePaths=%v", got)
	}
}

func TestExtractSystemIcon(t *testing.T) {
	notepad := filepath.Join(os.Getenv("WINDIR"), "System32", "notepad.exe")
	if notepad == `System32\notepad.exe` {
		notepad = `C:\Windows\System32\notepad.exe`
	}
	if _, err := os.Stat(notepad); err != nil {
		t.Skipf("notepad not found: %v", err)
	}
	data, err := extractPNG(notepad)
	if err != nil {
		t.Fatalf("extract icon: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode extracted icon: %v", err)
	}
	if img.Bounds().Dx() < 16 || img.Bounds().Dy() < 16 {
		t.Fatalf("extracted icon too small: %v", img.Bounds().Size())
	}
	b := img.Bounds()
	colored := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a > 0 && (r > 0x2020 || g > 0x2020 || bl > 0x2020) {
				colored++
			}
		}
	}
	if colored == 0 {
		t.Fatal("extracted icon is all black/transparent; icon extraction is broken")
	}
}

func TestDefaultIconHasBluePixels(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(DefaultPNG()))
	if err != nil {
		t.Fatal(err)
	}
	blue := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a > 0 && bl > r && bl > g {
				blue++
			}
		}
	}
	if blue == 0 {
		t.Fatal("default icon has no blue pixels")
	}
}
