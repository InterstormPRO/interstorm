package dto

import (
	"time"

	"github.com/google/uuid"

	skillpkgdom "github.com/Paca-AI/api/internal/domain/skillpkg"
)

// SkillPackageResponse is one entry of the workspace skill catalog.
type SkillPackageResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Version     string    `json:"version"`
	// Source is builtin | uploaded | git — what the catalog's source column
	// shows and what the attach flow stamps on the agent_skills row.
	Source string `json:"source"`
	// SourceURL/Ref/Path are a Git import's coordinates; omitted for an
	// upload.
	SourceURL  *string `json:"source_url,omitempty"`
	SourceRef  *string `json:"source_ref,omitempty"`
	SourcePath *string `json:"source_path,omitempty"`
	// FileCount and TotalSize describe the whole package; Files lists them.
	FileCount int `json:"file_count"`
	TotalSize int `json:"total_size"`
	// UsageCount is how many agents have this skill attached.
	UsageCount int       `json:"usage_count"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// SkillPackageFileResponse is one file of a package: its path inside the
// skill and its size. The bytes are not part of the JSON — only the manifest
// is previewed (SkillPackageDetailResponse.Manifest).
type SkillPackageFileResponse struct {
	Path string `json:"path"`
	Size int    `json:"size"`
	// Mode holds the permission bits the file gets in a sandbox (0644, or
	// 0755 for something meant to run).
	Mode int `json:"mode"`
}

// SkillPackageDetailResponse is one catalog entry plus its file list and the
// text of its manifest.
type SkillPackageDetailResponse struct {
	SkillPackageResponse
	Files []SkillPackageFileResponse `json:"files"`
	// Manifest is SKILL.md verbatim, for the catalog's preview.
	Manifest string `json:"manifest"`
}

// SkillPackageListResponse is the catalog listing.
type SkillPackageListResponse struct {
	Items []SkillPackageResponse `json:"items"`
}

// ImportSkillFromGitRequest is the body for POST /skill-packages/import.
type ImportSkillFromGitRequest struct {
	RepositoryURL string `json:"repository_url" binding:"required"`
	// Path is the skill's directory inside the repository; empty means the
	// repository root.
	Path string `json:"path"`
	// Ref is a branch, tag or commit; empty means main.
	Ref string `json:"ref"`
}

// SkillPackageFromEntity maps a catalog entity to its DTO.
func SkillPackageFromEntity(p *skillpkgdom.Package) SkillPackageResponse {
	return SkillPackageResponse{
		ID:          p.ID,
		Name:        p.Name,
		Description: p.Description,
		Version:     p.Version,
		Source:      string(p.Source),
		SourceURL:   p.SourceURL,
		SourceRef:   p.SourceRef,
		SourcePath:  p.SourcePath,
		FileCount:   p.FileCount,
		TotalSize:   p.TotalSize,
		UsageCount:  p.UsageCount,
		CreatedAt:   p.CreatedAt,
		UpdatedAt:   p.UpdatedAt,
	}
}

// SkillPackageDetailFromEntity maps a catalog entity and its files to the
// detail DTO.
func SkillPackageDetailFromEntity(p *skillpkgdom.Package) SkillPackageDetailResponse {
	files := make([]SkillPackageFileResponse, 0, len(p.Files))
	for _, f := range p.Files {
		files = append(files, SkillPackageFileResponse{Path: f.Path, Size: f.Size, Mode: f.Mode})
	}
	return SkillPackageDetailResponse{
		SkillPackageResponse: SkillPackageFromEntity(p),
		Files:                files,
		Manifest:             string(p.Manifest),
	}
}

// SkillPackageListFromEntities maps a catalog listing to its DTO.
func SkillPackageListFromEntities(pkgs []*skillpkgdom.Package) SkillPackageListResponse {
	items := make([]SkillPackageResponse, 0, len(pkgs))
	for _, p := range pkgs {
		items = append(items, SkillPackageFromEntity(p))
	}
	return SkillPackageListResponse{Items: items}
}
