package sitesvc

// The site's image library (growth-plan slice J — the cherry-pick of
// astroadmin's image library): the site's public/images directory inside its
// workspace holds the uploaded files and a .metadata.json with their details
// (alt, focal point, crop). An upload travels into the environment as one tar
// request into a staging file (see env_files.go), which images-write.mjs decodes,
// and every mutation auto-commits when the site has a Git repository linked, like
// the CMS save (decision 4).
//
// The library is two-tiered: public/images is the site-wide shelf a picture used
// to have only one home on, and public/images/pages/<slug>/ is one page's shelf,
// with its own .metadata.json. A page's editor lists and writes its own folder;
// an empty page means the root, so every file that predates the split keeps
// working untouched.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	environmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/environment"
	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

const (
	// siteImagesDir is the library's root directory, project-relative.
	siteImagesDir = "public/images"
	// siteImagesPagesDir is the parent of the per-page folders: a page's
	// pictures live in siteImagesPagesDir + "/" + <slug>.
	siteImagesPagesDir = siteImagesDir + "/pages"
	// siteImageStagingName is the staging file's name inside the environment and
	// siteImageStaging its full path: the tar upload lands the first, and
	// images-write.mjs decodes the second.
	siteImageStagingName = "paca-image-upload.b64"
	siteImageStaging     = envScratchDir + "/" + siteImageStagingName
	// siteImageMaxBytes caps one uploaded image (astroadmin's 10MB).
	siteImageMaxBytes = 10 * 1024 * 1024
	// siteImagePageMaxLen caps a page folder's name — a route's slug is short,
	// and a cap is what keeps a client-supplied name out of a path.
	siteImagePageMaxLen = 80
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

// siteImagePagePattern is a page folder's name: lowercase letters, digits and
// dashes, opening with an alphanumeric, no longer than the cap above. That is the
// shape a route's slug has once it is mapped, and the reason a client-supplied
// page can be joined into a path without ever leaving the library.
var siteImagePagePattern = regexp.MustCompile(fmt.Sprintf(`^[a-z0-9][a-z0-9-]{0,%d}$`, siteImagePageMaxLen-1))

// validateSiteImagePage accepts the library's root (the empty page, which every
// pre-split file lives in) or one page folder name.
func validateSiteImagePage(page string) error {
	if page == "" || siteImagePagePattern.MatchString(page) {
		return nil
	}
	return sitedom.ErrSiteImageInvalid
}

// normalizeSiteImagePage turns what a client sent into a folder name. A route is
// mapped to its slug the way the studio names pages: `/` and `""` are the home
// page's folder when a write asks for it and the library root when a read asks
// for everything (see ListSiteImages), slashes become dashes, and the whole
// thing is lowercased. Anything the slug rules refuse is an invalid page — the
// same mistake as an unsafe filename, so the same error answers it.
func normalizeSiteImagePage(raw string) (string, error) {
	page := strings.ToLower(strings.Trim(strings.TrimSpace(raw), "/"))
	if page == "" {
		return "", nil
	}
	page = strings.ReplaceAll(page, "/", "-")
	if !siteImagePagePattern.MatchString(page) {
		return "", sitedom.ErrSiteImageInvalid
	}
	return page, nil
}

// siteImagePageFromRoute is the mapping the studio and the import pass use: a
// route always names a folder, so `/` is `home`. A route the slug rules cannot
// express yields the empty page — the library's root, which is where a picture
// the studio cannot file away belongs.
func siteImagePageFromRoute(route string) string {
	slug := strings.ToLower(strings.Trim(strings.TrimSpace(route), "/"))
	if slug == "" {
		return "home"
	}
	slug = strings.ReplaceAll(slug, "/", "-")
	if !siteImagePagePattern.MatchString(slug) {
		return ""
	}
	return slug
}

// siteImageDir is the project-relative folder one page's pictures live in.
func siteImageDir(page string) string {
	if page == "" {
		return siteImagesDir
	}
	return siteImagesPagesDir + "/" + page
}

// siteImageURL is the site URL of one library file. Astro serves public/images at
// /images, so the folder a picture sits in is the folder its URL carries.
func siteImageURL(page, name string) string {
	if page == "" {
		return "/images/" + name
	}
	return "/images/pages/" + page + "/" + name
}

// siteImageCommitMessage is the auto-commit subject one library file earns: the
// path, not just the filename, because two pages can own pictures of the same
// name and the history should say which one moved.
func siteImageCommitMessage(page, name string) string {
	return "content: update " + siteImageDir(page) + "/" + name
}

// siteImagesCacheTTL is how long a cached library listing answers a read without
// touching the environment. The listing is a directory walk run inside the site's
// container, which is seconds of latency for an answer that changes only when
// someone changes the library — and every one of those moments deletes the row, so
// this window is about how often a site whose images nobody touched costs an exec,
// not about how wrong an answer can get. Sixty seconds is one editor session's
// worth of thumbnail requests.
const siteImagesCacheTTL = 60 * time.Second

// ListSiteImages reports the library: the files of public/images and of every
// page folder under public/images/pages, each with its size and the details
// stored in the .metadata.json beside it.
//
// The page argument selects, it does not re-walk: an empty page answers with the
// whole library, any other answers with that page's folder alone. One walk costs
// the same either way, so the cache always holds everything and a page's view is
// a filter over it (filterSiteImages).
//
// The cache serves it whenever it can: a young listing is the answer without an
// environment round trip, and an older one is still served immediately while the
// re-list runs behind the response (refreshSiteImagesAsync). Only a library that
// was never listed — or one a mutation just dropped — waits for its walk.
func (s *Service) ListSiteImages(ctx context.Context, projectID, siteID uuid.UUID, page string) ([]sitedom.SiteImage, error) {
	page, err := normalizeSiteImagePage(page)
	if err != nil {
		return nil, err
	}
	cached, err := s.repo.GetSiteImagesCache(ctx, siteID)
	if err == nil {
		if s.now().Sub(cached.DumpedAt) > siteImagesCacheTTL {
			s.refreshSiteImagesAsync(ctx, projectID, siteID)
		}
		return filterSiteImages(cached.Images, page), nil
	}
	if !errors.Is(err, sitedom.ErrSiteImagesCacheMissing) {
		return nil, err
	}
	images, err := s.listSiteImages(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	// Best effort, like every other cache write here: the listing is already in
	// hand, and failing to remember it costs the next reader an exec, not this one
	// their answer.
	_ = s.repo.PutSiteImagesCache(ctx, siteID, &sitedom.SiteImagesDump{Images: images, DumpedAt: s.now()})
	return filterSiteImages(images, page), nil
}

// filterSiteImages narrows a whole-library dump to one page's folder. The empty
// page asks for everything, which is the dump as it stands.
func filterSiteImages(images []sitedom.SiteImage, page string) []sitedom.SiteImage {
	if page == "" {
		return images
	}
	out := make([]sitedom.SiteImage, 0, len(images))
	for _, image := range images {
		if image.Page == page {
			out = append(out, image)
		}
	}
	return out
}

// refreshSiteImagesAsync re-lists the library from a goroutine and caches what it
// found. Same posture as the schema refresh: nobody is waiting for the result, so
// a failure leaves the cached listing in play and the next read tries again.
func (s *Service) refreshSiteImagesAsync(ctx context.Context, projectID, siteID uuid.UUID) {
	if !s.beginCacheRefresh(cacheRefreshImages, siteID) {
		return
	}
	go func() {
		defer s.endCacheRefresh(cacheRefreshImages, siteID)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cacheRefreshTimeout)
		defer cancel()
		images, err := s.listSiteImages(ctx, projectID, siteID)
		if err != nil {
			return
		}
		_ = s.repo.PutSiteImagesCache(ctx, siteID, &sitedom.SiteImagesDump{Images: images, DumpedAt: s.now()})
	}()
}

// listSiteImages is the uncached walk: images-list.mjs inside the environment.
// It always lists the whole library — the root and every page folder — because
// that is what the cache holds and what a page's view filters.
func (s *Service) listSiteImages(ctx context.Context, projectID, siteID uuid.UUID) ([]sitedom.SiteImage, error) {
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

// invalidateSiteImages drops the cached listing so the next read walks the
// library. Every mutation calls it — the environment is the source of truth, and a
// cache that survives an upload is how a library starts lying about a picture the
// user just added. Best effort: a failed delete leaves a listing that the TTL
// clears on its own.
func (s *Service) invalidateSiteImages(ctx context.Context, siteID uuid.UUID) {
	_ = s.repo.DeleteSiteImagesCache(ctx, siteID)
}

// UploadSiteImage lands one uploaded file into the library: the base64
// content travels into the environment as a single staging-file upload, then
// images-write.mjs decodes and writes it — and the upload auto-commits like the
// CMS save. The input's page picks the folder: empty is the library's root.
func (s *Service) UploadSiteImage(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.UploadSiteImageInput) (*sitedom.SiteImage, error) {
	if err := validateSiteImageName(in.Name); err != nil {
		return nil, err
	}
	page, err := normalizeSiteImagePage(in.Page)
	if err != nil {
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

	image, err := s.stageAndWriteImage(ctx, site, env, dir, in.Name, page, raw)
	if err != nil {
		return nil, err
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return image, nil
}

// stageAndWriteImage is the shared write half of the image library: the raw
// bytes travel into the environment as one staging-file upload, images-write.mjs
// decodes them into the page's folder (the library's root when there is no page),
// and the write auto-commits when the site has a Git repository linked — the same
// path for a manual upload and an AI generation.
func (s *Service) stageAndWriteImage(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, name, page string, raw []byte) (*sitedom.SiteImage, error) {
	image, err := s.writeImage(ctx, site, env, dir, name, page, raw)
	if err != nil {
		return nil, err
	}
	if _, err := s.autoCommitContent(ctx, site, env, dir, siteImageCommitMessage(page, name)); err != nil {
		return nil, err
	}
	return image, nil
}

// writeImage is stageAndWriteImage without the commit — the import pass
// (slice L) lands a dozen pictures per page and commits once at the end, so
// the repository history says "imported this site" instead of one commit per
// file.
func (s *Service) writeImage(ctx context.Context, site *sitedom.Site, env *environmentdom.Environment, dir, name, page string, raw []byte) (*sitedom.SiteImage, error) {
	// The whole picture lands in one request: the staging file the script decodes is
	// uploaded as a tar member rather than appended 64KB of argv at a time.
	b64 := base64.StdEncoding.EncodeToString(raw)
	if err := s.uploadTar(ctx, site, env, envScratchDir, map[string][]byte{siteImageStagingName: []byte(b64)}); err != nil {
		return nil, err
	}

	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-write.mjs", name, page)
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
	// The library gained a file, so the cached listing no longer describes it.
	// This is the one funnel every picture goes through — upload, AI generation and
	// the import pass — so invalidating here covers all three.
	s.invalidateSiteImages(ctx, site.ID)
	return &sitedom.SiteImage{Name: written.Name, Page: page, URL: siteImageURL(page, written.Name), Size: written.Size}, nil
}

// UpdateSiteImageMetadata writes one image's details into the .metadata.json of
// the folder that holds it: only the keys the patch carries change, a nil value
// clears one. The shapes validate here (astroadmin's rules) before the script
// sees them.
func (s *Service) UpdateSiteImageMetadata(ctx context.Context, projectID, siteID uuid.UUID, name, page string, patch sitedom.SiteImageMetadataPatch) (*sitedom.SiteImage, error) {
	if err := validateSiteImageName(name); err != nil {
		return nil, err
	}
	page, err := normalizeSiteImagePage(page)
	if err != nil {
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
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-meta.mjs", name, page, base64.StdEncoding.EncodeToString(data))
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
	image := &sitedom.SiteImage{Name: name, Page: page, URL: siteImageURL(page, name), Size: parsed.Size}
	if parsed.Entry != nil {
		image.Alt = parsed.Entry.Alt
		image.FocalPoint = parsed.Entry.FocalPoint
		image.Crop = parsed.Entry.Crop
	}
	// The library's details changed, so the cached listing is stale. Dropped before
	// the commit: the workspace was already rewritten, so a repository refusal must
	// not leave a cache that still reports the old alt text.
	s.invalidateSiteImages(ctx, site.ID)
	if _, err := s.autoCommitContent(ctx, site, env, dir, siteImageCommitMessage(page, name)); err != nil {
		return nil, err
	}
	s.record(ctx, site, events.TopicSiteUpdated)
	return image, nil
}

// GetSiteImageContent reads one library image's bytes — the browser has no
// direct route to the environment's filesystem, so the library's thumbnails
// ride this. The upload cap bounds the payload. The page names the folder the
// file sits in; empty is the library's root.
func (s *Service) GetSiteImageContent(ctx context.Context, projectID, siteID uuid.UUID, name, page string) (string, error) {
	if err := validateSiteImageName(name); err != nil {
		return "", err
	}
	page, err := normalizeSiteImagePage(page)
	if err != nil {
		return "", err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return "", err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-content.mjs", name, page)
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

// DeleteSiteImage removes one image and its metadata entry from the folder that
// holds it.
func (s *Service) DeleteSiteImage(ctx context.Context, projectID, siteID uuid.UUID, name, page string) error {
	if err := validateSiteImageName(name); err != nil {
		return err
	}
	page, err := normalizeSiteImagePage(page)
	if err != nil {
		return err
	}
	site, env, dir, err := s.readyWorkspace(ctx, projectID, siteID)
	if err != nil {
		return err
	}
	out, exitCode, err := s.execContentScript(ctx, site, env, dir, "images-delete.mjs", name, page)
	if err != nil {
		return err
	}
	if exitCode != 0 {
		return mapImageScriptFailure(out)
	}
	// The file is gone from the workspace, so the cached listing must go with it —
	// otherwise the library keeps offering a thumbnail that no longer exists.
	s.invalidateSiteImages(ctx, site.ID)
	if _, err := s.autoCommitContent(ctx, site, env, dir, siteImageCommitMessage(page, name)); err != nil {
		return err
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
	page, err := normalizeSiteImagePage(in.Page)
	if err != nil {
		return nil, err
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
	image, err := s.stageAndWriteImage(ctx, site, env, dir, name, page, img.Data)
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
