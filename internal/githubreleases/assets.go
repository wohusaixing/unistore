package githubreleases

import (
	"fmt"
	"strings"
)

// SelectAsset picks the best Windows x64 asset in priority order: portable zip,
// then .exe installer, then .msi installer. Explicit kind/name selection is
// available through selectAsset.
func SelectAsset(assets []Asset) (AssetChoice, error) {
	return selectAsset(assets, "", "")
}

func selectAsset(assets []Asset, kind, name string) (AssetChoice, error) {
	name = strings.TrimSpace(name)
	if name != "" {
		for _, a := range assets {
			if strings.EqualFold(a.Name, name) {
				k := assetKind(a.Name)
				if k == "" {
					return AssetChoice{}, fmt.Errorf("资产不支持（仅支持 zip/exe/msi）：%s", a.Name)
				}
				score, reasons := scoreAssetForKind(a.Name, k)
				return AssetChoice{Asset: a, Kind: k, Score: score, Reason: strings.Join(reasons, "；")}, nil
			}
		}
		return AssetChoice{}, fmt.Errorf("release 中没有名为 %q 的资产", name)
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" || kind == "auto" {
		for _, k := range []string{"zip", "exe", "msi"} {
			if best, ok := bestAssetOfKind(assets, k); ok {
				return best, nil
			}
		}
		return AssetChoice{}, fmt.Errorf("没有找到适用于 Windows x64 的 zip/exe/msi 资产")
	}
	if kind != "zip" && kind != "exe" && kind != "msi" {
		return AssetChoice{}, fmt.Errorf("asset kind 只能是 auto/zip/exe/msi")
	}
	if best, ok := bestAssetOfKind(assets, kind); ok {
		return best, nil
	}
	return AssetChoice{}, fmt.Errorf("没有找到适用于 Windows x64 的 %s 资产", kind)
}

func bestAssetOfKind(assets []Asset, kind string) (AssetChoice, bool) {
	best := AssetChoice{Score: -1}
	for _, a := range assets {
		if assetKind(a.Name) != kind {
			continue
		}
		score, reasons := scoreAssetForKind(a.Name, kind)
		if score < 0 {
			continue
		}
		if score > best.Score {
			best = AssetChoice{Asset: a, Kind: kind, Score: score, Reason: strings.Join(reasons, "；")}
		}
	}
	return best, best.Score >= 0
}

func assetKind(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	case strings.HasSuffix(lower, ".exe"):
		return "exe"
	case strings.HasSuffix(lower, ".msi"):
		return "msi"
	}
	return ""
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func scoreAssetForKind(name, kind string) (int, []string) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if assetKind(lower) != kind {
		return -1, nil
	}
	reject := []string{
		"arm64", "aarch64", "armv7", "armhf", "arm-", "i686", "i386", "x86-32", "x86_32",
		"win32", "32bit", "32-bit", "ia32", "linux", "darwin", "macos", "osx", "freebsd",
		"android", "checksum", "sha256", "sha512", "symbols", "symbol", "debug", "source",
		"sources", "pdb", "sig", "asc", "unins", "uninstall", "crash", "reporter",
	}
	for _, bad := range reject {
		if strings.Contains(lower, bad) {
			return -1, nil
		}
	}
	score := map[string]int{"zip": 12, "exe": 10, "msi": 9}[kind]
	reasons := []string{kind + " 资产"}
	hasWindows := false
	for _, token := range []string{"windows", "win64", "win-", "_win", "pc-windows", "msvc"} {
		if strings.Contains(lower, token) {
			hasWindows = true
			break
		}
	}
	if hasWindows {
		score += 20
		reasons = append(reasons, "Windows 资产")
	} else {
		score -= 8
		reasons = append(reasons, "名称未标注 Windows")
	}
	if containsAny(lower, "x86_64", "x64", "amd64", "x86-64", "64bit", "64-bit", "win64") {
		score += 12
		reasons = append(reasons, "x64 资产")
	}
	if strings.Contains(lower, "msvc") {
		score += 2
		reasons = append(reasons, "MSVC 构建")
	}
	if containsAny(lower, "portable", "standalone") {
		score += 3
		reasons = append(reasons, "便携/独立版")
	}
	if kind == "exe" || kind == "msi" {
		if containsAny(lower, "setup", "installer", "install") {
			score += 4
			reasons = append(reasons, "安装器")
		}
		if strings.Contains(lower, "cli") {
			score -= 5
			reasons = append(reasons, "CLI 变体降权")
		}
		if strings.Contains(lower, "user") {
			score++
			reasons = append(reasons, "用户级安装器优先")
		}
	}
	return score, reasons
}
