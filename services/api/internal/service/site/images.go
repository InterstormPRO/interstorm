package sitesvc

// The site's image library (growth-plan slice J — the cherry-pick of
// astroadmin's image library): the site's public/images directory inside its
// workspace holds the uploaded files and a .metadata.json with their details
// (alt, focal point, crop). Uploads travel into the environment as chunked
// base64 appends — the kernel caps one exec argument at 128KB, so megabytes
// of image cannot ride a single argv — and every mutation auto-commits when
// the site has a Git repository linked, like the CMS save (decision 4).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

const (
	// siteImagesDir is the library directory, project-relative.
	siteImagesDir = "public/images"
	// siteImageStaging is where the upload chunks accumulate inside the
	// environment before images-write.mjs decodes them.
	siteImageStaging = "/tmp/paca-image-upload.b64"
	// siteImageMaxBytes caps one uploaded image (astroadmin's 10MB).
	siteImageMaxBytes = 10 * 1024 * 1024
	// imageChunkBytes is the base64 chunk size per exec call — comfortably
	// under the kernel's 128KB-per-argument cap.
	imageChunkBytes = 64 * 1024
)

// siteImageExts is the upload whitelist (astroadmin's IMAGE_EXTENSIONS).
var siteImageExts = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".gif":  true,
	".webp": true,
	".svg":  true,
	".avif": true,
}

// validateSiteImageName refuses anything but a bare image filename: no
// separators, no traversal, no dotfiles, a whitelisted extension.
func validateSiteImageName(name string) error {
	if name == "" || len(name) > 200 ||
		strings.ContainsAny(name, "/\\") ||
		strings.HasPrefix(name, ".") ||
		name == "." || name == ".." {
		return sitedom.ErrSiteImageInvalid
	}
	dot := strings.LastIndex(name, ".")
	if dot <= 0 || !siteImageExts[strings.ToLower(name[dot:])] {
		return sitedom.ErrSiteImageInvalid
	}
	return nil
}

