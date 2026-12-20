package catalog

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"
)

// ShaderPack describes a ReShade shader repository entry parsed from EffectPackages.ini.
type ShaderPack struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Description        string   `json:"description,omitempty"`
	DownloadURL        string   `json:"download_url"`
	RepositoryURL      string   `json:"repository_url,omitempty"`
	InstallPath        string   `json:"install_path,omitempty"`
	TextureInstallPath string   `json:"texture_install_path,omitempty"`
	Required           bool     `json:"required,omitempty"`
	EnabledByDefault   bool     `json:"enabled_by_default,omitempty"`
	EffectFiles        []string `json:"effect_files,omitempty"`
	DenyEffectFiles    []string `json:"deny_effect_files,omitempty"`
}

// HasShaderPacksData reports whether the index contains any ReShade shader packs.
func (idx Index) HasShaderPacksData() bool {
	return len(idx.ShaderPacks) > 0
}

// FindShaderPack looks up a shader pack by ID, exact name, or slugified name (case-insensitive).
func (idx Index) FindShaderPack(query string) (ShaderPack, bool) {
	q := strings.TrimSpace(query)
	if q == "" {
		return ShaderPack{}, false
	}
	qSlug := slugifyPackID(q)

	for _, p := range idx.ShaderPacks {
		if strings.EqualFold(p.ID, q) || strings.EqualFold(p.Name, q) {
			return p, true
		}
	}
	if qSlug != "" {
		for _, p := range idx.ShaderPacks {
			if strings.ToLower(p.ID) == qSlug || slugifyPackID(p.Name) == qSlug {
				return p, true
			}
		}
	}
	return ShaderPack{}, false
}

// RequiredShaderPacks returns all packs marked Required in EffectPackages.ini.
func (idx Index) RequiredShaderPacks() []ShaderPack {
	var req []ShaderPack
	for _, p := range idx.ShaderPacks {
		if p.Required {
			req = append(req, p)
		}
	}
	return req
}

// LoadOrRefreshShaderPacks returns a fresh cached Index containing shader pack data,
// refreshes only the shader packs source from upstream when stale or missing, and falls back
// to the cached Index when offline.
func (c *Client) LoadOrRefreshShaderPacks(ctx context.Context) (Index, error) {
	idx, loadErr := c.Load()
	if idx.HasShaderPacksData() && idx.IsSourceFresh(sourceShaderPacks, time.Now().UTC(), c.freshnessTTL()) {
		return idx, nil
	}

	refreshed, refreshErr := c.RefreshSources(ctx, SourceShaderPacks)
	if refreshed.HasShaderPacksData() {
		return refreshed, nil
	}
	if idx.HasShaderPacksData() {
		return idx, nil
	}
	if refreshErr != nil {
		return idx, refreshErr
	}
	return idx, loadErr
}

func (c *Client) fetchShaderPacksConditional(ctx context.Context, etag string) ([]ShaderPack, string, bool, error) {
	url := strings.TrimSpace(c.ShaderPacksURL)
	if url == "" {
		url = defaultShaderPacksURL
	}
	raw, newETag, notModified, err := c.getTextConditional(ctx, url, etag)
	if err != nil || notModified {
		return nil, newETag, notModified, err
	}
	packs := ParseEffectPackagesINI(raw)
	if len(packs) == 0 {
		return nil, "", false, fmt.Errorf("no valid shader packs found in %s", url)
	}
	return packs, newETag, false, nil
}

