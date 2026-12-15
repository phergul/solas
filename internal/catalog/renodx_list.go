package catalog

import (
	"cmp"
	"slices"
	"strings"

	"github.com/phergul/solas/internal/inspect"
)

// ListRenoDXAddons returns all compatible .addon64/.addon32 options in idx for arch,
// ordered with generic engine addons first followed by game-specific addons alphabetically.
func (idx Index) ListRenoDXAddons(arch inspect.Arch) []RenoDXOption {
	if !idx.HasRenoDXData() {
		return nil
	}

	assetsByName := make(map[string]RenoDXAsset, len(idx.RenoDXAssets))
	for _, a := range idx.RenoDXAssets {
		assetsByName[strings.ToLower(a.Name)] = a
	}

	byAddon := make(map[string]RenoDXOption)
	addOpt := func(opt RenoDXOption) {
		if !isAddonFilename(opt.AddonName) {
			return
		}
		opt.Arch = addonArch(opt.AddonName)
		if !archCompatible(arch, opt.Arch) {
			return
		}
		key := strings.ToLower(opt.AddonName)
		if asset, ok := assetsByName[key]; ok {
			if opt.DownloadURL == "" {
				opt.DownloadURL = asset.DownloadURL
			}
			if opt.SHA256 == "" && (opt.DownloadURL == "" || strings.EqualFold(opt.DownloadURL, asset.DownloadURL)) {
				opt.SHA256 = asset.SHA256
			}
		}
		if existing, exists := byAddon[key]; exists {
			if existing.GameName == "" && opt.GameName != "" {
				existing.GameName = opt.GameName
			}
			if existing.DownloadURL == "" && opt.DownloadURL != "" {
				existing.DownloadURL = opt.DownloadURL
			}
			if existing.SHA256 == "" && opt.SHA256 != "" &&
				(existing.DownloadURL == "" || strings.EqualFold(existing.DownloadURL, opt.DownloadURL)) {
				existing.SHA256 = opt.SHA256
			}
			if existing.Status == "" && opt.Status != "" {
				existing.Status = opt.Status
			}
			existing.Generic = existing.Generic || opt.Generic
			byAddon[key] = existing
			return
		}
		byAddon[key] = opt
	}

	for _, mod := range idx.RenoDX {
		if mod.Addon64 != "" {
			addOpt(RenoDXOption{
				AddonName:   mod.Addon64,
				GameName:    mod.GameName,
				DownloadURL: mod.Addon64URL,
				Status:      mod.Status,
				Generic:     mod.Generic || isGenericAddonFilename(mod.Addon64),
			})
		}
		if mod.Addon32 != "" {
			addOpt(RenoDXOption{
				AddonName:   mod.Addon32,
				GameName:    mod.GameName,
				DownloadURL: mod.Addon32URL,
				Status:      mod.Status,
				Generic:     mod.Generic || isGenericAddonFilename(mod.Addon32),
			})
		}
	}
	for _, asset := range idx.RenoDXAssets {
		addOpt(RenoDXOption{
			AddonName:   asset.Name,
			DownloadURL: asset.DownloadURL,
			SHA256:      asset.SHA256,
			Generic:     isGenericAddonFilename(asset.Name),
		})
	}

	out := make([]RenoDXOption, 0, len(byAddon))
	for _, opt := range byAddon {
		if opt.Generic {
			if friendly := genericAddonDisplayName(opt.AddonName); friendly != "" {
				opt.GameName = friendly
			}
		}
		out = append(out, opt)
	}
	slices.SortFunc(out, func(a, b RenoDXOption) int {
		if a.Generic != b.Generic {
			if a.Generic {
				return -1
			}
			return 1
		}
		la := strings.ToLower(a.GameName)
		if la == "" {
			la = strings.ToLower(a.AddonName)
		}
		lb := strings.ToLower(b.GameName)
		if lb == "" {
			lb = strings.ToLower(b.AddonName)
		}
		if c := cmp.Compare(la, lb); c != 0 {
			return c
		}
		return cmp.Compare(strings.ToLower(a.AddonName), strings.ToLower(b.AddonName))
	})
	return out
}