// ListSiteImages reports the library: the files of public/images with their
// size and the details stored in .metadata.json.
func (s *Service) ListSiteImages(ctx context.Context, projectID, siteID uuid.UUID) ([]sitedom.SiteImage, error) {
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-list.mjs")
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("%w: listing images failed (exit %d): %s", sitedom.ErrContentExecFailed, exitCode, tailOutput(out))
	}
	var parsed struct {
		Images []sitedom.SiteImage `json:"images"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		return nil, fmt.Errorf("%w: malformed listing output: %v", sitedom.ErrContentExecFailed, err)
	}
	return parsed.Images, nil
}

// UploadSiteImage lands one uploaded file into the library: the base64
// content travels into the environment as chunked appends to a staging file,
// then images-write.mjs decodes and writes it — and the upload auto-commits
// like the CMS save.
func (s *Service) UploadSiteImage(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.UploadSiteImageInput) (*sitedom.SiteImage, error) {
	if err := validateSiteImageName(in.Name); err != nil {
		return nil, err
	}
	if in.ContentLen > siteImageMaxBytes {
		return nil, sitedom.ErrSiteImageTooLarge
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.ContentB64))
	if err != nil {
		return nil, sitedom.ErrSiteImageInvalid
	}
	if len(raw) == 0 {
		return nil, sitedom.ErrSiteImageInvalid
	}
	if int64(len(raw)) > siteImageMaxBytes {
		return nil, sitedom.ErrSiteImageTooLarge
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}

	image, err := s.stageAndWriteImage(ctx, site, env, dir, in.Name, raw)
	if err != nil {
		return nil, err
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return image, nil
}

// stageAndWriteImage is the shared write half of the image library: the raw
// bytes travel into the environment as chunked base64 appends to a staging
// file (the kernel caps one exec argument at 128KB), images-write.mjs decodes
// them into public/images, and the write auto-commits when the site has a Git
// repository linked — the same path for a manual upload and an AI generation.
func (s *Service) stageAndWriteImage(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, name string, raw []byte) (*sitedom.SiteImage, error) {
	image, err := s.writeImage(ctx, site, env, dir, name, raw)
	if err != nil {
		return nil, err
	}
	if site.RepositoryID != nil {
		if _, err := s.autoCommitContent(ctx, site, env, dir, "content: update "+siteImagesDir+"/"+name); err != nil {
			return nil, err
		}
	}
	return image, nil
}

// writeImage is stageAndWriteImage without the commit — the import pass
// (slice L) lands a dozen pictures per page and commits once at the end, so
// the repository history says "imported this site" instead of one commit per
// file.
func (s *Service) writeImage(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, name string, raw []byte) (*sitedom.SiteImage, error) {
	// Chunked staging: the first append truncates, the rest append.
	b64 := base64.StdEncoding.EncodeToString(raw)
	for start := 0; start < len(b64); start += imageChunkBytes {
		end := start + imageChunkBytes
		if end > len(b64) {
			end = len(b64)
		}
		op := ">>"
		if start == 0 {
			op = ">"
		}
		script := "printf %s " + shellQuote(b64[start:end]) + " " + op + " " + siteImageStaging
		if _, exitCode, err := s.contentEnv.ExecInEnvironment(ctx, site.ProjectID, env.ID, []string{"bash", "-lc", script}); err != nil {
			return nil, fmt.Errorf("%w: stage image chunk: %v", sitedom.ErrContentExecFailed, err)
		} else if exitCode != 0 {
			return nil, fmt.Errorf("%w: stage image chunk failed (exit %d)", sitedom.ErrContentExecFailed, exitCode)
		}
	}

	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-write.mjs", name)
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, mapImageScriptFailure(out)
	}
	var written struct {
		OK   bool   `json:"ok"`
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &written); err != nil {
		return nil, fmt.Errorf("%w: malformed write output: %v", sitedom.ErrContentExecFailed, err)
	}
	return &sitedom.SiteImage{Name: written.Name, URL: "/images/" + written.Name, Size: written.Size}, nil
}

// UpdateSiteImageMetadata writes one image's details into .metadata.json:
// only the keys the patch carries change, a nil value clears one. The shapes
// validate here (astroadmin's rules) before the script sees them.
func (s *Service) UpdateSiteImageMetadata(ctx context.Context, projectID, siteID uuid.UUID, name string, patch sitedom.SiteImageMetadataPatch) (*sitedom.SiteImage, error) {
	if err := validateSiteImageName(name); err != nil {
		return nil, err
	}
	if err := validateSiteImagePatch(patch); err != nil {
		return nil, err
	}
	payload := map[string]any{}
	if patch.Keys["alt"] {
		payload["alt"] = patch.Alt
	}
	if patch.Keys["focalPoint"] {
		payload["focalPoint"] = patch.FocalPoint
	}
	if patch.Keys["crop"] {
		payload["crop"] = patch.Crop
	}
	if len(payload) == 0 {
		return nil, sitedom.ErrSiteImageMetadataInvalid
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", sitedom.ErrSiteImageMetadataInvalid, err)
	}

	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-meta.mjs", name, base64.StdEncoding.EncodeToString(data))
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		return nil, mapImageScriptFailure(out)
	}
	var parsed struct {
		OK    bool               `json:"ok"`
		Size  int64              `json:"size"`
		Entry *sitedom.SiteImage `json:"entry"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		return nil, fmt.Errorf("%w: malformed metadata output: %v", sitedom.ErrContentExecFailed, err)
	}
	image := &sitedom.SiteImage{Name: name, URL: "/images/" + name, Size: parsed.Size}
	if parsed.Entry != nil {
		image.Alt = parsed.Entry.Alt
		image.FocalPoint = parsed.Entry.FocalPoint
		image.Crop = parsed.Entry.Crop
	}
	if site.RepositoryID != nil {
		if _, err := s.autoCommitContent(ctx, site, env, dir, "content: update "+siteImagesDir+"/"+name); err != nil {
			return nil, err
		}
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return image, nil
}

// GetSiteImageContent reads one library image's bytes — the browser has no
// direct route to the environment's filesystem, so the library's thumbnails
// ride this. The upload cap bounds the payload.
func (s *Service) GetSiteImageContent(ctx context.Context, projectID, siteID uuid.UUID, name string) (string, error) {
	if err := validateSiteImageName(name); err != nil {
		return "", err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return "", err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-content.mjs", name)
	if err != nil {
		return "", err
	}
	if exitCode != 0 {
		return "", mapImageScriptFailure(out)
	}
	var parsed struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		return "", fmt.Errorf("%w: malformed content output: %v", sitedom.ErrContentExecFailed, err)
	}
	return parsed.Content, nil
}