// ParseEffectPackagesINI parses ReShade's EffectPackages.ini into normalized ShaderPack entries.
func ParseEffectPackagesINI(content string) []ShaderPack {
	content = strings.TrimPrefix(content, "\xef\xbb\xbf")

	type rawSection struct {
		header string
		kv     map[string]string
	}

	var sections []rawSection
	var current *rawSection

	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if trimmed == "" || strings.HasPrefix(trimmed, ";") || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			if closeIdx := strings.IndexByte(trimmed, ']'); closeIdx > 1 {
				name := strings.TrimSpace(trimmed[1:closeIdx])
				sections = append(sections, rawSection{
					header: name,
					kv:     make(map[string]string),
				})
				current = &sections[len(sections)-1]
			}
			continue
		}
		if current == nil {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" {
			continue
		}
		current.kv[key] = strings.TrimSpace(v)
	}

	usedIDs := make(map[string]bool, len(sections))
	packs := make([]ShaderPack, 0, len(sections))

	for _, sec := range sections {
		dlURL := sec.kv["downloadurl"]
		if !isHTTPURL(dlURL) {
			continue
		}

		name := sec.kv["packagename"]
		if name == "" {
			name = sec.header
		}

		baseID := deriveShaderPackID(sec.header, name)
		id := baseID
		for n := 2; usedIDs[id]; n++ {
			id = fmt.Sprintf("%s-%d", baseID, n)
		}
		usedIDs[id] = true

		packs = append(packs, ShaderPack{
			ID:                 id,
			Name:               name,
			Description:        sec.kv["packagedescription"],
			DownloadURL:        dlURL,
			RepositoryURL:      sec.kv["repositoryurl"],
			InstallPath:        NormalizeShaderSubdir(sec.kv["installpath"], "shaders"),
			TextureInstallPath: NormalizeShaderSubdir(sec.kv["textureinstallpath"], "textures"),
			Required:           parseINIBool(sec.kv["required"]),
			EnabledByDefault:   parseINIBool(sec.kv["enabled"]),
			EffectFiles:        parseCSVList(sec.kv["effectfiles"]),
			DenyEffectFiles:    parseCSVList(sec.kv["denyeffectfiles"]),
		})
	}

	return packs
}

// NormalizeShaderSubdir cleans an EffectPackages.ini InstallPath or TextureInstallPath into
// a safe relative subdirectory under Shaders/ or Textures/ (empty string means root).
func NormalizeShaderSubdir(raw, rootKind string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsRune(s, 0) {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")
	// Reject absolute paths (POSIX or UNC) and Windows drive prefixes (e.g. C:/...).
	if strings.HasPrefix(s, "/") {
		return ""
	}
	if len(s) >= 2 && s[1] == ':' {
		return ""
	}
	for strings.HasPrefix(s, "./") {
		s = strings.TrimPrefix(s, "./")
	}
	if strings.HasPrefix(s, "/") || (len(s) >= 2 && s[1] == ':') {
		return ""
	}

	s = stripLeadingSegmentFold(s, "reshade-shaders")
	if rootKind != "" {
		s = stripLeadingSegmentFold(s, rootKind)
	}

	s = strings.Trim(s, "/")
	if s == "" || s == "." {
		return ""
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == "/" || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	return cleaned
}

func stripLeadingSegmentFold(p, seg string) string {
	lowerP := strings.ToLower(p)
	lowerSeg := strings.ToLower(seg)
	if lowerP == lowerSeg {
		return ""
	}
	if strings.HasPrefix(lowerP, lowerSeg+"/") {
		return p[len(seg)+1:]
	}
	return p
}

func deriveShaderPackID(sectionHeader, packageName string) string {
	if hasLetter(sectionHeader) {
		if slug := slugifyPackID(sectionHeader); slug != "" {
			return slug
		}
	}
	shortName := packageName
	if idx := strings.Index(strings.ToLower(shortName), " by "); idx > 0 {
		shortName = strings.TrimSpace(shortName[:idx])
	}
	if slug := slugifyPackID(shortName); slug != "" {
		return slug
	}
	if slug := slugifyPackID(packageName); slug != "" {
		return slug
	}
	if slug := slugifyPackID(sectionHeader); slug != "" {
		return slug
	}
	return "shader-pack"
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func slugifyPackID(s string) string {
	var b strings.Builder
	prevDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func parseINIBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func parseCSVList(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(v, ",") {
		item := strings.TrimSpace(part)
		if item != "" {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isHTTPURL(u string) bool {
	lower := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")
}