// DeleteSiteImage removes one image and its metadata entry.
func (s *Service) DeleteSiteImage(ctx context.Context, projectID, siteID uuid.UUID, name string) error {
	if err := validateSiteImageName(name); err != nil {
		return err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-delete.mjs", name)
	if err != nil {
		return err
	}
	if exitCode != 0 {
		return mapImageScriptFailure(out)
	}
	if site.RepositoryID != nil {
		if _, err := s.autoCommitContent(ctx, site, env, dir, "content: update "+siteImagesDir+"/"+name); err != nil {
			return err
		}
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return nil
}

// validateSiteImagePatch mirrors astroadmin's metadata rules: alt is text or
// nil, the focal point is {x, y} percentages 0..100 or nil, the crop is
// {x, y, width, height} percentages inside the image (width and height above
// zero, the rectangle within 0..100) or nil.
func validateSiteImagePatch(patch sitedom.SiteImageMetadataPatch) error {
	if patch.Keys["alt"] {
		if patch.Alt != nil && *patch.Alt == "" {
			return sitedom.ErrSiteImageMetadataInvalid
		}
	}
	if patch.Keys["focalPoint"] && patch.FocalPoint != nil {
		if !inPercent(patch.FocalPoint.X) || !inPercent(patch.FocalPoint.Y) {
			return sitedom.ErrSiteImageMetadataInvalid
		}
	}
	if patch.Keys["crop"] {
		c := patch.Crop
		if c != nil {
			if !inPercent(c.X) || !inPercent(c.Y) || !inPercent(c.Width) || !inPercent(c.Height) ||
				c.Width <= 0 || c.Height <= 0 || c.X+c.Width > 100 || c.Y+c.Height > 100 {
				return sitedom.ErrSiteImageMetadataInvalid
			}
		}
	}
	return nil
}

func inPercent(v float64) bool {
	return v >= 0 && v <= 100
}

// mapImageScriptFailure turns the scripts' JSON refusal into the domain
// error the presenter maps.
func mapImageScriptFailure(out string) error {
	var parsed struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed)
	switch parsed.Reason {
	case "not-found":
		return sitedom.ErrSiteImageNotFound
	case "too-large":
		return sitedom.ErrSiteImageTooLarge
	case "staging-missing":
		return fmt.Errorf("%w: the upload staging file is gone", sitedom.ErrContentExecFailed)
	default:
		return fmt.Errorf("%w: %s", sitedom.ErrSiteImageInvalid, tailOutput(out))
	}
}

// imageGenerator is the site service's seam to the instance's image provider
// (slice K, decision 14): the imagegen service satisfies it, so the library's
// generate button and the chat agent's generate_image tool answer through the
// one admin-configured provider — no second stack is introduced.
type imageGenerator interface {
	Generate(ctx context.Context, in imagegendom.GenerateInput) (*imagegendom.GeneratedImage, error)
}

// WithImageGen wires the image provider behind the library's AI entry.
// Optional: without it GenerateSiteImage fails with
// ErrSiteImageGenUnavailable, the same posture as the content pipeline
// before WithContent.
func (s *Service) WithImageGen(gen imageGenerator) *Service {
	s.imageGen = gen
	return s
}

// GenerateSiteImage draws one library image with the instance's configured
// provider (slice K) and lands it through exactly the upload's write path —
// the generation runs server-side, the environment only receives the finished
// bytes, and a linked repository auto-commits like every other library
// mutation so the auto-deploy (slice G) picks the picture up.
func (s *Service) GenerateSiteImage(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.GenerateSiteImageInput) (*sitedom.SiteImage, error) {
	if s.imageGen == nil {
		return nil, sitedom.ErrSiteImageGenUnavailable
	}
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return nil, sitedom.ErrSiteImageInvalid
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	img, err := s.imageGen.Generate(ctx, imagegendom.GenerateInput{Prompt: prompt, Size: strings.TrimSpace(in.Size)})
	if err != nil {
		if errors.Is(err, imagegendom.ErrNotConfigured) {
			return nil, sitedom.ErrSiteImageGenUnavailable
		}
		return nil, fmt.Errorf("%w: %v", sitedom.ErrSiteImageGenFailed, err)
	}
	if len(img.Data) == 0 {
		return nil, fmt.Errorf("%w: the provider returned an empty image", sitedom.ErrSiteImageGenFailed)
	}
	if int64(len(img.Data)) > siteImageMaxBytes {
		return nil, sitedom.ErrSiteImageTooLarge
	}
	name, err := generatedImageName(in.Name, img.Extension, s.now())
	if err != nil {
		return nil, err
	}
	image, err := s.stageAndWriteImage(ctx, site, env, dir, name, img.Data)
	if err != nil {
		return nil, err
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return image, nil
}

// generatedImageName picks the library filename for a generated picture: the
// caller's name when given (the sniffed extension appended when it carries
// none), else a timestamped name. Types outside the upload whitelist land as
// .png — the provider's answer, not the user's file, is being named. The
// result always goes through the upload's name validation.
func generatedImageName(wanted, extension string, now time.Time) (string, error) {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(extension), "."))
	if !siteImageExts["."+ext] {
		ext = "png"
	}
	name := strings.TrimSpace(wanted)
	if name == "" {
		name = "generated-" + now.Format("20060102-150405")
	}
	if !strings.Contains(name, ".") {
		name += "." + ext
	}
	if err := validateSiteImageName(name); err != nil {
		return "", err
	}
	return name, nil
}
